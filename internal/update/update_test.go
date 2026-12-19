package update

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/jveko/streamlabs-tiktok-stream-key-generator/internal/apperr"
)

func TestCompare(t *testing.T) {
	tests := []struct {
		a, b string
		want int
	}{
		{"v0.1.0", "0.1.0", 0},
		{"0.9.0", "0.10.0", -1},
		{"0.10.0", "0.9.0", 1},
		{"1.0.0-alpha.1", "1.0.0-alpha.2", -1},
		{"1.0.0-alpha.2", "1.0.0-beta", -1},
		{"1.0.0-beta", "1.0.0", -1},
		{"1.0.0", "1.0.0-beta", 1},
		{"0.1.0", "0.1.1", -1},
		{"1.2", "1.2.0", 0},
		{"1.0.0+build.5", "1.0.0+build.9", 0},
		{"v1.0.0+abc", "1.0.0", 0},
		{"1.0.0-alpha", "1.0.0-alpha.1", -1},
		{"1.0.0-alpha.1", "1.0.0-alpha.1.1", -1},
		{"1.0.0-alpha.10", "1.0.0-alpha.2", 1},
		{"1.0.0-1", "1.0.0-2", -1},
		{"1.0.0-10", "1.0.0-2", 1},
		{"1.0.0-2", "1.0.0-10a", -1},
		{"1.0.0-1", "1.0.0-alpha", -1},
		{"1.0.0-alpha", "1.0.0-beta", -1},
		{"1.0.0-alpha.2", "1.0.0-alpha.10", -1},
		{"abc", "abd", -1},
		{"abd", "abc", 1},
		{"not-a-version", "not-a-version", 0},
	}
	for _, tt := range tests {
		if got := Compare(tt.a, tt.b); sign(got) != tt.want {
			t.Errorf("Compare(%q, %q) = %d, want sign %d", tt.a, tt.b, got, tt.want)
		}
		if got := Compare(tt.b, tt.a); sign(got) != -tt.want {
			t.Errorf("Compare(%q, %q) = %d, want sign %d", tt.b, tt.a, got, -tt.want)
		}
	}
}

func sign(n int) int {
	switch {
	case n < 0:
		return -1
	case n > 0:
		return 1
	default:
		return 0
	}
}

func TestDefaultChecker(t *testing.T) {
	c := DefaultChecker()
	if c == nil {
		t.Fatal("DefaultChecker returned nil")
	}
	if c.Repo != "jveko/streamlabs-tiktok-stream-key-generator" {
		t.Fatalf("Repo = %q", c.Repo)
	}
}

