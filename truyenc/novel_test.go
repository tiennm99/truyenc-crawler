package truyenc

import (
	"net/url"
	"testing"
)

const novelURL = "https://truyenc.net/truyen/vi-du-mot-cuon-truyen"

// novelPage is a novel landing page in the shape these sites share: a heading,
// a short newest-first teaser of the latest chapters, the real chapter list
// (also newest-first), and pagination.
//
// The teaser matters: it links real chapters, so an extractor that collects
// chapter links document-wide picks it up and reorders the book.
const novelPage = `<html><head><title>Ví Dụ Một Cuốn Truyện - TruyenC</title></head><body>
<nav class="breadcrumb"><a href="/">Trang chủ</a><a href="/truyen/vi-du-mot-cuon-truyen">Ví Dụ</a></nav>
<h1>Ví Dụ Một Cuốn Truyện</h1>
<div class="latest"><h3>Chương mới nhất</h3><ul>
  <li><a href="/truyen/vi-du-mot-cuon-truyen/chuong-5">Chương 5</a></li>
  <li><a href="/truyen/vi-du-mot-cuon-truyen/chuong-4">Chương 4</a></li>
</ul></div>
<div id="chuong"><ul class="list-chapter">
  <li><a href="/truyen/vi-du-mot-cuon-truyen/chuong-5">Chương 5: Năm</a></li>
  <li><a href="/truyen/vi-du-mot-cuon-truyen/chuong-4">Chương 4: Bốn</a></li>
  <li><a href="/truyen/vi-du-mot-cuon-truyen/chuong-3">Chương 3: Ba</a></li>
  <li><a href="/truyen/vi-du-mot-cuon-truyen/chuong-2">Chương 2: Hai</a></li>
  <li><a href="/truyen/vi-du-mot-cuon-truyen/chuong-1">Chương 1: Một</a></li>
</ul></div>
<div class="pagination">
  <a href="/truyen/vi-du-mot-cuon-truyen?page=1">1</a>
  <a href="/truyen/vi-du-mot-cuon-truyen?page=2">2</a>
  <a href="/truyen/vi-du-mot-cuon-truyen?page=3">3</a>
  <a href="/truyen/mot-truyen-khac?page=2">Truyện khác</a>
</div>
</body></html>`

func TestParseNovelPage(t *testing.T) {
	novel, err := ParseNovelPage([]byte(novelPage), novelURL)
	if err != nil {
		t.Fatalf("ParseNovelPage() error = %v", err)
	}
	if novel.Title != "Ví Dụ Một Cuốn Truyện" {
		t.Errorf("Title = %q", novel.Title)
	}
	if novel.Slug != "vi-du-mot-cuon-truyen" {
		t.Errorf("Slug = %q", novel.Slug)
	}
	if len(novel.Chapters) != 5 {
		t.Fatalf("got %d chapters, want 5: %+v", len(novel.Chapters), novel.Chapters)
	}
	// The list is newest-first on the page and must come back in reading order.
	for i, ref := range novel.Chapters {
		if ref.Number != i+1 {
			t.Errorf("chapter %d has Number = %d, want %d (%q)", i, ref.Number, i+1, ref.Label)
		}
	}
}

// The two-entry teaser must not win over the five-entry list, and must not add
// duplicates to it.
func TestParseNovelPageIgnoresLatestChaptersTeaser(t *testing.T) {
	novel, err := ParseNovelPage([]byte(novelPage), novelURL)
	if err != nil {
		t.Fatalf("ParseNovelPage() error = %v", err)
	}
	seen := map[string]int{}
	for _, ref := range novel.Chapters {
		seen[ref.URL]++
	}
	for u, n := range seen {
		if n != 1 {
			t.Errorf("%s appears %d times, want once", u, n)
		}
	}
}

func TestParseNovelPageFallsBackToDocumentTitle(t *testing.T) {
	page := `<html><head><title>Tên Truyện - TruyenC</title></head><body>
	<ul><li><a href="/truyen/x/chuong-1">Chương 1</a></li>
	<li><a href="/truyen/x/chuong-2">Chương 2</a></li></ul></body></html>`
	novel, err := ParseNovelPage([]byte(page), "https://truyenc.net/truyen/x")
	if err != nil {
		t.Fatalf("ParseNovelPage() error = %v", err)
	}
	// The site name after the separator is not part of the novel's title.
	if novel.Title != "Tên Truyện" {
		t.Errorf("Title = %q, want %q", novel.Title, "Tên Truyện")
	}
}

func TestParseNovelPageErrorsWithoutChapters(t *testing.T) {
	page := `<html><body><h1>Truyện</h1><p>Không có chương nào.</p></body></html>`
	if _, err := ParseNovelPage([]byte(page), novelURL); err == nil {
		t.Error("ParseNovelPage() = nil error, want a failure when nothing links a chapter")
	}
}

func TestChapterListPages(t *testing.T) {
	base, err := url.Parse(novelURL)
	if err != nil {
		t.Fatal(err)
	}
	pages, err := ChapterListPages([]byte(novelPage), base)
	if err != nil {
		t.Fatalf("ChapterListPages() error = %v", err)
	}
	want := []string{
		"https://truyenc.net/truyen/vi-du-mot-cuon-truyen?page=2",
		"https://truyenc.net/truyen/vi-du-mot-cuon-truyen?page=3",
	}
	if len(pages) != len(want) {
		t.Fatalf("got %v, want %v", pages, want)
	}
	for i := range want {
		if pages[i] != want[i] {
			t.Errorf("page %d = %q, want %q", i, pages[i], want[i])
		}
	}
}

