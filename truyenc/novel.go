package truyenc

import (
	"bytes"
	"fmt"
	"net/url"
	"regexp"
	"sort"
	"strconv"
	"strings"

	"golang.org/x/net/html"
)

// ChapterRef points at a single chapter listed on a novel page.
type ChapterRef struct {
	Label string // as shown on the site, e.g. "Chương 12"
	URL   string

	// Number is the chapter number read out of the label or URL, or 0 when
	// neither carries one. Used to order the list; not assumed to be a
	// complete or gapless sequence.
	Number int
}

// Novel is a novel's landing page: its title and its chapters in reading order.
type Novel struct {
	Title    string
	Slug     string
	URL      string
	Chapters []ChapterRef
}

// chapterHref matches the chapter path shape: a path segment containing
// "chuong"/"chương"/"chapter", optionally followed by a number.
var chapterHref = regexp.MustCompile(`(?i)(ch[uư]?[oơ]ng|chapter)[-_/]?\d*`)

// chapterLabel matches a chapter's link text: the word for "chapter" and a
// number, or a bare number, which some sites use on their own.
var chapterLabel = regexp.MustCompile(`(?i)^\s*(?:ch[uư][oơ]ng|chapter)?\s*(\d+)`)

// firstNumber pulls the first run of digits out of a string.
var firstNumber = regexp.MustCompile(`\d+`)

// pageParams are the query keys sites use to paginate a chapter list.
var pageParams = []string{"page", "trang", "p"}

// pagePath matches pagination worked into the path rather than the query,
// e.g. "/trang-3" or "/page/3".
var pagePath = regexp.MustCompile(`(?i)/(?:trang|page)[-/](\d+)/?$`)

// ParseNovelPage reads the title and chapter list from a novel landing page.
//
// Chapter URLs are always taken from the anchors on the page. Chapter numbering
// has gaps on these sites and slugs are not uniform between novels, so building
// URLs from a chapter count would fetch 404s and miss real chapters.
func ParseNovelPage(page []byte, pageURL string) (*Novel, error) {
	doc, err := html.Parse(bytes.NewReader(page))
	if err != nil {
		return nil, fmt.Errorf("parse novel page: %w", err)
	}
	base, err := url.Parse(pageURL)
	if err != nil {
		return nil, fmt.Errorf("parse novel url: %w", err)
	}

	novel := &Novel{
		Title:    novelTitle(doc),
		Slug:     slugFromNovelURL(base),
		URL:      pageURL,
		Chapters: ChapterRefs(doc, base),
	}
	if novel.Title == "" {
		novel.Title = novel.Slug
	}
	if len(novel.Chapters) == 0 {
		return nil, fmt.Errorf("no chapter links found on %s", pageURL)
	}
	return novel, nil
}

// novelTitle prefers the <h1> heading and falls back to the document title.
//
// The document title usually carries the site name too ("Novel - TruyenC"), so
// a trailing separator-delimited segment is dropped when the heading is absent.
func novelTitle(doc *html.Node) string {
	if h1 := elementByTag(doc, "h1"); h1 != nil {
		if t := nodeText(h1); t != "" {
			return t
		}
	}
	title := nodeText(elementByTag(doc, "title"))
	for _, sep := range []string{" - ", " | ", " – ", " — "} {
		if i := strings.LastIndex(title, sep); i > 0 {
			return strings.TrimSpace(title[:i])
		}
	}
	return title
}

// slugFromNovelURL turns https://host/truyen/some-novel into "some-novel".
func slugFromNovelURL(u *url.URL) string {
	seg := strings.Trim(u.Path, "/")
	if i := strings.LastIndex(seg, "/"); i >= 0 {
		seg = seg[i+1:]
	}
	return strings.TrimSuffix(seg, ".html")
}

