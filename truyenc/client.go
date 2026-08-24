package truyenc

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net/http"
	"sync"
	"time"
)

// DefaultUserAgent is sent with every request. The site is fronted by
// Cloudflare, which refuses requests that do not look like a browser.
//
// Cloudflare may still answer a datacenter IP with a JavaScript challenge that
// no HTTP client can solve; when that happens the fetch fails as a 403 and the
// crawl has to run from an address with better standing.
const DefaultUserAgent = "Mozilla/5.0 (Windows NT 10.0; Win64; x64) AppleWebKit/537.36 " +
	"(KHTML, like Gecko) Chrome/127.0.0.0 Safari/537.36"

// maxPageSize caps how much of a response is buffered.
const maxPageSize = 8 << 20

// ErrNotFound reports that the site answered 404.
//
// On this site that does not reliably mean the page is absent. Pages are
// rendered on demand, and a cold one can fail to render under the request rate
// of a crawl; the failure comes back as a 404 and is then served from cache for
// a while. A chapter that 404s during a run can answer normally later.
//
// Callers therefore need to tell a 404 apart from every other failure, so they
// can come back to it rather than either trusting it or aborting.
var ErrNotFound = errors.New("not found")

// statusError reports an unexpected HTTP status so Get can decide whether
// retrying is worthwhile.
type statusError struct {
	code   int
	status string
}

func (e *statusError) Error() string { return "unexpected status " + e.status }

// Is reports a 404 as ErrNotFound, so callers can match it with errors.Is
// without the retry logic below losing track of the status code.
func (e *statusError) Is(target error) bool {
	return target == ErrNotFound && e.code == http.StatusNotFound
}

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
	delay   time.Duration
	retries int

	mu       sync.Mutex
	nextSlot time.Time
}

// ClientOptions configures a Client. The zero value is usable: no delay and no
// retries.
type ClientOptions struct {
	Delay   time.Duration
	Retries int
}

func NewClient(opts ClientOptions) *Client {
	return &Client{
		http:    &http.Client{Timeout: 45 * time.Second},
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
	req.Header.Set("User-Agent", DefaultUserAgent)
	req.Header.Set("Accept", "text/html,application/xhtml+xml,application/xml;q=0.9,*/*;q=0.8")
	req.Header.Set("Accept-Language", "vi-VN,vi;q=0.9,en;q=0.8")
	req.Header.Set("Upgrade-Insecure-Requests", "1")

	resp, err := c.http.Do(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()

	body, readErr := io.ReadAll(io.LimitReader(resp.Body, maxPageSize))
	if resp.StatusCode != http.StatusOK {
		return nil, &statusError{code: resp.StatusCode, status: resp.Status}
	}
	return body, readErr
}