// "?page=1" is the page already fetched, and another novel's pager belongs to
// another novel; following either wastes requests or corrupts the book.
func TestChapterListPagesSkipsFirstPageAndOtherNovels(t *testing.T) {
	base, _ := url.Parse(novelURL)
	pages, err := ChapterListPages([]byte(novelPage), base)
	if err != nil {
		t.Fatal(err)
	}
	for _, p := range pages {
		if p == novelURL || p == novelURL+"?page=1" {
			t.Errorf("%q is the page we already have", p)
		}
		if u, _ := url.Parse(p); u != nil && u.Path != base.Path {
			t.Errorf("%q leaves the novel's own path", p)
		}
	}
}

func TestChapterListPagesHandlesPathPagination(t *testing.T) {
	page := `<html><body><ul><li><a href="/truyen/x/chuong-1">Chương 1</a></li></ul>
	<a href="/truyen/x/trang-2">2</a><a href="/truyen/x/page/3">3</a></body></html>`
	base, _ := url.Parse("https://truyenc.net/truyen/x")
	pages, err := ChapterListPages([]byte(page), base)
	if err != nil {
		t.Fatal(err)
	}
	if len(pages) != 2 {
		t.Fatalf("got %v, want both path-style pages", pages)
	}
}

// Numbering gaps are normal on these sites; the list must not be renumbered or
// have holes filled in.
func TestMergeChapterRefsKeepsGapsAndDropsDuplicates(t *testing.T) {
	first := []ChapterRef{{URL: "/c/1", Number: 1}, {URL: "/c/2", Number: 2}}
	second := []ChapterRef{{URL: "/c/2", Number: 2}, {URL: "/c/5", Number: 5}}
	merged := MergeChapterRefs(first, second)

	got := make([]int, 0, len(merged))
	for _, ref := range merged {
		got = append(got, ref.Number)
	}
	if len(got) != 3 || got[0] != 1 || got[1] != 2 || got[2] != 5 {
		t.Errorf("merged numbers = %v, want [1 2 5]", got)
	}
}

// List pages arriving out of order must still produce one ordered book.
func TestMergeChapterRefsOrdersPagesFetchedOutOfOrder(t *testing.T) {
	late := []ChapterRef{{URL: "/c/9", Number: 9}, {URL: "/c/10", Number: 10}}
	early := []ChapterRef{{URL: "/c/1", Number: 1}, {URL: "/c/2", Number: 2}}
	merged := MergeChapterRefs(late, early)

	for i, want := range []int{1, 2, 9, 10} {
		if merged[i].Number != want {
			t.Fatalf("merged = %+v, want ascending 1 2 9 10", merged)
		}
	}
}

// Without numbers there is nothing to sort by, so the site's order is kept and
// only reversed when it runs newest-first.
func TestSortChaptersReversesUnnumberedDescendingList(t *testing.T) {
	refs := []ChapterRef{
		{URL: "/c/c", Label: "Hồi kết"},
		{URL: "/c/b", Label: "Giữa truyện"},
		{URL: "/c/a", Label: "Mở đầu"},
	}
	got := sortChapters(refs)
	if got[0].Label != "Hồi kết" {
		t.Errorf("an unnumbered list with no direction to read was reordered: %+v", got)
	}
}

func TestChapterNumber(t *testing.T) {
	tests := []struct {
		label, path string
		want        int
	}{
		{"Chương 12: Tên hồi", "/truyen/x/chuong-12", 12},
		{"Chuong 7", "/truyen/x/7", 7},
		{"12", "/truyen/x/chuong-12", 12},
		{"Tên hồi không số", "/truyen/x/chuong-99", 99},
		// A novel id in the path must not be read as a chapter number.
		{"Chương 3", "/truyen/x-1670/chuong-3", 3},
		{"Ngoại truyện", "/truyen/x/ngoai-truyen", 0},
	}
	for _, tt := range tests {
		if got := chapterNumber(tt.label, tt.path); got != tt.want {
			t.Errorf("chapterNumber(%q, %q) = %d, want %d", tt.label, tt.path, got, tt.want)
		}
	}
}

// Pagination controls are bare numbers in a nav block, exactly like some
// chapter labels; only the URL settles which is which.
func TestChapterRefsRejectsPaginationLinks(t *testing.T) {
	page := `<html><body><div class="pagination">
	<a href="/truyen/x?page=2">2</a><a href="/truyen/x?page=3">3</a></div>
	<ul><li><a href="/truyen/x/chuong-1">Chương 1</a></li>
	<li><a href="/truyen/x/chuong-2">Chương 2</a></li></ul></body></html>`
	novel, err := ParseNovelPage([]byte(page), "https://truyenc.net/truyen/x")
	if err != nil {
		t.Fatalf("ParseNovelPage() error = %v", err)
	}
	if len(novel.Chapters) != 2 {
		t.Fatalf("got %d chapters, want 2: %+v", len(novel.Chapters), novel.Chapters)
	}
}