// ChapterRefs collects the chapter links on a page, in reading order.
//
// Every same-host anchor that looks like a chapter is grouped by its container,
// and only the richest container is kept. That is what separates the chapter
// list from the handful of chapter links the page also puts in its "latest
// chapters" teaser and its breadcrumb: those live in different containers and
// are far fewer, so they lose. Picking links document-wide instead would mix
// the teaser's newest-first entries into the list and reorder the book.
func ChapterRefs(doc *html.Node, base *url.URL) []ChapterRef {
	links := findAllNodes(doc, func(n *html.Node) bool {
		return n.Type == html.ElementNode && n.Data == "a"
	})

	// byContainer keeps each candidate container's links in document order.
	byContainer := make(map[*html.Node][]ChapterRef)
	var order []*html.Node

	for _, link := range links {
		ref, ok := chapterRef(link, base)
		if !ok {
			continue
		}
		container := listContainer(link)
		if _, seen := byContainer[container]; !seen {
			order = append(order, container)
		}
		byContainer[container] = append(byContainer[container], ref)
	}

	var best []ChapterRef
	for _, container := range order {
		if refs := byContainer[container]; len(refs) > len(best) {
			best = refs
		}
	}
	return sortChapters(dedupeRefs(best))
}

// chapterRef turns an anchor into a ChapterRef, reporting whether it is a
// chapter link at all.
func chapterRef(link *html.Node, base *url.URL) (ChapterRef, bool) {
	href := strings.TrimSpace(attr(link, "href"))
	if href == "" || strings.HasPrefix(href, "#") || strings.HasPrefix(href, "javascript:") {
		return ChapterRef{}, false
	}
	abs, err := base.Parse(href)
	if err != nil || abs.Host != base.Host {
		return ChapterRef{}, false
	}
	// The novel page itself is linked from inside its own chapter list on some
	// layouts; it is not a chapter.
	if strings.TrimRight(abs.Path, "/") == strings.TrimRight(base.Path, "/") {
		return ChapterRef{}, false
	}

	label := nodeText(link)
	if label == "" {
		label = collapseSpaces(attr(link, "title"))
	}

	// A chapter is recognised by its URL shape or by its link text. Either
	// alone is enough: some layouts label the link with only the chapter's
	// name, and some number the URL without any word for "chapter".
	hrefMatch := chapterHref.MatchString(abs.Path)
	labelMatch := chapterLabel.MatchString(label)
	if !hrefMatch && !labelMatch {
		return ChapterRef{}, false
	}
	// A bare number as link text is also what pagination controls look like,
	// so it only counts when the URL agrees this is a chapter.
	if !hrefMatch && firstNumber.FindString(label) == strings.TrimSpace(label) {
		return ChapterRef{}, false
	}

	return ChapterRef{Label: label, URL: abs.String(), Number: chapterNumber(label, abs.Path)}, true
}

// chapterNumber reads a chapter's number, preferring the label because a URL
// can carry other numbers (a novel id, a year) while the label rarely does.
func chapterNumber(label, path string) int {
	if m := chapterLabel.FindStringSubmatch(label); m != nil {
		if n, err := strconv.Atoi(m[1]); err == nil {
			return n
		}
	}
	if m := chapterHref.FindString(path); m != "" {
		if d := firstNumber.FindString(m); d != "" {
			if n, err := strconv.Atoi(d); err == nil {
				return n
			}
		}
	}
	return 0
}

// listContainer is the element a chapter link is grouped under: its closest
// list-like ancestor, or its parent when it has none.
//
// Grouping on the immediate parent alone would split one list into as many
// groups as it has <li> elements, leaving every group with a single link.
func listContainer(link *html.Node) *html.Node {
	container := link.Parent
	for n := link.Parent; n != nil; n = n.Parent {
		if n.Type != html.ElementNode {
			break
		}
		switch n.Data {
		case "ul", "ol", "table", "tbody", "nav":
			return n
		case "div", "section":
			// A div wrapping the list is the grouping level for layouts built
			// from divs rather than list items, but keep climbing: the first
			// such div may still be a per-row wrapper.
			if container == link.Parent {
				container = n
			}
		}
	}
	return container
}

// dedupeRefs drops repeat links to the same chapter, keeping the first.
func dedupeRefs(refs []ChapterRef) []ChapterRef {
	seen := make(map[string]bool, len(refs))
	out := refs[:0:0]
	for _, ref := range refs {
		if seen[ref.URL] {
			continue
		}
		seen[ref.URL] = true
		out = append(out, ref)
	}
	return out
}

