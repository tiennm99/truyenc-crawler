package truyenc

import (
	"bytes"
	"fmt"
	"strconv"
	"strings"

	"golang.org/x/net/html"
)

// Chapter is one fetched chapter, reduced to plain paragraphs.
type Chapter struct {
	Label      string
	URL        string
	Paragraphs []string
}

// Heading is the chapter title to print. Labels are often a bare number, which
// reads poorly as a heading, so those get the Vietnamese word for "chapter".
func (c *Chapter) Heading() string {
	label := strings.TrimSpace(c.Label)
	if label == "" {
		return "Chương"
	}
	if _, err := strconv.Atoi(label); err == nil {
		return "Chương " + label
	}
	return label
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
// Anchors are included because inside a chapter body they are always site
// chrome: prev/next navigation and any call-to-action are links, while novel
// prose does not need one. Inline emphasis tags (b, i, em) are deliberately
// absent so italics in the prose survive.
var skipTags = map[string]bool{
	"script": true, "style": true, "noscript": true, "iframe": true,
	"ins": true, "form": true, "select": true, "button": true, "textarea": true,
	"a": true, "img": true, "svg": true, "nav": true, "header": true, "footer": true,
}

// junkClasses marks containers sites inject into or around a chapter body.
// Their whole subtree is dropped.
//
// Matched as exact class tokens, not substrings: a substring rule for "ad"
// swallows any class containing those letters, and Vietnamese class names hit
// that often. The list is deliberately generic — the markup of the target site
// could not be inspected while writing this, because it is behind a JavaScript
// challenge — so it covers what these sites share rather than what one of them
// names its blocks. When something site-specific survives into the PDF, the fix
// is -content-id or -content-class, which selects the body directly.
var junkClasses = map[string]bool{
	"ads": true, "ad": true, "adsbygoogle": true, "advertisement": true, "banner": true,
	"share": true, "social": true, "sponsor": true,
	"comment": true, "comments": true, "comment-list": true,
	"breadcrumb": true, "breadcrumbs": true, "pagination": true, "paging": true,
	"related": true, "signature": true, "watermark": true,
	"chapter-nav": true, "chapter-control": true, "control": true,
}

// hasJunkClass reports whether a node is an injected non-prose container.
func hasJunkClass(n *html.Node) bool {
	for _, tok := range strings.Fields(attr(n, "class")) {
		if junkClasses[tok] {
			return true
		}
	}
	return false
}

// ContentSelector names the chapter body element directly, skipping the scoring
// in FindContent. Both fields are optional; id is tried first.
type ContentSelector struct {
	ID    string
	Class string
}

// ParseChapter extracts a chapter's paragraphs, restoring the words the site
// serves through CSS :before rules instead of markup.
func ParseChapter(page []byte, ref ChapterRef, sel ContentSelector) (*Chapter, error) {
	doc, err := html.Parse(bytes.NewReader(page))
	if err != nil {
		return nil, fmt.Errorf("parse chapter %s: %w", ref.URL, err)
	}
	words := ParseWordClasses(page)

	content := ElementByIDOrClass(doc, sel.ID, sel.Class)
	if content == nil {
		if sel.ID != "" || sel.Class != "" {
			return nil, fmt.Errorf("chapter %s: no element matching the requested content selector", ref.URL)
		}
		content = FindContent(doc, words)
	}
	if content == nil {
		return nil, fmt.Errorf("chapter %s: found no block of chapter text (the page may be an "+
			"error or challenge page; pass -content-id or -content-class to name the body)", ref.URL)
	}

	ch := &Chapter{
		Label:      ref.Label,
		URL:        ref.URL,
		Paragraphs: extractParagraphs(content, words),
	}
	if len(ch.Paragraphs) == 0 {
		return nil, fmt.Errorf("chapter %s: extracted no text", ref.URL)
	}
	ch.Paragraphs = dropRepeatedTitle(ch.Paragraphs, ref.Label)
	return ch, nil
}

// extractParagraphs walks the content subtree into plain paragraphs, replacing
// each word-carrying element with the word its CSS rule injects.
func extractParagraphs(content *html.Node, words map[string]string) []string {
	var b strings.Builder

	var walk func(*html.Node)
	walk = func(n *html.Node) {
		switch n.Type {
		case html.TextNode:
			// The HTML parser has already decoded entities such as &#432;.
			b.WriteString(n.Data)
			return
		case html.ElementNode:
			if skipTags[n.Data] || hasJunkClass(n) {
				return
			}
			// These elements are empty in the markup; the CSS word replaces them.
			if word, ok := injectedWord(n, words); ok {
				b.WriteString(word)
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

// injectedWord returns the word a node's class supplies via CSS, if any.
func injectedWord(n *html.Node, words map[string]string) (string, bool) {
	class := attr(n, "class")
	if class == "" {
		return "", false
	}
	for _, tok := range strings.Fields(class) {
		if word, ok := words[tok]; ok {
			return word, true
		}
	}
	return "", false
}

// dropRepeatedTitle removes a leading paragraph that only repeats the chapter
// label, since the export prints its own heading.
func dropRepeatedTitle(paragraphs []string, label string) []string {
	if len(paragraphs) < 2 {
		return paragraphs
	}
	first := strings.TrimSpace(paragraphs[0])
	if strings.EqualFold(first, strings.TrimSpace(label)) {
		return paragraphs[1:]
	}
	return paragraphs
}
