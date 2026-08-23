package export

import (
	"context"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/tiennm99dev/truyenc-crawler/truyenc"
)

// fixtureSite serves a small novel laid out the way these sites are: a
// paginated, newest-first chapter list, and chapter pages whose body is partly
// supplied by CSS.
//
// It exists because the real site is behind a JavaScript challenge and cannot
// be reached from a test, and because the parts most likely to break are the
// joins between fetching, pagination, ordering and rendering rather than any one
// of them alone.
func fixtureSite(t *testing.T, chapters int) *httptest.Server {
	t.Helper()
	const perPage = 3

	mux := http.NewServeMux()
	mux.HandleFunc("/truyen/vi-du", func(w http.ResponseWriter, r *http.Request) {
		page := 1
		if p := r.URL.Query().Get("page"); p == "2" {
			page = 2
		}

		var list, pager strings.Builder
		// Newest first, as the site presents it.
		for n := chapters - (page-1)*perPage; n > chapters-page*perPage && n >= 1; n-- {
			fmt.Fprintf(&list, `<li><a href="/truyen/vi-du/chuong-%d">Chương %d</a></li>`, n, n)
		}
		for p := 1; p <= (chapters+perPage-1)/perPage; p++ {
			fmt.Fprintf(&pager, `<a href="/truyen/vi-du?page=%d">%d</a>`, p, p)
		}

		fmt.Fprintf(w, `<html><head><title>Ví Dụ - TruyenC</title></head><body>
		<nav class="breadcrumb"><a href="/">Trang chủ</a></nav>
		<h1>Ví Dụ</h1>
		<div class="list-chapter"><ul>%s</ul></div>
		<div class="pagination">%s</div></body></html>`, list.String(), pager.String())
	})
	mux.HandleFunc("/truyen/vi-du/", func(w http.ResponseWriter, r *http.Request) {
		label := strings.TrimPrefix(r.URL.Path, "/truyen/vi-du/")
		fmt.Fprintf(w, `<html><head><style>.wx:before{content:"m\1ED9t"}</style></head><body>
		<nav class="chapter-nav"><a href="/truyen/vi-du">Mục lục</a></nav>
		<div class="wrap"><h2>%s</h2>
		<div class="ads">Quảng cáo xin mời bạn đọc ghé xem những truyện khác của trang</div>
		<div class="noi-dung">
		  <p>Đoạn <span class="wx"></span> của %s, viết ra để kiểm tra đường đi của dữ liệu.</p>
		  <p>Đoạn hai của %s, dài vừa đủ để khối nội dung này thắng điểm khi chấm.</p>
		  <p>Đoạn ba của %s, cũng dài vừa đủ để cộng thêm vào điểm của khối trên.</p>
		</div></div></body></html>`, label, label, label, label)
	})
	srv := httptest.NewServer(mux)
	t.Cleanup(srv.Close)
	return srv
}

// The whole pipeline: fetch, paginate, order, extract, render.
func TestExportEndToEnd(t *testing.T) {
	srv := fixtureSite(t, 6)
	dir := t.TempDir()

	result, err := Export(context.Background(), Request{
		NovelURL: srv.URL + "/truyen/vi-du",
		OutDir:   dir,
		NoDelay:  true,
		NoCache:  true,
		Content:  contentSelectorForFixture(),
	})
	if err != nil {
		t.Fatalf("Export() error = %v", err)
	}

	if result.Title != "Ví Dụ" {
		t.Errorf("Title = %q", result.Title)
	}
	// Six chapters across two list pages: the pagination has to be followed.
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

// Scoring has to find the body on its own, since that is how the crawler runs
// against the real site.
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
	// Three paragraphs a chapter, and the CSS-injected word among them; the ad
	// block and the navigation must not be in the count.
	if result.Words < 30 {
		t.Errorf("Words = %d, too few for three chapters", result.Words)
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
	// The novel page plus three chapters. A shared cache entry for the list
	// pages would show up here as a missing file.
	if len(entries) < 4 {
		t.Errorf("cached %d pages, want at least 4", len(entries))
	}
}

// contentSelectorForFixture names the fixture's body block, exercising the
// override path alongside the scoring one.
func contentSelectorForFixture() truyenc.ContentSelector {
	return truyenc.ContentSelector{Class: "noi-dung"}
}
