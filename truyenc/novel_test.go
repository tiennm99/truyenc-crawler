package truyenc

import (
	"bytes"
	"strconv"
	"testing"

	"golang.org/x/net/html"
)

const novelURL = "https://truyenc.net/truyen/vi-du"

// novelPage builds a landing page in the site's shape: the chapter count stated
// in JSON-LD, and only a couple of chapters actually linked.
func novelPage(count string) []byte {
	return []byte(`<html><head><title>Ví Dụ - TruyenC</title>
	<script type="application/ld+json" id="book-jsonld">
	{"@type":"Book","name":"Ví Dụ","numberOfPages":"` + count + `"}
	</script></head><body>
	<h1>Ví Dụ (trang)</h1>
	<a href="/truyen/vi-du/chuong-1">Chương 1</a>
	<a href="/truyen/vi-du/chuong-4">Chương 4</a>
	</body></html>`)
}

// The stated count is the whole book; the anchors are only a teaser.
func TestParseNovelPageUsesStatedChapterCount(t *testing.T) {
	novel, err := ParseNovelPage(novelPage("4"), novelURL)
	if err != nil {
		t.Fatalf("ParseNovelPage() error = %v", err)
	}
	if len(novel.Chapters) != 4 {
		t.Fatalf("got %d chapters, want 4", len(novel.Chapters))
	}
	for i, ref := range novel.Chapters {
		wantNum := i + 1
		wantURL := "https://truyenc.net/truyen/vi-du/chuong-" + strconv.Itoa(wantNum)
		if ref.Number != wantNum {
			t.Errorf("chapter %d: Number = %d, want %d", i, ref.Number, wantNum)
		}
		if ref.URL != wantURL {
			t.Errorf("chapter %d: URL = %q, want %q", i, ref.URL, wantURL)
		}
	}
}

// The JSON-LD name is the bare novel title; the <h1> on this site carries extra
// wording, so it must not win.
func TestParseNovelPagePrefersJSONLDTitle(t *testing.T) {
	novel, err := ParseNovelPage(novelPage("2"), novelURL)
	if err != nil {
		t.Fatalf("ParseNovelPage() error = %v", err)
	}
	if novel.Title != "Ví Dụ" {
		t.Errorf("Title = %q, want %q", novel.Title, "Ví Dụ")
	}
	if novel.Slug != "vi-du" {
		t.Errorf("Slug = %q, want %q", novel.Slug, "vi-du")
	}
}

// Without a stated count there is nothing to count to, so the links the page
// does carry are all there is.
func TestParseNovelPageFallsBackToLinkedChapters(t *testing.T) {
	page := []byte(`<html><head><title>Ví Dụ - TruyenC</title></head><body>
	<a href="/truyen/vi-du/chuong-3">Chương 3</a>
	<a href="/truyen/vi-du/chuong-1">Chương 1</a>
	<a href="/truyen/vi-du/chuong-1">Chương 1 lần nữa</a>
	<a href="https://khac.net/truyen/vi-du/chuong-9">Truyện khác</a>
	<a href="/truyen/vi-du">Mục lục</a>
	</body></html>`)

	novel, err := ParseNovelPage(page, novelURL)
	if err != nil {
		t.Fatalf("ParseNovelPage() error = %v", err)
	}
	// Deduplicated, sorted into reading order, and limited to this host.
	want := []int{1, 3}
	if len(novel.Chapters) != len(want) {
		t.Fatalf("got %d chapters, want %d: %+v", len(novel.Chapters), len(want), novel.Chapters)
	}
	for i, n := range want {
		if novel.Chapters[i].Number != n {
			t.Errorf("chapter %d: Number = %d, want %d", i, novel.Chapters[i].Number, n)
		}
	}
	// No <h1> and no JSON-LD: the site name has to come off the document title.
	if novel.Title != "Ví Dụ" {
		t.Errorf("Title = %q, want the document title without the site name", novel.Title)
	}
}

func TestParseNovelPageErrorsWithoutChapters(t *testing.T) {
	page := []byte(`<html><head><title>Ví Dụ - TruyenC</title></head>
	<body><a href="/tac-gia/ai-do">Tác giả</a></body></html>`)
	if _, err := ParseNovelPage(page, novelURL); err == nil {
		t.Error("ParseNovelPage() = nil error, want a failure when nothing yields chapters")
	}
}

// A count of zero is not a book; it must not silently export nothing.
func TestParseNovelPageErrorsOnZeroCount(t *testing.T) {
	page := []byte(`<html><head>
	<script type="application/ld+json" id="book-jsonld">
	{"name":"Ví Dụ","numberOfPages":"0"}
	</script></head><body></body></html>`)
	if _, err := ParseNovelPage(page, novelURL); err == nil {
		t.Error("ParseNovelPage() = nil error, want a failure on a zero count")
	}
}

// The count is quoted in the site's JSON-LD, but a bare number is just as valid
// JSON-LD and must work too.
func TestJSONLDIntAcceptsStringsAndNumbers(t *testing.T) {
	cases := []struct {
		raw  string
		want int
	}{
		{`{"numberOfPages":"2097"}`, 2097},
		{`{"numberOfPages":2097}`, 2097},
		{`{"numberOfPages":" 12 "}`, 12},
		{`{"numberOfPages":"abc"}`, 0},
		{`{}`, 0},
	}
	for _, c := range cases {
		page := []byte(`<html><head><script type="application/ld+json" id="book-jsonld">` +
			c.raw + `</script></head><body></body></html>`)
		doc := mustParse(page)
		if got := jsonLDInt(jsonLD(doc, "book-jsonld"), "numberOfPages"); got != c.want {
			t.Errorf("jsonLDInt(%s) = %d, want %d", c.raw, got, c.want)
		}
	}
}

// A malformed or missing block must not panic or fail; every caller has a
// fallback.
func TestJSONLDToleratesMissingAndMalformedBlocks(t *testing.T) {
	doc := mustParse([]byte(`<html><head>
	<script type="application/ld+json" id="book-jsonld">{not json}</script>
	</head><body></body></html>`))
	if got := jsonLD(doc, "book-jsonld"); got != nil {
		t.Errorf("jsonLD() on malformed JSON = %v, want nil", got)
	}
	if got := jsonLD(doc, "absent-jsonld"); got != nil {
		t.Errorf("jsonLD() on a missing block = %v, want nil", got)
	}
	if got := jsonLDString(nil, "name"); got != "" {
		t.Errorf("jsonLDString(nil) = %q, want empty", got)
	}
}

// mustParse parses fixture HTML, which is always well-formed here.
func mustParse(page []byte) *html.Node {
	doc, err := html.Parse(bytes.NewReader(page))
	if err != nil {
		panic(err)
	}
	return doc
}
