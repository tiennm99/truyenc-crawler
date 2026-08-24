package truyenc

import (
	"context"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strconv"
	"strings"
	"testing"
)

// chapterServer serves chapters 1..total, 404ing the numbers in absent, the way
// the site does for a chapter withdrawn after publication.
func chapterServer(t *testing.T, total int, absent ...int) (*httptest.Server, *Novel) {
	t.Helper()
	gone := make(map[int]bool, len(absent))
	for _, n := range absent {
		gone[n] = true
	}

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		n, err := strconv.Atoi(strings.TrimPrefix(r.URL.Path, "/chuong-"))
		if err != nil || n < 1 || n > total || gone[n] {
			http.NotFound(w, r)
			return
		}
		fmt.Fprintf(w, `<html><head>
		<script type="application/ld+json" id="chapter-jsonld">{"headline":"Chương %d"}</script>
		</head><body><div class="reader-content">
		<p>Đoạn văn của chương %d, viết ra để kiểm tra việc bỏ qua chương thiếu.</p>
		</div></body></html>`, n, n)
	}))
	t.Cleanup(srv.Close)

	novel := &Novel{Title: "Ví Dụ", URL: srv.URL}
	for n := 1; n <= total; n++ {
		novel.Chapters = append(novel.Chapters, ChapterRef{
			Number: n, URL: srv.URL + "/chuong-" + strconv.Itoa(n),
		})
	}
	return srv, novel
}

func crawler() *Crawler {
	return &Crawler{Client: NewClient(ClientOptions{}), Workers: 4}
}

// A chapter the site does not have is dropped, and the rest of the book still
// comes back whole and in order.
func TestChaptersSkipsAbsentChapters(t *testing.T) {
	_, novel := chapterServer(t, 6, 4)

	var logged []string
	c := crawler()
	c.Log = func(format string, args ...any) { logged = append(logged, fmt.Sprintf(format, args...)) }

	chapters, err := c.Chapters(context.Background(), novel)
	if err != nil {
		t.Fatalf("Chapters() error = %v, want the absent chapter skipped", err)
	}
	if len(chapters) != 5 {
		t.Fatalf("got %d chapters, want 5", len(chapters))
	}
	want := []int{1, 2, 3, 5, 6}
	for i, n := range want {
		if chapters[i].Number != n {
			t.Errorf("chapter %d: Number = %d, want %d", i, chapters[i].Number, n)
		}
	}
	// The gap has to be reported, or a book with holes looks complete.
	if !strings.Contains(strings.Join(logged, "\n"), "skipped 1 chapter(s)") {
		t.Errorf("no warning logged about the skipped chapter; got %v", logged)
	}
}

// Every chapter missing is a broken crawl, not a book of gaps: a renamed URL
// scheme would look exactly like this.
func TestChaptersFailsWhenEveryChapterIsAbsent(t *testing.T) {
	_, novel := chapterServer(t, 3, 1, 2, 3)

	if _, err := crawler().Chapters(context.Background(), novel); err == nil {
		t.Error("Chapters() = nil error, want a failure when nothing could be fetched")
	}
}

// A refusal that is not a 404 still fails the run; skipping it would silently
// truncate the book.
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
