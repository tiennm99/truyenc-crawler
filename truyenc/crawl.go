package truyenc

import (
	"context"
	"errors"
	"fmt"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"sync"

	"golang.org/x/sync/errgroup"
)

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

	// Content optionally names the chapter body element, overriding the class
	// the site normally uses.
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

// Novel fetches a novel landing page and resolves its chapter list.
func (c *Crawler) Novel(ctx context.Context, novelURL string) (*Novel, error) {
	page, err := c.page(ctx, novelURL)
	if err != nil {
		return nil, err
	}
	novel, err := ParseNovelPage(page, novelURL)
	if err != nil {
		return nil, err
	}
	c.logf("novel: %s (%d chapters)", novel.Title, len(novel.Chapters))
	return novel, nil
}

// Chapters fetches every chapter concurrently and returns them in reading
// order.
//
// A chapter the site does not have is skipped: the chapter list is built by
// counting to the highest chapter number, and a number withdrawn after
// publication answers 404 forever, so failing the run on it would make a full
// export impossible. Every other failure still fails the whole run rather than
// yielding a book with an unexplained hole in it — only a chapter proven absent
// is dropped, and the numbers dropped are reported.
func (c *Crawler) Chapters(ctx context.Context, novel *Novel) ([]*Chapter, error) {
	chapters := make([]*Chapter, len(novel.Chapters))
	var missing []int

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
				if errors.Is(err, ErrNotFound) {
					mu.Lock()
					missing = append(missing, ref.Number)
					mu.Unlock()
					return nil
				}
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

	// Drop the gaps, keeping reading order.
	found := chapters[:0]
	for _, ch := range chapters {
		if ch != nil {
			found = append(found, ch)
		}
	}
	if len(missing) > 0 {
		sort.Ints(missing)
		c.logf("warning: skipped %d chapter(s) the site does not have: %s",
			len(missing), formatNumbers(missing))
	}
	// Every chapter missing is not a book with gaps, it is a broken crawl —
	// a renamed URL scheme would look exactly like this.
	if len(found) == 0 {
		return nil, fmt.Errorf("none of the %d chapters could be fetched", len(novel.Chapters))
	}
	return found, nil
}

// formatNumbers renders chapter numbers for a log line, abbreviating a long
// list so one pathological run cannot bury the rest of the output.
func formatNumbers(nums []int) string {
	const maxShown = 20
	shown := nums
	suffix := ""
	if len(shown) > maxShown {
		shown, suffix = shown[:maxShown], fmt.Sprintf(" and %d more", len(nums)-maxShown)
	}
	parts := make([]string, 0, len(shown))
	for _, n := range shown {
		parts = append(parts, strconv.Itoa(n))
	}
	return strings.Join(parts, ", ") + suffix
}

// page returns a page from the cache when available, otherwise fetches and
// caches it.
func (c *Crawler) page(ctx context.Context, pageURL string) ([]byte, error) {
	// Checked before the cache, so a cancelled crawl stops here instead of
	// racing on through the remaining chapters serving them from disk.
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	if path := c.filePath(c.CacheDir, pageURL); path != "" {
		if body, err := os.ReadFile(path); err == nil && len(body) > 0 {
			return body, nil
		}
	}

	body, err := c.Client.Get(ctx, pageURL)
	if err != nil {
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
func (c *Crawler) filePath(dir, pageURL string) string {
	if dir == "" {
		return ""
	}
	u, err := url.Parse(pageURL)
	if err != nil {
		return ""
	}
	name := unsafeFileChars.ReplaceAllString(strings.Trim(u.Path, "/"), "_")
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
