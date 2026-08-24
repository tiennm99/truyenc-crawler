package truyenc

import (
	"strings"
	"testing"
)

var testRef = ChapterRef{Number: 7, URL: "https://truyenc.net/truyen/vi-du/chuong-7"}

// chapterPage builds a chapter in the site's shape: the title in JSON-LD, the
// body in a .reader-content block, and reader chrome around and inside it.
const chapterPageHTML = `<html><head>
<script type="application/ld+json" id="chapter-jsonld">
{"@type":"Article","headline":"Chương 7:  Thử nghiệm"}
</script></head><body>
<nav><a href="/truyen/vi-du">Mục lục</a></nav>
<div class="reader-content prose prose-lg">
  <p>Đoạn văn thứ nhất, viết ra để kiểm tra việc bóc tách nội dung.</p>
  <p>Đoạn văn thứ hai, cũng viết ra cho đủ hai đoạn.</p>
  <a href="/truyen/vi-du/chuong-8">Chương sau</a>
  <button>Cài đặt</button>
  <template><p>Khối chờ của trình duyệt</p></template>
  <script>console.log("theo dõi")</script>
</div>
<footer>Bản quyền</footer></body></html>`

func TestParseChapter(t *testing.T) {
	ch, err := ParseChapter([]byte(chapterPageHTML), testRef, ContentSelector{})
	if err != nil {
		t.Fatalf("ParseChapter() error = %v", err)
	}

	// Taken from JSON-LD, with the site's doubled space collapsed.
	if ch.Title != "Chương 7: Thử nghiệm" {
		t.Errorf("Title = %q, want the JSON-LD headline", ch.Title)
	}
	if ch.Number != 7 {
		t.Errorf("Number = %d, want 7", ch.Number)
	}
	if len(ch.Paragraphs) != 2 {
		t.Fatalf("got %d paragraphs, want 2: %q", len(ch.Paragraphs), ch.Paragraphs)
	}

	body := strings.Join(ch.Paragraphs, "\n")
	// Everything that is chrome rather than prose has to be gone: the
	// navigation outside the block, and the link, button, template and script
	// inside it.
	for _, unwanted := range []string{"Mục lục", "Chương sau", "Cài đặt", "Khối chờ", "theo dõi", "Bản quyền"} {
		if strings.Contains(body, unwanted) {
			t.Errorf("paragraphs contain chrome %q:\n%s", unwanted, body)
		}
	}
	if ch.WordCount() == 0 {
		t.Error("WordCount() = 0")
	}
}

// The body opens by repeating its own title, and the export prints its own
// heading, so that first paragraph must go.
func TestParseChapterDropsRepeatedTitle(t *testing.T) {
	page := `<html><head>
	<script type="application/ld+json" id="chapter-jsonld">{"headline":"Chương 7: Thử nghiệm"}</script>
	</head><body><div class="reader-content">
	<p>Chương 7: Thử nghiệm</p>
	<p>Đoạn văn thứ nhất, viết ra để kiểm tra việc bóc tách nội dung.</p>
	<p>Đoạn văn thứ hai, cũng viết ra cho đủ hai đoạn.</p>
	</div></body></html>`

	ch, err := ParseChapter([]byte(page), testRef, ContentSelector{})
	if err != nil {
		t.Fatalf("ParseChapter() error = %v", err)
	}
	if len(ch.Paragraphs) != 2 {
		t.Fatalf("got %d paragraphs, want 2: %q", len(ch.Paragraphs), ch.Paragraphs)
	}
	if strings.EqualFold(ch.Paragraphs[0], ch.Title) {
		t.Errorf("first paragraph still repeats the title: %q", ch.Paragraphs[0])
	}
}

// Without a JSON-LD headline the number is all there is to print.
func TestChapterHeadingFallsBackToTheNumber(t *testing.T) {
	page := `<html><body><div class="reader-content">
	<p>Đoạn văn duy nhất, viết ra để kiểm tra tiêu đề dự phòng.</p>
	</div></body></html>`

	ch, err := ParseChapter([]byte(page), testRef, ContentSelector{})
	if err != nil {
		t.Fatalf("ParseChapter() error = %v", err)
	}
	if got := ch.Heading(); got != "Chương 7" {
		t.Errorf("Heading() = %q, want %q", got, "Chương 7")
	}
}

func TestChapterHeadingPrefersTheTitle(t *testing.T) {
	ch := &Chapter{Number: 7, Title: "Chương 7: Thử nghiệm"}
	if got := ch.Heading(); got != "Chương 7: Thử nghiệm" {
		t.Errorf("Heading() = %q, want the title", got)
	}
}

func TestParseChapterHonoursContentSelector(t *testing.T) {
	page := `<html><body>
	<div class="reader-content"><p>Khối mà trang thường dùng cho nội dung.</p></div>
	<div id="that-su"><p>Khối được chỉ định rõ ràng qua tham số dòng lệnh.</p></div>
	</body></html>`

	ch, err := ParseChapter([]byte(page), testRef, ContentSelector{ID: "that-su"})
	if err != nil {
		t.Fatalf("ParseChapter() error = %v", err)
	}
	if !strings.Contains(strings.Join(ch.Paragraphs, "\n"), "chỉ định rõ ràng") {
		t.Errorf("selector was ignored; got %q", ch.Paragraphs)
	}
}

// A selector that matches nothing is a mistake worth reporting, not a reason to
// quietly fall back and export the wrong block.
func TestParseChapterErrorsOnUnmatchedSelector(t *testing.T) {
	page := `<html><body><div class="reader-content"><p>Nội dung nào đó ở đây.</p></div></body></html>`
	if _, err := ParseChapter([]byte(page), testRef, ContentSelector{Class: "khong-ton-tai"}); err == nil {
		t.Error("ParseChapter() = nil error, want a failure on an unmatched selector")
	}
}

// A page with no body block is a fetch that went wrong — an error page, a
// redirect — not a chapter that happens to be empty.
func TestParseChapterErrorsWithoutABodyBlock(t *testing.T) {
	page := `<html><body><div class="something-else"><p>Không phải nội dung chương.</p></div></body></html>`
	if _, err := ParseChapter([]byte(page), testRef, ContentSelector{}); err == nil {
		t.Error("ParseChapter() = nil error, want a failure when .reader-content is absent")
	}
}

func TestElementByIDOrClass(t *testing.T) {
	doc := mustParse([]byte(`<html><body>
	<div id="a">theo id</div><div class="b c">theo class</div>
	</body></html>`))

	if n := elementByIDOrClass(doc, "a", ""); n == nil || nodeText(n) != "theo id" {
		t.Error("elementByIDOrClass() did not match on id")
	}
	// A class token has to match as a whole token, not as a substring.
	if n := elementByIDOrClass(doc, "", "c"); n == nil || nodeText(n) != "theo class" {
		t.Error("elementByIDOrClass() did not match on class")
	}
	// The id is tried first.
	if n := elementByIDOrClass(doc, "a", "b"); n == nil || nodeText(n) != "theo id" {
		t.Error("elementByIDOrClass() did not prefer the id")
	}
	if n := elementByIDOrClass(doc, "", ""); n != nil {
		t.Error("elementByIDOrClass() matched with nothing requested")
	}
	if n := elementByIDOrClass(doc, "z", "z"); n != nil {
		t.Error("elementByIDOrClass() matched an absent id and class")
	}
}
