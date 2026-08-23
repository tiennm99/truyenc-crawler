package truyenc

import (
	"context"
	"errors"
	"fmt"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"sync"

	"golang.org/x/sync/errgroup"
)

// maxListPages bounds how many chapter-list pages one novel may have. It is a
// runaway guard, not a real limit: pagination links are followed only while they
// keep yielding pages that were not already seen, so a correct site stops well
// inside it. It exists so a self-referential or cyclic pager cannot fetch
// forever.
const maxListPages = 200

// Crawler fetches a novel and its chapters.
type Crawler struct {
	Client *Client

	// CacheDir, when set, stores raw pages on disk and serves later runs from
	// them. Re-exporting with different font or page settings then costs no
	// requests.
	CacheDir string

	// DumpDir, when set, writes every fetched page there under its cache name.
	// Unlike the cache it is never read back; it exists so the HTML can be
	// inspected when extraction picks the wrong block.
	DumpDir string

	// Content optionally names the chapter body element, skipping the scoring
	// that otherwise locates it.
	Content ContentSelector

	// Workers bounds concurrent fetches. The client's delay still caps the
	// overall request rate.
	Workers int

	// Log receives progress messages. Optional.
	Log func(format string, args ...any)
}

func (c *Crawler) logf(format string, args ...any) {
	if c.Log != nil {
		c.Log(format, args...)
	}
}

// Novel fetches a novel landing page and resolves its full chapter list,
// following the pagination of the chapter list when there is any.
func (c *Crawler) Novel(ctx context.Context, novelURL string) (*Novel, error) {
	page, err := c.page(ctx, novelURL)
	if err != nil {
		return nil, err
	}
	novel, err := ParseNovelPage(page, novelURL)
	if err != nil {
		return nil, err
	}
	base, err := url.Parse(novelURL)
	if err != nil {
		return nil, err
	}
	c.logf("novel: %s (%d chapters on the first list page)", novel.Title, len(novel.Chapters))

	if err := c.followListPages(ctx, novel, page, base); err != nil {
		return nil, err
	}
	c.logf("chapter list resolved: %d chapters", len(novel.Chapters))
	return novel, nil
}

// followListPages walks the chapter list's pagination, merging each page's
// chapters into the novel.
//
// Pages discovered on later pages are queued too, because these listings often
// link only a window of page numbers around the current one rather than all of
// them. A page that adds no new chapter is not an error: pagination links
// sometimes point at the same content under a different URL.
func (c *Crawler) followListPages(ctx context.Context, novel *Novel, firstPage []byte, base *url.URL) error {
	queue, err := ChapterListPages(firstPage, base)
	if err != nil {
		return err
	}
	queued := make(map[string]bool, len(queue))
	for _, u := range queue {
		queued[u] = true
	}

	for i := 0; i < len(queue); i++ {
		if i >= maxListPages {
			c.logf("warning: stopped following the chapter list after %d pages; "+
				"the export may be incomplete", maxListPages)
			break
		}
		pageURL := queue[i]
		body, err := c.page(ctx, pageURL)
		if err != nil {
			return err
		}
		pageBase, err := url.Parse(pageURL)
		if err != nil {
			return err
		}

		before := len(novel.Chapters)
		refs, err := parseListPage(body, pageBase)
		if err != nil {
			return err
		}
		novel.Chapters = MergeChapterRefs(novel.Chapters, refs)
		c.logf("list page %d/%d: %+d chapters (%d total)",
			i+1, len(queue), len(novel.Chapters)-before, len(novel.Chapters))

		more, err := ChapterListPages(body, base)
		if err != nil {
			return err
		}
		for _, u := range more {
			if !queued[u] {
				queued[u] = true
				queue = append(queue, u)
			}
		}
	}
	return nil
}

