package export

import (
	"context"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"

	"github.com/tiennm99dev/truyenc-crawler/truyenc"
)

// fixtureSite serves a small novel laid out the way truyenc.net is: a landing
// page that states the chapter count in its JSON-LD while linking only the first
// and newest chapters, and chapter pages whose body is a .reader-content block
// wrapped in reader chrome.
//
// It exists because the parts most likely to break are the joins between
// counting, fetching, extraction and rendering rather than any one of them
// alone.
func fixtureSite(t *testing.T, chapters int, absent ...int) *httptest.Server {
	t.Helper()
	gone := make(map[int]bool, len(absent))
	for _, n := range absent {
		gone[n] = true
	}

	mux := http.NewServeMux()
	mux.HandleFunc("/truyen/vi-du", func(w http.ResponseWriter, r *http.Request) {
		// Only two chapters are linked, so a crawler that reads anchors instead
		// of the stated count exports two chapters and fails the test.
		fmt.Fprintf(w, `<html><head><title>Ví Dụ - TruyenC</title>
		<script type="application/ld+json" id="book-jsonld">
		{"@type":"Book","name":"Ví Dụ","numberOfPages":"%d"}
		</script></head><body>
		<nav><a href="/">Trang chủ</a></nav>
		<h1>Ví Dụ</h1>
		<a href="/truyen/vi-du/chuong-1">Chương 1</a>
		<a href="/truyen/vi-du/chuong-%d">Chương %d</a>
		</body></html>`, chapters, chapters, chapters)
	})
	mux.HandleFunc("/truyen/vi-du/", func(w http.ResponseWriter, r *http.Request) {
		n, err := strconv.Atoi(strings.TrimPrefix(r.URL.Path, "/truyen/vi-du/chuong-"))
		// A number the site does not have answers 404 forever, exactly as a
		// chapter withdrawn after publication does.
		if err != nil || n < 1 || n > chapters || gone[n] {
			http.NotFound(w, r)
			return
		}
		// The body repeats its own title, and carries a button and a Next.js
		// streaming template that must not reach the PDF.
		fmt.Fprintf(w, `<html><head>
		<script type="application/ld+json" id="chapter-jsonld">
		{"@type":"Article","headline":"Chương %d: Thử nghiệm"}
		</script></head><body>
		<nav><a href="/truyen/vi-du">Mục lục</a></nav>
		<div class="reader-content prose prose-lg max-w-none">
		  <p>Chương %d: Thử nghiệm</p>
		  <p>Đoạn văn thứ nhất của chương %d, viết ra để kiểm tra đường đi của dữ liệu.</p>
		  <p>Đoạn văn thứ hai của chương %d, dài vừa đủ để đếm được số từ.</p>
		  <button>Chương sau</button>
		  <template><p>Khối chờ của trình duyệt</p></template>
		</div></body></html>`, n, n, n, n)
	})
	srv := httptest.NewServer(mux)
	t.Cleanup(srv.Close)
	return srv
}

// The whole pipeline: count, fetch, extract, render.
func TestExportEndToEnd(t *testing.T) {
	srv := fixtureSite(t, 6)
	dir := t.TempDir()

	result, err := Export(context.Background(), Request{
		NovelURL: srv.URL + "/truyen/vi-du",
		OutDir:   dir,
		NoDelay:  true,
		NoCache:  true,
	})
	if err != nil {
		t.Fatalf("Export() error = %v", err)
	}

	if result.Title != "Ví Dụ" {
		t.Errorf("Title = %q, want %q", result.Title, "Ví Dụ")
	}
	// The page links two chapters but states six: the count has to win.
	if result.Chapters != 6 {
		t.Errorf("Chapters = %d, want 6", result.Chapters)
	}
	if result.Words == 0 {
		t.Error("Words = 0, so no chapter text was extracted")
	}

	info, err := os.Stat(result.Path)
	if err != nil {
		t.Fatalf("no PDF at %s: %v", result.Path, err)
	}
	if info.Size() < 1024 {
		t.Errorf("PDF is %d bytes, too small to hold six chapters", info.Size())
	}
	if filepath.Ext(result.Path) != ".pdf" {
		t.Errorf("Path = %q, want a .pdf", result.Path)
	}
}