func TestCheckSuccess(t *testing.T) {
	const defaultRepo = "jveko/streamlabs-tiktok-stream-key-generator"
	tests := []struct {
		name       string
		repo       string
		baseSuffix string
		tag        string
		htmlURL    string
		body       string
		current    string
		wantPath   string
		wantLatest string
		wantUpdate bool
		wantURL    string
		wantNotes  string
	}{
		{
			name:       "newer release",
			tag:        "v0.2.0",
			htmlURL:    "https://github.com/jveko/streamlabs-tiktok-stream-key-generator/releases/tag/v0.2.0",
			body:       "- fixes",
			current:    "0.1.0",
			wantPath:   "/repos/" + defaultRepo + "/releases/latest",
			wantLatest: "0.2.0",
			wantUpdate: true,
			wantURL:    "https://github.com/jveko/streamlabs-tiktok-stream-key-generator/releases/tag/v0.2.0",
			wantNotes:  "- fixes",
		},
		{
			name:       "equal release",
			tag:        "v0.1.0",
			htmlURL:    "https://example.test/r",
			body:       "",
			current:    "0.1.0",
			wantPath:   "/repos/" + defaultRepo + "/releases/latest",
			wantLatest: "0.1.0",
			wantUpdate: false,
			wantURL:    "https://example.test/r",
		},
		{
			name:       "current newer",
			tag:        "v0.1.0",
			htmlURL:    "https://example.test/r",
			current:    "0.2.0",
			wantPath:   "/repos/" + defaultRepo + "/releases/latest",
			wantLatest: "0.1.0",
			wantUpdate: false,
			wantURL:    "https://example.test/r",
		},
		{
			name:       "custom repo and trailing slash",
			repo:       "owner/project",
			baseSuffix: "/",
			tag:        "0.3.0",
			htmlURL:    "https://example.test/r",
			current:    "0.2.0",
			wantPath:   "/repos/owner/project/releases/latest",
			wantLatest: "0.3.0",
			wantUpdate: true,
			wantURL:    "https://example.test/r",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			var gotMethod, gotPath, gotAccept, gotUA string
			srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				gotMethod = r.Method
				gotPath = r.URL.Path
				gotAccept = r.Header.Get("Accept")
				gotUA = r.Header.Get("User-Agent")
				w.Header().Set("Content-Type", "application/json")
				fmt.Fprintf(w, `{"tag_name":%q,"html_url":%q,"body":%q}`, tt.tag, tt.htmlURL, tt.body)
			}))
			defer srv.Close()

			c := &Checker{
				Repo:    tt.repo,
				BaseURL: srv.URL + tt.baseSuffix,
				HTTP:    srv.Client(),
			}
			rel, err := c.Check(context.Background(), tt.current)
			if err != nil {
				t.Fatalf("Check error: %v", err)
			}
			if gotMethod != http.MethodGet {
				t.Errorf("method = %q, want GET", gotMethod)
			}
			if gotPath != tt.wantPath {
				t.Errorf("path = %q, want %q", gotPath, tt.wantPath)
			}
			if gotAccept != "application/vnd.github+json" {
				t.Errorf("Accept = %q", gotAccept)
			}
			if wantUA := "sltk/" + tt.current; gotUA != wantUA {
				t.Errorf("User-Agent = %q, want %q", gotUA, wantUA)
			}
			if rel.Current != tt.current {
				t.Errorf("Current = %q, want %q", rel.Current, tt.current)
			}
			if rel.Latest != tt.wantLatest {
				t.Errorf("Latest = %q, want %q", rel.Latest, tt.wantLatest)
			}
			if rel.UpdateAvailable != tt.wantUpdate {
				t.Errorf("UpdateAvailable = %v, want %v", rel.UpdateAvailable, tt.wantUpdate)
			}
			if rel.URL != tt.wantURL {
				t.Errorf("URL = %q, want %q", rel.URL, tt.wantURL)
			}
			if rel.Notes != tt.wantNotes {
				t.Errorf("Notes = %q, want %q", rel.Notes, tt.wantNotes)
			}
		})
	}
}

