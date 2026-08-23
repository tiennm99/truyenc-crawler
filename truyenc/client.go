package truyenc

import (
	"bufio"
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"strings"
	"sync"
	"time"
)

// DefaultUserAgent is sent unless the caller overrides it. The site is fronted
// by Cloudflare, which rejects requests that do not look like a browser.
//
// When a cookie from a real browser session is supplied, this must be changed
// to match that browser: Cloudflare binds its clearance cookie to the exact
// User-Agent that solved the challenge, so a mismatched pair is refused as
// firmly as no cookie at all.
const DefaultUserAgent = "Mozilla/5.0 (Windows NT 10.0; Win64; x64) AppleWebKit/537.36 " +
	"(KHTML, like Gecko) Chrome/127.0.0.0 Safari/537.36"

// maxPageSize caps how much of a response is buffered.
const maxPageSize = 8 << 20

// ErrChallenge reports that Cloudflare served a JavaScript challenge instead of
// the page. Retrying cannot clear it — the challenge has to be solved by a
// browser, and the resulting cookie handed to Client.
//
// It is a distinct error because it is the one failure the user can act on, and
// because the response carries HTTP 403: treated as a plain status error it
// would be reported as a permission problem and leave the real cause unsaid.
var ErrChallenge = errors.New("blocked by a Cloudflare JavaScript challenge")

// challengeMarkers appear in the body of a challenge page. The header check
// below is the primary signal; these cover a challenge served without it.
var challengeMarkers = [][]byte{
	[]byte("Just a moment..."),
	[]byte("cdn-cgi/challenge-platform"),
	[]byte("_cf_chl_opt"),
}

// statusError reports an unexpected HTTP status so Get can decide whether
// retrying is worthwhile.
type statusError struct {
	code   int
	status string
}

func (e *statusError) Error() string { return "unexpected status " + e.status }

// retryable is true for transient failures. A 404 or 403 will not fix itself,
// so those fail immediately instead of burning the retry budget.
func (e *statusError) retryable() bool {
	return e.code == http.StatusTooManyRequests || e.code >= 500
}

// Client fetches pages from the site. It spaces requests out by a fixed delay
// no matter how many goroutines call Get, so raising the worker count never
// raises the request rate, and it retries transient failures with exponential
// backoff.
type Client struct {
	http    *http.Client
	ua      string
	cookie  string
	delay   time.Duration
	retries int

	mu       sync.Mutex
	nextSlot time.Time
}

// ClientOptions configures a Client. The zero value is usable: it fetches with
// the default User-Agent, no cookie, no delay and no retries.
type ClientOptions struct {
	UserAgent string
	Cookie    string // raw Cookie header, e.g. "cf_clearance=...; other=..."
	Delay     time.Duration
	Retries   int
}

func NewClient(opts ClientOptions) *Client {
	ua := opts.UserAgent
	if ua == "" {
		ua = DefaultUserAgent
	}
	return &Client{
		http:    &http.Client{Timeout: 45 * time.Second},
		ua:      ua,
		cookie:  strings.TrimSpace(opts.Cookie),
		delay:   opts.Delay,
		retries: opts.Retries,
	}
}

// reserve claims the next request slot and blocks until it comes due, holding
// the global rate at one request per delay across all callers.
func (c *Client) reserve(ctx context.Context) error {
	if c.delay <= 0 {
		return ctx.Err()
	}
	c.mu.Lock()
	slot := c.nextSlot
	if now := time.Now(); slot.Before(now) {
		slot = now
	}
	c.nextSlot = slot.Add(c.delay)
	c.mu.Unlock()

	wait := time.Until(slot)
	if wait <= 0 {
		return nil
	}
	timer := time.NewTimer(wait)
	defer timer.Stop()
	select {
	case <-ctx.Done():
		return ctx.Err()
	case <-timer.C:
		return nil
	}
}

// Get fetches url, retrying transient failures.
func (c *Client) Get(ctx context.Context, url string) ([]byte, error) {
	var lastErr error
	for attempt := 0; attempt <= c.retries; attempt++ {
		if attempt > 0 {
			backoff := time.Duration(1<<uint(attempt-1)) * time.Second
			select {
			case <-ctx.Done():
				return nil, ctx.Err()
			case <-time.After(backoff):
			}
		}
		if err := c.reserve(ctx); err != nil {
			return nil, err
		}

		body, err := c.fetch(ctx, url)
		if err == nil {
			return body, nil
		}
		lastErr = err

		// A challenge is not transient, and neither is a 404: stop rather than
		// spending the retry budget on a request that cannot start succeeding.
		if errors.Is(err, ErrChallenge) {
			return nil, fmt.Errorf("fetch %s: %w", url, err)
		}
		var se *statusError
		if errors.As(err, &se) && !se.retryable() {
			break
		}
		if ctx.Err() != nil {
			break
		}
	}
	return nil, fmt.Errorf("fetch %s: %w", url, lastErr)
}

