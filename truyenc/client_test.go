package truyenc

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
)

func TestGetReturnsThePage(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write([]byte("<html><body>Nội dung</body></html>"))
	}))
	defer srv.Close()

	body, err := NewClient(ClientOptions{}).Get(context.Background(), srv.URL)
	if err != nil {
		t.Fatalf("Get() error = %v, want the page", err)
	}
	if !strings.Contains(string(body), "Nội dung") {
		t.Error("Get() did not return the page body")
	}
}

// Cloudflare refuses requests that do not look like a browser, so the
// User-Agent is not optional.
func TestGetSendsABrowserUserAgent(t *testing.T) {
	var gotUA string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		gotUA = r.Header.Get("User-Agent")
		_, _ = w.Write([]byte("ok"))
	}))
	defer srv.Close()

	if _, err := NewClient(ClientOptions{}).Get(context.Background(), srv.URL); err != nil {
		t.Fatal(err)
	}
	if gotUA != DefaultUserAgent {
		t.Errorf("User-Agent = %q, want DefaultUserAgent", gotUA)
	}
}

func TestGetRetriesTransientFailures(t *testing.T) {
	var hits int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if atomic.AddInt32(&hits, 1) < 3 {
			w.WriteHeader(http.StatusInternalServerError)
			return
		}
		_, _ = w.Write([]byte("ok"))
	}))
	defer srv.Close()

	body, err := NewClient(ClientOptions{Retries: 3}).Get(context.Background(), srv.URL)
	if err != nil {
		t.Fatalf("Get() error = %v, want a success after retrying", err)
	}
	if string(body) != "ok" {
		t.Errorf("body = %q", body)
	}
}

// A 404 will not fix itself, so the retry budget must not be spent on it.
func TestGetDoesNotRetryNotFound(t *testing.T) {
	var hits int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		atomic.AddInt32(&hits, 1)
		w.WriteHeader(http.StatusNotFound)
	}))
	defer srv.Close()

	if _, err := NewClient(ClientOptions{Retries: 3}).Get(context.Background(), srv.URL); err == nil {
		t.Fatal("Get() = nil error, want a failure")
	}
	if got := atomic.LoadInt32(&hits); got != 1 {
		t.Errorf("made %d requests, want 1", got)
	}
}

// A 403 is how Cloudflare answers an address it will not serve. It is not
// retryable either: the crawl has to move to a better-standing address.
func TestGetDoesNotRetryForbidden(t *testing.T) {
	var hits int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		atomic.AddInt32(&hits, 1)
		w.WriteHeader(http.StatusForbidden)
	}))
	defer srv.Close()

	if _, err := NewClient(ClientOptions{Retries: 3}).Get(context.Background(), srv.URL); err == nil {
		t.Fatal("Get() = nil error, want a failure")
	}
	if got := atomic.LoadInt32(&hits); got != 1 {
		t.Errorf("made %d requests, want 1", got)
	}
}

// A 404 has to be identifiable, because the site's chapter numbering has holes
// and a missing chapter is not a failed crawl.
func TestGetReportsNotFound(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusNotFound)
	}))
	defer srv.Close()

	_, err := NewClient(ClientOptions{}).Get(context.Background(), srv.URL)
	if !errors.Is(err, ErrNotFound) {
		t.Errorf("Get() error = %v, want it to match ErrNotFound", err)
	}
}

// Other refusals must not be mistaken for a missing chapter: a 403 means the
// address is blocked, and skipping it would silently truncate the book.
func TestGetDoesNotReportForbiddenAsNotFound(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusForbidden)
	}))
	defer srv.Close()

	_, err := NewClient(ClientOptions{}).Get(context.Background(), srv.URL)
	if err == nil {
		t.Fatal("Get() = nil error, want a failure")
	}
	if errors.Is(err, ErrNotFound) {
		t.Errorf("Get() error = %v, want it NOT to match ErrNotFound", err)
	}
}