func TestCheckErrors(t *testing.T) {
	tests := []struct {
		name       string
		status     int
		header     map[string]string
		body       string
		wantCode   apperr.Code
		retryable  bool
		wantMsg    string
		forbidLeak string
	}{
		{
			name:      "404 no release",
			status:    http.StatusNotFound,
			body:      `{"message":"Not Found"}`,
			wantCode:  apperr.CodeUpstream,
			retryable: false,
			wantMsg:   "no release found",
		},
		{
			name:       "500 upstream without body leak",
			status:     http.StatusInternalServerError,
			body:       `{"message":"secret-upstream-marker"}`,
			wantCode:   apperr.CodeUpstream,
			retryable:  false,
			forbidLeak: "secret-upstream-marker",
		},
		{
			name:      "429 rate limited",
			status:    http.StatusTooManyRequests,
			body:      `{"message":"slow down"}`,
			wantCode:  apperr.CodeRateLimited,
			retryable: true,
		},
		{
			name:      "403 rate limit header",
			status:    http.StatusForbidden,
			header:    map[string]string{"X-RateLimit-Remaining": "0"},
			body:      `{"message":"Forbidden"}`,
			wantCode:  apperr.CodeRateLimited,
			retryable: true,
		},
		{
			name:      "403 rate limit body",
			status:    http.StatusForbidden,
			body:      `{"message":"API rate limit exceeded for 1.2.3.4"}`,
			wantCode:  apperr.CodeRateLimited,
			retryable: true,
		},
		{
			name:      "403 plain forbidden",
			status:    http.StatusForbidden,
			body:      `{"message":"Forbidden"}`,
			wantCode:  apperr.CodeUpstream,
			retryable: false,
		},
		{
			name:      "200 invalid json",
			status:    http.StatusOK,
			body:      `{not json`,
			wantCode:  apperr.CodeUpstream,
			retryable: false,
		},
		{
			name:      "200 empty tag",
			status:    http.StatusOK,
			body:      `{"tag_name":"","html_url":"https://example.test/r"}`,
			wantCode:  apperr.CodeUpstream,
			retryable: false,
		},
		{
			name:      "200 missing tag",
			status:    http.StatusOK,
			body:      `{}`,
			wantCode:  apperr.CodeUpstream,
			retryable: false,
		},
		{
			name:      "200 oversized response",
			status:    http.StatusOK,
			body:      `{"tag_name":"v0.2.0","html_url":"https://example.test/r","body":"` + strings.Repeat("x", 1<<20) + `"}`,
			wantCode:  apperr.CodeUpstream,
			retryable: false,
			wantMsg:   "release response too large",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				for k, v := range tt.header {
					w.Header().Set(k, v)
				}
				w.WriteHeader(tt.status)
				fmt.Fprint(w, tt.body)
			}))
			defer srv.Close()

			c := &Checker{BaseURL: srv.URL, HTTP: srv.Client()}
			rel, err := c.Check(context.Background(), "0.1.0")
			if err == nil {
				t.Fatalf("Check succeeded with release %+v, want error", rel)
			}
			if rel != nil {
				t.Errorf("release = %+v, want nil on error", rel)
			}
			assertAppError(t, err, tt.wantCode, tt.retryable)
			if tt.wantMsg != "" && !strings.Contains(err.Error(), tt.wantMsg) {
				t.Errorf("error %q does not contain %q", err.Error(), tt.wantMsg)
			}
			if tt.forbidLeak != "" && strings.Contains(err.Error(), tt.forbidLeak) {
				t.Errorf("error %q leaked response body", err.Error())
			}
		})
	}
}

type roundTripFunc func(*http.Request) (*http.Response, error)

func (f roundTripFunc) RoundTrip(r *http.Request) (*http.Response, error) { return f(r) }

func TestCheckNetworkError(t *testing.T) {
	c := &Checker{
		HTTP: &http.Client{Transport: roundTripFunc(func(r *http.Request) (*http.Response, error) {
			return nil, errors.New("dial tcp: connection refused")
		})},
	}
	rel, err := c.Check(context.Background(), "0.1.0")
	if err == nil {
		t.Fatalf("Check succeeded with %+v, want error", rel)
	}
	if rel != nil {
		t.Errorf("release = %+v, want nil", rel)
	}
	assertAppError(t, err, apperr.CodeNetwork, true)
}

func TestCheckCanceledContext(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	c := &Checker{
		HTTP: &http.Client{Transport: roundTripFunc(func(r *http.Request) (*http.Response, error) {
			if err := r.Context().Err(); err != nil {
				return nil, err
			}
			return nil, errors.New("unexpected request")
		})},
	}
	_, err := c.Check(ctx, "0.1.0")
	if err == nil {
		t.Fatal("Check succeeded with canceled context")
	}
	assertAppError(t, err, apperr.CodeNetwork, true)
}

func assertAppError(t *testing.T, err error, wantCode apperr.Code, wantRetryable bool) {
	t.Helper()
	var ae *apperr.Error
	if !errors.As(err, &ae) {
		t.Fatalf("error %v (%T) is not *apperr.Error", err, err)
	}
	if ae.Code != wantCode {
		t.Errorf("code = %q, want %q", ae.Code, wantCode)
	}
	if ae.Retryable != wantRetryable {
		t.Errorf("retryable = %v, want %v", ae.Retryable, wantRetryable)
	}
}