// sortChapters puts the list in reading order.
//
// Numbers are used when every chapter has one, which survives both a
// newest-first list and a list stitched together from several index pages
// fetched out of order. Otherwise the site's own order is kept, reversed if it
// runs newest-first.
func sortChapters(refs []ChapterRef) []ChapterRef {
	if len(refs) < 2 {
		return refs
	}

	numbered := true
	for _, ref := range refs {
		if ref.Number == 0 {
			numbered = false
			break
		}
	}
	if numbered {
		// Stable, so two chapters sharing a number (a split chapter labelled
		// "12" twice) keep the order the site listed them in.
		sort.SliceStable(refs, func(i, j int) bool { return refs[i].Number < refs[j].Number })
		return refs
	}

	if descending(refs) {
		for i, j := 0, len(refs)-1; i < j; i, j = i+1, j-1 {
			refs[i], refs[j] = refs[j], refs[i]
		}
	}
	return refs
}

// descending reports whether the numbered entries mostly run high to low, which
// is how these sites present a chapter list by default.
func descending(refs []ChapterRef) bool {
	var down, up int
	prev := 0
	for _, ref := range refs {
		if ref.Number == 0 {
			continue
		}
		if prev != 0 {
			switch {
			case ref.Number < prev:
				down++
			case ref.Number > prev:
				up++
			}
		}
		prev = ref.Number
	}
	return down > up
}

// ChapterListPages returns the other pages of a paginated chapter list, in the
// order the page links them.
//
// Only links that keep the novel's own path are followed, so site-wide
// pagination elsewhere on the page cannot pull the crawl onto another novel.
func ChapterListPages(page []byte, base *url.URL) ([]string, error) {
	doc, err := html.Parse(bytes.NewReader(page))
	if err != nil {
		return nil, fmt.Errorf("parse novel page: %w", err)
	}

	var pages []string
	seen := map[string]bool{canonicalPageKey(base): true}
	for _, link := range findAllNodes(doc, func(n *html.Node) bool {
		return n.Type == html.ElementNode && n.Data == "a"
	}) {
		href := strings.TrimSpace(attr(link, "href"))
		if href == "" || strings.HasPrefix(href, "#") {
			continue
		}
		abs, err := base.Parse(href)
		if err != nil || abs.Host != base.Host || !isListPageOf(abs, base) {
			continue
		}
		key := canonicalPageKey(abs)
		if seen[key] {
			continue
		}
		seen[key] = true
		pages = append(pages, abs.String())
	}
	return pages, nil
}

// isListPageOf reports whether u is another page of base's chapter list.
func isListPageOf(u, base *url.URL) bool {
	basePath := strings.TrimRight(base.Path, "/")

	// Pagination in the query: same path, plus a page number.
	if strings.TrimRight(u.Path, "/") == basePath {
		for _, key := range pageParams {
			if v := u.Query().Get(key); v != "" && firstNumber.MatchString(v) {
				return true
			}
		}
		return false
	}
	// Pagination in the path: the novel path with a page segment appended.
	if m := pagePath.FindStringIndex(u.Path); m != nil {
		return strings.TrimRight(u.Path[:m[0]], "/") == basePath
	}
	return false
}

// canonicalPageKey identifies a list page independently of how it was linked,
// so "?page=1" and the bare novel URL are not fetched twice.
func canonicalPageKey(u *url.URL) string {
	path := strings.TrimRight(u.Path, "/")
	number := ""
	for _, key := range pageParams {
		if v := u.Query().Get(key); v != "" {
			number = v
			break
		}
	}
	if m := pagePath.FindStringSubmatch(u.Path); m != nil {
		path = strings.TrimRight(u.Path[:len(u.Path)-len(m[0])], "/")
		number = m[1]
	}
	if number == "" || number == "1" {
		return path
	}
	return path + "?" + number
}

// MergeChapterRefs adds newly found chapters to a list, dropping duplicates and
// returning the whole thing in reading order.
func MergeChapterRefs(existing, found []ChapterRef) []ChapterRef {
	return sortChapters(dedupeRefs(append(existing, found...)))
}
