package truyenc

import (
	"bytes"
	"fmt"
	"strconv"
	"strings"

	"golang.org/x/net/html"
)

// contentClass is the class the site puts on the chapter body element.
//
// Its other classes are Tailwind utilities that a rebuild can change freely;
// this one names the block. Pass -content-id or -content-class to override it if
// the site ever renames it.
const contentClass = "reader-content"

// Chapter is one fetched chapter, reduced to plain paragraphs.
type Chapter struct {
	Number     int
	Title      string
	URL        string
	Paragraphs []string
}

// Heading is the chapter title to print, falling back to the chapter number
// when the page states no title.
func (c *Chapter) Heading() string {
	if c.Title != "" {
		return c.Title
	}
	return "Chương " + strconv.Itoa(c.Number)
}

// WordCount is a rough word count, used to sanity-check extraction.
func (c *Chapter) WordCount() int {
	n := 0
	for _, p := range c.Paragraphs {
		n += len(strings.Fields(p))
	}
	return n
}

// blockTags end the current paragraph when opened or closed.
var blockTags = map[string]bool{
	"p": true, "div": true, "br": true, "hr": true, "blockquote": true,
	"h1": true, "h2": true, "h3": true, "h4": true, "h5": true, "h6": true,
	"li": true, "ul": true, "ol": true, "tr": true,
}

// skipTags never contribute prose.
//
// Anchors and buttons are included because inside the chapter body they are
// always site chrome — prev/next navigation and reader controls — while the
// prose itself needs neither. Inline emphasis tags (b, i, em) are deliberately
// absent so italics in the prose survive. <template> matters here specifically:
// the site is a Next.js application and its streaming placeholders arrive in
// templates, whose contents are not part of the chapter.
var skipTags = map[string]bool{
	"script": true, "style": true, "noscript": true, "iframe": true, "template": true,
	"form": true, "select": true, "button": true, "textarea": true, "ins": true,
	"a": true, "img": true, "svg": true, "nav": true, "header": true, "footer": true,
}

// ContentSelector names the chapter body element directly, overriding
// contentClass. Both fields are optional; id is tried first.
type ContentSelector struct {
	ID    string
	Class string
}

// ParseChapter extracts a chapter's title and paragraphs.
func ParseChapter(page []byte, ref ChapterRef, sel ContentSelector) (*Chapter, error) {
	doc, err := html.Parse(bytes.NewReader(page))
	if err != nil {
		return nil, fmt.Errorf("parse chapter %s: %w", ref.URL, err)
	}

	content := elementByIDOrClass(doc, sel.ID, sel.Class)
	if content == nil {
		if sel.ID != "" || sel.Class != "" {
			return nil, fmt.Errorf("chapter %s: no element matching the requested content selector", ref.URL)
		}
		content = elementByClass(doc, contentClass)
	}
	if content == nil {
		return nil, fmt.Errorf("chapter %s: no .%s element (the page may be an error page; "+
			"pass -content-id or -content-class if the site renamed it)", ref.URL, contentClass)
	}

	ch := &Chapter{
		Number:     ref.Number,
		Title:      collapseSpaces(jsonLDString(jsonLD(doc, "chapter-jsonld"), "headline")),
		URL:        ref.URL,
		Paragraphs: extractParagraphs(content),
	}
	if len(ch.Paragraphs) == 0 {
		return nil, fmt.Errorf("chapter %s: extracted no text", ref.URL)
	}
	ch.Paragraphs = dropRepeatedTitle(ch.Paragraphs, ch.Title)
	return ch, nil
}

// extractParagraphs walks the content subtree into plain paragraphs.
func extractParagraphs(content *html.Node) []string {
	var b strings.Builder

	var walk func(*html.Node)
	walk = func(n *html.Node) {
		switch n.Type {
		case html.TextNode:
			// The HTML parser has already decoded entities such as &#432;.
			b.WriteString(n.Data)
			return
		case html.ElementNode:
			if skipTags[n.Data] {
				return
			}
			if blockTags[n.Data] {
				b.WriteByte('\n')
			}
		}

		for c := n.FirstChild; c != nil; c = c.NextSibling {
			walk(c)
		}

		if n.Type == html.ElementNode && blockTags[n.Data] {
			b.WriteByte('\n')
		}
	}
	walk(content)

	var paragraphs []string
	for _, line := range strings.Split(b.String(), "\n") {
		if p := collapseSpaces(line); p != "" {
			paragraphs = append(paragraphs, p)
		}
	}
	return paragraphs
}

// dropRepeatedTitle removes a leading paragraph that only repeats the chapter
// title, since the export prints its own heading.
func dropRepeatedTitle(paragraphs []string, title string) []string {
	if len(paragraphs) < 2 || title == "" {
		return paragraphs
	}
	if strings.EqualFold(strings.TrimSpace(paragraphs[0]), strings.TrimSpace(title)) {
		return paragraphs[1:]
	}
	return paragraphs
}