func (c *Client) fetch(ctx context.Context, url string) ([]byte, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, url, nil)
	if err != nil {
		return nil, err
	}
	req.Header.Set("User-Agent", c.ua)
	req.Header.Set("Accept", "text/html,application/xhtml+xml,application/xml;q=0.9,*/*;q=0.8")
	req.Header.Set("Accept-Language", "vi-VN,vi;q=0.9,en;q=0.8")
	req.Header.Set("Upgrade-Insecure-Requests", "1")
	if c.cookie != "" {
		req.Header.Set("Cookie", c.cookie)
	}

	resp, err := c.http.Do(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()

	body, readErr := io.ReadAll(io.LimitReader(resp.Body, maxPageSize))

	// Checked before the status, because a challenge arrives as a 403 and its
	// real cause would otherwise be lost.
	if isChallenge(resp, body) {
		return nil, ErrChallenge
	}
	if resp.StatusCode != http.StatusOK {
		return nil, &statusError{code: resp.StatusCode, status: resp.Status}
	}
	return body, readErr
}

// isChallenge reports whether a response is a Cloudflare interstitial rather
// than the requested page.
func isChallenge(resp *http.Response, body []byte) bool {
	if resp.Header.Get("cf-mitigated") == "challenge" {
		return true
	}
	// Only an error response can be a challenge; a real page may legitimately
	// mention Cloudflare in a script tag.
	if resp.StatusCode != http.StatusForbidden && resp.StatusCode != http.StatusServiceUnavailable {
		return false
	}
	for _, marker := range challengeMarkers {
		if bytes.Contains(body, marker) {
			return true
		}
	}
	return false
}

// ChallengeHelp is the guidance printed when a run is blocked, kept next to the
// detection so the two cannot drift apart.
const ChallengeHelp = `The site answered with a Cloudflare JavaScript challenge, which no HTTP client
can solve on its own. Get past it by lending the crawler a browser session that
has already solved it:

  1. Open the novel page in your browser and let the check finish.
  2. In devtools, copy the cf_clearance cookie and your exact User-Agent
     (Application > Cookies, and navigator.userAgent in the console).
  3. Re-run with both, which must come from the same browser and network:

       truyenc-crawler -url <novel url> \
         -cookie 'cf_clearance=<value>' \
         -user-agent '<the exact string from that browser>'

The cookie is bound to that User-Agent and your IP address, and expires after a
while; refresh it the same way when the crawl starts failing again.`

// LoadCookieFile reads a cookie header out of a file, accepting either a raw
// header line ("a=1; b=2") or the Netscape cookies.txt format that browser
// export extensions produce.
func LoadCookieFile(path string) (string, error) {
	data, err := os.ReadFile(path)
	if err != nil {
		return "", fmt.Errorf("read cookie file: %w", err)
	}

	var pairs []string
	scanner := bufio.NewScanner(bytes.NewReader(data))
	scanner.Buffer(make([]byte, 0, 64<<10), 1<<20)
	for scanner.Scan() {
		line := strings.TrimSpace(scanner.Text())
		if line == "" || strings.HasPrefix(line, "#") {
			continue
		}
		// Netscape format: domain, flag, path, secure, expiry, name, value.
		if fields := strings.Split(line, "\t"); len(fields) >= 7 {
			pairs = append(pairs, fields[5]+"="+fields[6])
			continue
		}
		// Otherwise treat the line as a raw Cookie header.
		for _, part := range strings.Split(line, ";") {
			if part = strings.TrimSpace(part); part != "" && strings.Contains(part, "=") {
				pairs = append(pairs, part)
			}
		}
	}
	if err := scanner.Err(); err != nil {
		return "", fmt.Errorf("read cookie file: %w", err)
	}
	if len(pairs) == 0 {
		return "", fmt.Errorf("no cookies found in %s", path)
	}
	return strings.Join(pairs, "; "), nil
}
