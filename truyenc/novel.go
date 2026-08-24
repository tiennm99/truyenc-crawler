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

// ChapterRef points at a single chapter of a novel.
type ChapterRef struct {
	Number int
	URL    string
}

// Novel is a novel's landing page: its title and its chapters in reading order.
type Novel struct {
	Title    string
	Slug     string
	URL      string
	Chapters []ChapterRef
}

// chapterPath matches the site's chapter URL shape, "/chuong-123".
var chapterPath = regexp.MustCompile(`(?i)/chuong-(\d+)/?$`)

// ParseNovelPage reads the title and chapter list from a novel landing page.
//
// The chapter list is built by counting rather than by collecting links. The
// served HTML lists only the first and the few newest chapters — the real list
// is fetched by the browser afterwards — but the page's JSON-LD reports the
// total, and chapter URLs are strictly "/chuong-N" for N in 1..total with no
// gaps. Counting therefore yields the whole book from a single request, where
// reading the anchors yields five chapters out of two thousand.
func ParseNovelPage(page []byte, pageURL string) (*Novel, error) {
	doc, err := html.Parse(bytes.NewReader(page))
	if err != nil {
		return nil, fmt.Errorf("parse novel page: %w", err)
	}
	base, err := url.Parse(pageURL)
	if err != nil {
		return nil, fmt.Errorf("parse novel url: %w", err)
	}
	book := jsonLD(doc, "book-jsonld")

	novel := &Novel{
		Title: novelTitle(doc, book),
		Slug:  slugFromNovelURL(base),
		URL:   pageURL,
	}
	if novel.Title == "" {
		novel.Title = novel.Slug
	}

	if total := jsonLDInt(book, "numberOfPages"); total > 0 {
		novel.Chapters = numberedChapters(base, total)
	} else {
		// No count to trust: fall back to whatever the page does link, so a
		// missing JSON-LD block yields a short book rather than no book.
		novel.Chapters = linkedChapters(doc, base)
	}
	if len(novel.Chapters) == 0 {
		return nil, fmt.Errorf("no chapters found on %s", pageURL)
	}
	return novel, nil
}

// novelTitle prefers the title the site states in its JSON-LD, which is the
// bare novel name. The <h1> and <title> fallbacks need cleaning up: the
// document title carries the site name too ("Novel - TruyenC").
func novelTitle(doc *html.Node, book map[string]any) string {
	if name := jsonLDString(book, "name"); name != "" {
		return name
	}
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

// numberedChapters lists chapters 1..total under the novel's own path.
func numberedChapters(base *url.URL, total int) []ChapterRef {
	refs := make([]ChapterRef, 0, total)
	for n := 1; n <= total; n++ {
		refs = append(refs, ChapterRef{Number: n, URL: chapterURL(base, n)})
	}
	return refs
}

// chapterURL builds the URL of one chapter of the novel at base.
func chapterURL(base *url.URL, n int) string {
	u := *base
	u.Path = strings.TrimRight(base.Path, "/") + "/chuong-" + strconv.Itoa(n)
	u.RawQuery = ""
	u.Fragment = ""
	return u.String()
}

// linkedChapters collects the chapter links the page does carry, in reading
// order. Used only when the page states no chapter count.
func linkedChapters(doc *html.Node, base *url.URL) []ChapterRef {
	seen := make(map[int]bool)
	var refs []ChapterRef

	for _, link := range findAllNodes(doc, func(n *html.Node) bool {
		return n.Type == html.ElementNode && n.Data == "a"
	}) {
		href := strings.TrimSpace(attr(link, "href"))
		if href == "" {
			continue
		}
		abs, err := base.Parse(href)
		if err != nil || abs.Host != base.Host {
			continue
		}
		m := chapterPath.FindStringSubmatch(abs.Path)
		if m == nil {
			continue
		}
		n, err := strconv.Atoi(m[1])
		if err != nil || seen[n] {
			continue
		}
		seen[n] = true
		refs = append(refs, ChapterRef{Number: n, URL: abs.String()})
	}

	sort.Slice(refs, func(i, j int) bool { return refs[i].Number < refs[j].Number })
	return refs
}