// The body is found by the site's own class, with no selector supplied, which is
// how the crawler runs against the real site.
func TestExportFindsChapterBodyWithoutASelector(t *testing.T) {
	srv := fixtureSite(t, 3)

	result, err := Export(context.Background(), Request{
		NovelURL: srv.URL + "/truyen/vi-du",
		OutDir:   t.TempDir(),
		NoDelay:  true,
		NoCache:  true,
	})
	if err != nil {
		t.Fatalf("Export() error = %v", err)
	}
	if result.Chapters != 3 {
		t.Errorf("Chapters = %d, want 3", result.Chapters)
	}
	// Two prose paragraphs a chapter. The repeated title, the button and the
	// streaming template must not be in the count.
	if result.Words < 30 {
		t.Errorf("Words = %d, too few for three chapters", result.Words)
	}
}

// An explicit selector overrides the site's class, which is the escape hatch if
// the site ever renames it.
func TestExportHonoursContentSelectorOverride(t *testing.T) {
	srv := fixtureSite(t, 2)

	if _, err := Export(context.Background(), Request{
		NovelURL: srv.URL + "/truyen/vi-du",
		OutDir:   t.TempDir(),
		NoDelay:  true,
		NoCache:  true,
		Content:  truyenc.ContentSelector{Class: "prose"},
	}); err != nil {
		t.Fatalf("Export() with an override error = %v", err)
	}

	_, err := Export(context.Background(), Request{
		NovelURL: srv.URL + "/truyen/vi-du",
		OutDir:   t.TempDir(),
		NoDelay:  true,
		NoCache:  true,
		Content:  truyenc.ContentSelector{Class: "khong-ton-tai"},
	})
	if err == nil {
		t.Error("Export() with an unmatched selector succeeded, want an error")
	}
}

func TestExportCachesPages(t *testing.T) {
	srv := fixtureSite(t, 3)
	cache := filepath.Join(t.TempDir(), "cache")

	for i := 0; i < 2; i++ {
		if _, err := Export(context.Background(), Request{
			NovelURL: srv.URL + "/truyen/vi-du",
			OutDir:   t.TempDir(),
			NoDelay:  true,
			CacheDir: cache,
		}); err != nil {
			t.Fatalf("Export() run %d error = %v", i+1, err)
		}
	}

	entries, err := os.ReadDir(cache)
	if err != nil {
		t.Fatalf("read cache: %v", err)
	}
	// The novel page plus three chapters, each under its own name.
	if len(entries) < 4 {
		t.Errorf("cached %d pages, want at least 4", len(entries))
	}
}

// The site's chapter numbering has holes. A number it does not have is skipped
// and counted rather than failing the export, which would otherwise make a full
// book impossible to fetch.
func TestExportSkipsChaptersTheSiteDoesNotHave(t *testing.T) {
	srv := fixtureSite(t, 5, 3)

	result, err := Export(context.Background(), Request{
		NovelURL: srv.URL + "/truyen/vi-du",
		OutDir:   t.TempDir(),
		NoDelay:  true,
		NoCache:  true,
	})
	if err != nil {
		t.Fatalf("Export() error = %v, want the missing chapter skipped", err)
	}
	if result.Chapters != 4 {
		t.Errorf("Chapters = %d, want 4", result.Chapters)
	}
	if result.Skipped != 1 {
		t.Errorf("Skipped = %d, want 1", result.Skipped)
	}
	if !strings.Contains(result.Summary(), "1 chapter numbers the site does not have") {
		t.Errorf("Summary() = %q, want it to mention the gap", result.Summary())
	}
}

// A book whose every number is absent is a broken crawl, not a book of gaps.
func TestExportFailsWhenEveryChapterIsAbsent(t *testing.T) {
	srv := fixtureSite(t, 3, 1, 2, 3)

	if _, err := Export(context.Background(), Request{
		NovelURL: srv.URL + "/truyen/vi-du",
		OutDir:   t.TempDir(),
		NoDelay:  true,
		NoCache:  true,
	}); err == nil {
		t.Error("Export() = nil error, want a failure when no chapter could be fetched")
	}
}
