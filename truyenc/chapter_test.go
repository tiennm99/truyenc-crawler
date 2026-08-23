package truyenc

import (
	"strings"
	"testing"
)

// chapterPage is a chapter page in the shape these sites share: navigation
// above and below the body, an ad slot and a comment block inside the page, and
// a body whose text is partly served through CSS :before rules rather than
// markup.
//
// The CSS trick is the one that fails silently: the spans are empty, so reading
// DOM text alone drops those words without any error, and the export looks fine
// until it is read.
const chapterPage = `<html><head><style>
.w-a1b2:before { content: "s\00E1ng"; }
.w-c3d4:before { content: "tr\1EDDi"; }
</style></head><body>
<nav class="chapter-nav"><a href="/truyen/x/chuong-2">Chương trước</a><a href="/truyen/x/chuong-4">Chương sau</a></nav>
<div class="container">
  <h2>Chương 3</h2>
  <div class="ads">Quảng cáo mời bạn xem thêm truyện khác trên trang của chúng tôi ngay hôm nay</div>
  <div id="noi-dung">
    <p>Buổi <span class="w-a1b2"></span> hôm ấy, bầu <span class="w-c3d4"></span> trong xanh lạ thường.</p>
    <p>Đoạn văn thứ hai được viết ra chỉ để kiểm tra bộ tách chữ của chương truyện.</p>
    <p>Đoạn văn thứ ba cũng vậy, dài vừa đủ để khối nội dung này thắng điểm.</p>
    <div class="signature">[Truyện được đăng tải tại một trang nào đó]</div>
  </div>
  <div class="comments"><p>Một bình luận của người đọc nào đó ở bên dưới chương truyện này.</p></div>
</div>
<footer><a href="/">Trang chủ</a></footer>
</body></html>`

var chapter3 = ChapterRef{Label: "Chương 3", URL: "https://truyenc.net/truyen/x/chuong-3", Number: 3}

func TestParseChapter(t *testing.T) {
	ch, err := ParseChapter([]byte(chapterPage), chapter3, ContentSelector{})
	if err != nil {
		t.Fatalf("ParseChapter() error = %v", err)
	}
	text := strings.Join(ch.Paragraphs, "\n")

	// The words the stylesheet supplies must be back in the prose.
	for _, word := range []string{"sáng", "trời"} {
		if !strings.Contains(text, word) {
			t.Errorf("CSS-injected word %q missing from:\n%s", word, text)
		}
	}
	// And the site's own furniture must not be.
	for _, junk := range []string{"Quảng cáo", "bình luận", "Chương trước", "đăng tải"} {
		if strings.Contains(text, junk) {
			t.Errorf("kept site furniture %q in:\n%s", junk, text)
		}
	}
	if len(ch.Paragraphs) != 3 {
		t.Errorf("got %d paragraphs, want 3:\n%s", len(ch.Paragraphs), text)
	}
}

// The heading is printed by the exporter, so a body that opens by repeating it
// would print it twice.
func TestParseChapterDropsRepeatedTitle(t *testing.T) {
	page := `<html><body><div><p>Chương 3</p>
	<p>Đoạn văn mở đầu của chương, đủ dài để khối này được chọn làm nội dung chính.</p>
	<p>Đoạn văn thứ hai của chương, cũng đủ dài để cộng thêm điểm cho khối nội dung.</p>
	</div></body></html>`
	ch, err := ParseChapter([]byte(page), chapter3, ContentSelector{})
	if err != nil {
		t.Fatalf("ParseChapter() error = %v", err)
	}
	if strings.TrimSpace(ch.Paragraphs[0]) == "Chương 3" {
		t.Errorf("first paragraph still repeats the heading: %q", ch.Paragraphs[0])
	}
}

func TestParseChapterHonoursContentSelector(t *testing.T) {
	ch, err := ParseChapter([]byte(chapterPage), chapter3, ContentSelector{ID: "noi-dung"})
	if err != nil {
		t.Fatalf("ParseChapter() error = %v", err)
	}
	if len(ch.Paragraphs) != 3 {
		t.Errorf("got %d paragraphs, want 3: %v", len(ch.Paragraphs), ch.Paragraphs)
	}
}

// A selector that matches nothing must fail loudly. Falling back to scoring
// would hide the typo and quietly export a different block.
func TestParseChapterErrorsOnUnmatchedSelector(t *testing.T) {
	_, err := ParseChapter([]byte(chapterPage), chapter3, ContentSelector{ID: "khong-ton-tai"})
	if err == nil {
		t.Error("ParseChapter() = nil error, want a failure for an unmatched selector")
	}
}

// A challenge or error page reaching the extractor must be reported, not turned
// into an empty chapter.
func TestParseChapterErrorsOnPageWithoutProse(t *testing.T) {
	page := `<html><head><title>Just a moment...</title></head><body>
	<div><a href="/">Trang chủ</a></div></body></html>`
	if _, err := ParseChapter([]byte(page), chapter3, ContentSelector{}); err == nil {
		t.Error("ParseChapter() = nil error, want a failure on a page with no chapter text")
	}
}

func TestChapterHeading(t *testing.T) {
	tests := []struct{ label, want string }{
		{"Chương 3: Tên hồi", "Chương 3: Tên hồi"},
		{"12", "Chương 12"},
		{"", "Chương"},
	}
	for _, tt := range tests {
		ch := &Chapter{Label: tt.label}
		if got := ch.Heading(); got != tt.want {
			t.Errorf("Heading() for %q = %q, want %q", tt.label, got, tt.want)
		}
	}
}

func TestParseWordClasses(t *testing.T) {
	css := []byte(`.a:before{content:"m\1ED9t"} .b::before { content : "hai" } .c:after{content:"ba"}`)
	words := ParseWordClasses(css)
	if words["a"] != "một" {
		t.Errorf("escaped word = %q, want %q", words["a"], "một")
	}
	if words["b"] != "hai" {
		t.Errorf("double-colon rule = %q, want %q", words["b"], "hai")
	}
	// :after is decoration, not prose the DOM is missing.
	if _, ok := words["c"]; ok {
		t.Error("an :after rule was treated as a missing word")
	}
}