// parseListPage reads the chapter links off one page of a paginated list.
func parseListPage(body []byte, pageBase *url.URL) ([]ChapterRef, error) {
	novel, err := ParseNovelPage(body, pageBase.String())
	if err != nil {
		// A pagination link that lands on a page with no chapters is the site's
		// problem, not a reason to abandon a crawl that already has chapters.
		return nil, nil
	}
	return novel.Chapters, nil
}

// Chapters fetches every chapter concurrently and returns them in reading
// order. Any chapter that cannot be fetched or parsed fails the whole run
// rather than yielding a book with a hole in it.
func (c *Crawler) Chapters(ctx context.Context, novel *Novel) ([]*Chapter, error) {
	chapters := make([]*Chapter, len(novel.Chapters))

	workers := c.Workers
	if workers < 1 {
		workers = 1
	}

	group, groupCtx := errgroup.WithContext(ctx)
	group.SetLimit(workers)

	var mu sync.Mutex
	done := 0

	for i, ref := range novel.Chapters {
		i, ref := i, ref
		group.Go(func() error {
			page, err := c.page(groupCtx, ref.URL)
			if err != nil {
				return err
			}
			chapter, err := ParseChapter(page, ref, c.Content)
			if err != nil {
				return err
			}
			chapters[i] = chapter

			mu.Lock()
			done++
			c.logf("fetched %d/%d: %s (%d words)", done, len(novel.Chapters),
				chapter.Heading(), chapter.WordCount())
			mu.Unlock()
			return nil
		})
	}

	if err := group.Wait(); err != nil {
		return nil, err
	}
	return chapters, nil
}

// page returns a page from the cache when available, otherwise fetches and
// caches it.
func (c *Crawler) page(ctx context.Context, pageURL string) ([]byte, error) {
	if path := c.filePath(c.CacheDir, pageURL); path != "" {
		if body, err := os.ReadFile(path); err == nil && len(body) > 0 {
			return body, nil
		}
	}

	body, err := c.Client.Get(ctx, pageURL)
	if err != nil {
		if errors.Is(err, ErrChallenge) {
			return nil, fmt.Errorf("%w\n\n%s", err, ChallengeHelp)
		}
		return nil, err
	}

	c.writeFile(c.CacheDir, pageURL, body)
	c.writeFile(c.DumpDir, pageURL, body)
	return body, nil
}

// writeFile stores a fetched page under dir. A failed write must not fail the
// crawl: both the cache and the dump are conveniences.
func (c *Crawler) writeFile(dir, pageURL string, body []byte) {
	path := c.filePath(dir, pageURL)
	if path == "" {
		return
	}
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		return
	}
	_ = os.WriteFile(path, body, 0o644)
}

// unsafeFileChars matches everything not allowed in a cache file name.
var unsafeFileChars = regexp.MustCompile(`[^A-Za-z0-9._-]+`)

// filePath maps a page URL to a file under dir, or "" when dir is unset.
//
// The query string is part of the name, because paginated chapter-list pages
// differ only there and would otherwise all collide on one cache entry.
func (c *Crawler) filePath(dir, pageURL string) string {
	if dir == "" {
		return ""
	}
	u, err := url.Parse(pageURL)
	if err != nil {
		return ""
	}
	name := strings.Trim(u.Path, "/")
	if u.RawQuery != "" {
		name += "_" + u.RawQuery
	}
	name = unsafeFileChars.ReplaceAllString(name, "_")
	if name == "" {
		return ""
	}
	if !strings.HasSuffix(name, ".html") {
		name += ".html"
	}
	return filepath.Join(dir, name)
}

// TotalWords sums the word count across chapters.
func TotalWords(chapters []*Chapter) int {
	n := 0
	for _, ch := range chapters {
		n += ch.WordCount()
	}
	return n
}

// Describe renders a one-line summary of a crawl result.
func Describe(novel *Novel, chapters []*Chapter) string {
	return fmt.Sprintf("%s — %d chapters, %d words", novel.Title, len(chapters), TotalWords(chapters))
}
