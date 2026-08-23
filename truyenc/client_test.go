package truyenc

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
)

// A challenge arrives as HTTP 403. Reported as a plain status error it reads as
// a permission problem, and the one thing the user can actually do about it
// goes unsaid.
func TestGetReportsChallengeFromHeader(t *testing.T) {
	var hits int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		atomic.AddInt32(&hits, 1)
		w.Header().Set("cf-mitigated", "challenge")
		w.WriteHeader(http.StatusForbidden)
	}))
	defer srv.Close()

	client := NewClient(ClientOptions{Retries: 3})
	_, err := client.Get(context.Background(), srv.URL)
	if !errors.Is(err, ErrChallenge) {
		t.Fatalf("Get() error = %v, want ErrChallenge", err)
	}
	// Retrying cannot solve a challenge, so the budget must not be spent on it.
	if got := atomic.LoadInt32(&hits); got != 1 {
		t.Errorf("made %d requests, want 1", got)
	}
}

// Not every challenge carries the header, so the body is checked too.
func TestGetReportsChallengeFromBody(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusForbidden)
		_, _ = w.Write([]byte(`<html><head><title>Just a moment...</title></head></html>`))
	}))
	defer srv.Close()

	_, err := NewClient(ClientOptions{}).Get(context.Background(), srv.URL)
	if !errors.Is(err, ErrChallenge) {
		t.Fatalf("Get() error = %v, want ErrChallenge", err)
	}
}

// A real page may mention Cloudflare in a script tag; only an error response
// can be a challenge.
func TestGetAcceptsPageMentioningCloudflare(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write([]byte(`<html><body><script src="/cdn-cgi/challenge-platform/x"></script>
		<div>Nội dung chương truyện</div></body></html>`))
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

func TestGetSendsCookieAndUserAgent(t *testing.T) {
	var gotCookie, gotUA string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		gotCookie, gotUA = r.Header.Get("Cookie"), r.Header.Get("User-Agent")
		_, _ = w.Write([]byte("ok"))
	}))
	defer srv.Close()

	client := NewClient(ClientOptions{Cookie: "cf_clearance=abc", UserAgent: "TestAgent/1.0"})
	if _, err := client.Get(context.Background(), srv.URL); err != nil {
		t.Fatal(err)
	}
	if gotCookie != "cf_clearance=abc" {
		t.Errorf("Cookie = %q", gotCookie)
	}
	// The cookie is bound to the User-Agent that solved the challenge, so
	// sending the default instead would waste a valid cookie.
	if gotUA != "TestAgent/1.0" {
		t.Errorf("User-Agent = %q, want the one that was asked for", gotUA)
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

// A 404 will not fix itself either.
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

func TestLoadCookieFile(t *testing.T) {
	dir := t.TempDir()

	netscape := filepath.Join(dir, "cookies.txt")
	// Browser export extensions write this format, tabs and all.
	content := "# Netscape HTTP Cookie File\n" +
		".truyenc.net\tTRUE\t/\tTRUE\t1800000000\tcf_clearance\tabc123\n" +
		".truyenc.net\tTRUE\t/\tFALSE\t0\tsession\txyz\n"
	if err := os.WriteFile(netscape, []byte(content), 0o600); err != nil {
		t.Fatal(err)
	}
	got, err := LoadCookieFile(netscape)
	if err != nil {
		t.Fatalf("LoadCookieFile() error = %v", err)
	}
	if got != "cf_clearance=abc123; session=xyz" {
		t.Errorf("LoadCookieFile() = %q", got)
	}

	raw := filepath.Join(dir, "raw.txt")
	if err := os.WriteFile(raw, []byte("cf_clearance=abc123; session=xyz\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if got, err = LoadCookieFile(raw); err != nil || got != "cf_clearance=abc123; session=xyz" {
		t.Errorf("LoadCookieFile(raw) = (%q, %v)", got, err)
	}
}

// An empty or comment-only file is a mistake worth reporting, not a reason to
// crawl without the cookie and hit the challenge on every request.
func TestLoadCookieFileRejectsEmptyFile(t *testing.T) {
	path := filepath.Join(t.TempDir(), "cookies.txt")
	if err := os.WriteFile(path, []byte("# only a comment\n\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := LoadCookieFile(path); err == nil {
		t.Error("LoadCookieFile() = nil error, want a failure for a file with no cookies")
	}
}
