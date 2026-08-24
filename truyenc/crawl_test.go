package truyenc

import (
	"context"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strconv"
	"strings"
	"sync"
	"testing"
)

// chapterServer serves chapters 1..total. Numbers in failFirst answer 404 the
// first time they are asked for and normally afterwards, which is how the site
// behaves when a cold page fails to render and that failure is briefly cached.
// Numbers in failAlways never answer.
func chapterServer(t *testing.T, total int, failFirst, failAlways []int) *Novel {
	t.Helper()

	first := make(map[int]bool, len(failFirst))
	for _, n := range failFirst {
		first[n] = true
	}
	always := make(map[int]bool, len(failAlways))
	for _, n := range failAlways {
		always[n] = true
	}

	var mu sync.Mutex
	seen := make(map[int]int)

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		n, err := strconv.Atoi(strings.TrimPrefix(r.URL.Path, "/chuong-"))
		if err != nil || n < 1 || n > total || always[n] {
			http.NotFound(w, r)
			return
		}
		mu.Lock()
		seen[n]++
		attempts := seen[n]
		mu.Unlock()
		if first[n] && attempts == 1 {
			http.NotFound(w, r)
			return
		}
		fmt.Fprintf(w, `<html><head>
		<script type="application/ld+json" id="chapter-jsonld">{"headline":"Chương %d"}</script>
		</head><body><div class="reader-content">
		<p>Đoạn văn của chương %d, viết ra để kiểm tra việc thử lại.</p>
		</div></body></html>`, n, n)
	}))
	t.Cleanup(srv.Close)

	novel := &Novel{Title: "Ví Dụ", URL: srv.URL}
	for n := 1; n <= total; n++ {
		novel.Chapters = append(novel.Chapters, ChapterRef{
			Number: n, URL: srv.URL + "/chuong-" + strconv.Itoa(n),
		})
	}
	return novel
}

func crawler() *Crawler {
	return &Crawler{Client: NewClient(ClientOptions{}), Workers: 4}
}

// A 404 on this site is often the page failing to render, not the chapter being
// absent, so it is retried after the rest of the book — and then the book is
// whole and in order.
func TestChaptersRetriesTransientNotFound(t *testing.T) {
	novel := chapterServer(t, 6, []int{4}, nil)

	var logged []string
	c := crawler()
	c.Log = func(format string, args ...any) { logged = append(logged, fmt.Sprintf(format, args...)) }

	chapters, err := c.Chapters(context.Background(), novel)
	if err != nil {
		t.Fatalf("Chapters() error = %v, want the 404 retried and recovered", err)
	}
	if len(chapters) != 6 {
		t.Fatalf("got %d chapters, want 6", len(chapters))
	}
	for i, ch := range chapters {
		if ch == nil {
			t.Fatalf("chapter at index %d is missing", i)
		}
		if ch.Number != i+1 {
			t.Errorf("index %d: Number = %d, want %d", i, ch.Number, i+1)
		}
	}
	if !strings.Contains(strings.Join(logged, "\n"), "retrying 1 chapter(s)") {
		t.Errorf("no retry logged; got %v", logged)
	}
}

// A 404 that outlasts the retry is not evidence the book ends there, so the run
// fails and names the chapter rather than exporting a book with a hole.
func TestChaptersFailsWhenNotFoundPersists(t *testing.T) {
	novel := chapterServer(t, 5, nil, []int{3})

	_, err := crawler().Chapters(context.Background(), novel)
	if err == nil {
		t.Fatal("Chapters() = nil error, want a failure when a 404 persists")
	}
	if !strings.Contains(err.Error(), "3") {
		t.Errorf("error = %v, want it to name chapter 3", err)
	}
}

// A refusal that is not a 404 fails the run at once; it is not a candidate for
// retrying and skipping it would silently truncate the book.
func TestChaptersFailsOnNonNotFoundErrors(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if strings.HasSuffix(r.URL.Path, "chuong-2") {
			w.WriteHeader(http.StatusForbidden)
			return
		}
		fmt.Fprint(w, `<html><body><div class="reader-content">
		<p>Đoạn văn đủ dài để được nhận là nội dung chương.</p></div></body></html>`)
	}))
	defer srv.Close()

	novel := &Novel{Title: "Ví Dụ", URL: srv.URL, Chapters: []ChapterRef{
		{Number: 1, URL: srv.URL + "/chuong-1"},
		{Number: 2, URL: srv.URL + "/chuong-2"},
	}}

	if _, err := (&Crawler{Client: NewClient(ClientOptions{}), Workers: 1}).
		Chapters(context.Background(), novel); err == nil {
		t.Error("Chapters() = nil error, want a 403 to fail the run")
	}
}
