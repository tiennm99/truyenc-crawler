package truyenc

import (
	"bytes"
	"fmt"
	"strings"
	"testing"

	"golang.org/x/net/html"
)

func parse(t *testing.T, page string) *html.Node {
	t.Helper()
	doc, err := html.Parse(bytes.NewReader([]byte(page)))
	if err != nil {
		t.Fatal(err)
	}
	return doc
}

// A chapter index has far more characters than a short chapter, so a scorer
// that only weighed text length would export the index instead of the prose.
func TestFindContentPrefersProseOverALongerLinkList(t *testing.T) {
	var links strings.Builder
	for i := 1; i <= 200; i++ {
		links.WriteString(`<li><a href="/truyen/x/chuong-1">Chương một của một cuốn truyện</a></li>`)
	}
	page := `<html><body>
	<div id="index"><ul>` + links.String() + `</ul></div>
	<div id="prose"><p>` + strings.Repeat("Một câu văn xuôi bình thường. ", 20) + `</p></div>
	</body></html>`

	got := FindContent(parse(t, page), nil)
	if got == nil || attr(got, "id") != "prose" {
		t.Fatalf("selected %q, want the prose block", nodeDescription(got))
	}
}

// A wrapper around a single content block is not the content block: its
// siblings are the site's furniture, so the inner one is the tighter fit.
func TestFindContentPrefersTheContentBlockOverItsWrapper(t *testing.T) {
	page := `<html><body><div id="outer"><div id="inner"><p>` +
		strings.Repeat("Một câu văn xuôi bình thường. ", 20) + `</p></div></div></body></html>`

	got := FindContent(parse(t, page), nil)
	if got == nil || attr(got, "id") != "inner" {
		t.Fatalf("selected %q, want the inner block", nodeDescription(got))
	}
}

// The body is mostly empty spans filled in by CSS, so counting DOM text alone
// scores it near zero and hands the page to whichever block has real text.
func TestFindContentCountsCSSInjectedWords(t *testing.T) {
	var body strings.Builder
	words := map[string]string{}
	for i := 0; i < 200; i++ {
		class := fmt.Sprintf("w%d", i)
		words[class] = "chữ"
		body.WriteString(`<span class="` + class + `"></span> `)
	}
	page := `<html><body>
	<div id="menu"><p>` + strings.Repeat("Mục lục thể loại truyện. ", 15) + `</p></div>
	<div id="prose"><p>` + body.String() + `</p></div>
	</body></html>`

	got := FindContent(parse(t, page), words)
	if got == nil || attr(got, "id") != "prose" {
		t.Fatalf("selected %q, want the CSS-filled prose block", nodeDescription(got))
	}

	// Without the CSS words the same block is empty markup, which is exactly
	// the silent failure this guards: it loses, and the menu is exported.
	if blind := FindContent(parse(t, page), nil); blind != nil && attr(blind, "id") == "prose" {
		t.Error("the prose block won without counting CSS words, so this no longer tests anything")
	}
}

// Nothing on the page is a chapter, and saying so is what stops an empty
// chapter reaching the PDF.
func TestFindContentReturnsNilWhenNothingIsLongEnough(t *testing.T) {
	page := `<html><body><div><p>Ngắn quá.</p></div></body></html>`
	if got := FindContent(parse(t, page), nil); got != nil {
		t.Errorf("selected %q, want nil", nodeDescription(got))
	}
}

func TestElementByIDOrClass(t *testing.T) {
	doc := parse(t, `<html><body><div id="a"><p>x</p></div><div class="b c"><p>y</p></div></body></html>`)

	if got := ElementByIDOrClass(doc, "a", ""); got == nil || attr(got, "id") != "a" {
		t.Errorf("id lookup selected %q", nodeDescription(got))
	}
	if got := ElementByIDOrClass(doc, "", "c"); got == nil || !hasClass(got, "c") {
		t.Errorf("class lookup selected %q", nodeDescription(got))
	}
	// The id is tried first, so a stale class does not silently win.
	if got := ElementByIDOrClass(doc, "a", "c"); got == nil || attr(got, "id") != "a" {
		t.Errorf("with both set, selected %q, want the id match", nodeDescription(got))
	}
	if got := ElementByIDOrClass(doc, "nope", "nope"); got != nil {
		t.Errorf("selected %q, want nil", nodeDescription(got))
	}
}

// nodeDescription names a node in a failure message.
func nodeDescription(n *html.Node) string {
	if n == nil {
		return "<nil>"
	}
	desc := n.Data
	if id := attr(n, "id"); id != "" {
		desc += "#" + id
	}
	if class := attr(n, "class"); class != "" {
		desc += "." + class
	}
	return desc
}
