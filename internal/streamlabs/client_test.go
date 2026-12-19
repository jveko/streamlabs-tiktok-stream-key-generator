package streamlabs

import (
	"context"
	"errors"
	"io"
	"mime"
	"mime/multipart"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"sync/atomic"
	"testing"
	"time"
	"unicode/utf8"

	"github.com/jveko/streamlabs-tiktok-stream-key-generator/internal/apperr"
)

func wantAppErr(t *testing.T, err error, code apperr.Code) *apperr.Error {
	t.Helper()
	if err == nil {
		t.Fatalf("expected *apperr.Error with code %q, got nil", code)
	}
	ae, ok := err.(*apperr.Error)
	if !ok {
		t.Fatalf("expected *apperr.Error, got %T: %v", err, err)
	}
	if ae.Code != code {
		t.Fatalf("error code = %q, want %q (message: %q)", ae.Code, code, ae.Message)
	}
	return ae
}

func testClient(t *testing.T, token string, handler http.HandlerFunc) *Client {
	t.Helper()
	srv := httptest.NewServer(handler)
	t.Cleanup(srv.Close)
	hc := srv.Client()
	hc.Timeout = 2 * time.Second
	return &Client{
		Token:   token,
		BaseURL: srv.URL + "/api/v5/",
		HTTP:    hc,
	}
}

func writeJSON(w http.ResponseWriter, status int, body string) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	_, _ = io.WriteString(w, body)
}

type roundTripFunc func(*http.Request) (*http.Response, error)

func (f roundTripFunc) RoundTrip(r *http.Request) (*http.Response, error) { return f(r) }

func TestNewSetsDefaults(t *testing.T) {
	t.Parallel()
	c := New("token-1")
	if c.Token != "token-1" {
		t.Fatalf("Token = %q, want %q", c.Token, "token-1")
	}
	if c.BaseURL != DefaultBaseURL {
		t.Fatalf("BaseURL = %q, want %q", c.BaseURL, DefaultBaseURL)
	}
	if c.HTTP == nil {
		t.Fatal("HTTP client is nil")
	}
	if c.HTTP.Timeout != 30*time.Second {
		t.Fatalf("HTTP timeout = %v, want 30s", c.HTTP.Timeout)
	}
}

func TestClientDefaultBaseURLFallback(t *testing.T) {
	t.Parallel()
	var gotURL, gotMethod, gotUA, gotAuth string
	rt := roundTripFunc(func(r *http.Request) (*http.Response, error) {
		gotURL = r.URL.String()
		gotMethod = r.Method
		gotUA = r.Header.Get("User-Agent")
		gotAuth = r.Header.Get("Authorization")
		return &http.Response{
			StatusCode: http.StatusOK,
			Header:     make(http.Header),
			Body:       io.NopCloser(strings.NewReader(`{"can_be_live":true,"user":{"username":"alice"}}`)),
			Request:    r,
		}, nil
	})
	c := &Client{Token: "tok", HTTP: &http.Client{Transport: rt}}
	info, err := c.Info(context.Background())
	if err != nil {
		t.Fatalf("Info error: %v", err)
	}
	if gotURL != DefaultBaseURL+"/slobs/tiktok/info" {
		t.Errorf("request URL = %q, want %q", gotURL, DefaultBaseURL+"/slobs/tiktok/info")
	}
	if gotMethod != http.MethodGet {
		t.Errorf("method = %q, want GET", gotMethod)
	}
	if gotUA != DesktopUserAgent {
		t.Errorf("User-Agent = %q, want DesktopUserAgent", gotUA)
	}
	if gotAuth != "Bearer tok" {
		t.Errorf("Authorization = %q, want %q", gotAuth, "Bearer tok")
	}
	if info.User.Username != "alice" {
		t.Errorf("Username = %q, want alice", info.User.Username)
	}
	if info.CanBeLive == nil || !*info.CanBeLive {
		t.Errorf("CanBeLive = %v, want true", info.CanBeLive)
	}
}

func TestInfoParsing(t *testing.T) {
	t.Parallel()

	t.Run("full response", func(t *testing.T) {
		t.Parallel()
		const token = "info-token"
		body := `{
			"platform":"tiktok",
			"reason":0,
			"can_be_live":true,
			"user":{"username":"alice","display_name":"Alice","open_id":"oid-1","union_id":"union-1","avatar_url":"https://example.test/a.png"},
			"application_status":{"status":"approved"},
			"categories":[{"full_name":"Minecraft","game_mask_id":"1234"}]
		}`
		c := testClient(t, token, func(w http.ResponseWriter, r *http.Request) {
			if r.Method != http.MethodGet {
				t.Errorf("method = %q, want GET", r.Method)
			}
			if r.URL.Path != "/api/v5/slobs/tiktok/info" {
				t.Errorf("path = %q, want /api/v5/slobs/tiktok/info", r.URL.Path)
			}
			if r.URL.RawQuery != "" {
				t.Errorf("query = %q, want empty", r.URL.RawQuery)
			}
			if got := r.Header.Get("User-Agent"); got != DesktopUserAgent {
				t.Errorf("User-Agent = %q, want DesktopUserAgent", got)
			}
			if got := r.Header.Get("Authorization"); got != "Bearer "+token {
				t.Errorf("Authorization = %q, want Bearer token", got)
			}
			writeJSON(w, http.StatusOK, body)
		})

		info, err := c.Info(context.Background())
		if err != nil {
			t.Fatalf("Info error: %v", err)
		}
		if info.Platform != "tiktok" {
			t.Errorf("Platform = %q, want tiktok", info.Platform)
		}
		if info.Reason == nil || *info.Reason != 0 {
			t.Errorf("Reason = %v, want pointer to 0", info.Reason)
		}
		if info.CanBeLive == nil || !*info.CanBeLive {
			t.Errorf("CanBeLive = %v, want pointer to true", info.CanBeLive)
		}
		if info.User.Username != "alice" || info.User.DisplayName != "Alice" ||
			info.User.OpenID != "oid-1" || info.User.UnionID != "union-1" ||
			info.User.AvatarURL != "https://example.test/a.png" {
			t.Errorf("unexpected user: %+v", info.User)
		}
		if info.ApplicationStatus.Status != "approved" {
			t.Errorf("ApplicationStatus.Status = %q, want approved", info.ApplicationStatus.Status)
		}
		if len(info.Categories) != 1 {
			t.Fatalf("Categories len = %d, want 1", len(info.Categories))
		}
		if info.Categories[0].FullName != "Minecraft" || info.Categories[0].GameMaskID != "1234" || info.Categories[0].Synthetic {
			t.Errorf("unexpected category: %+v", info.Categories[0])
		}
	})

	t.Run("can_be_live false", func(t *testing.T) {
		t.Parallel()
		c := testClient(t, "tok", func(w http.ResponseWriter, r *http.Request) {
			writeJSON(w, http.StatusOK, `{"can_be_live":false,"user":{"username":"bob"}}`)
		})
		info, err := c.Info(context.Background())
		if err != nil {
			t.Fatalf("Info error: %v", err)
		}
		if info.CanBeLive == nil || *info.CanBeLive {
			t.Fatalf("CanBeLive = %v, want pointer to false", info.CanBeLive)
		}
	})

	t.Run("can_be_live absent", func(t *testing.T) {
		t.Parallel()
		c := testClient(t, "tok", func(w http.ResponseWriter, r *http.Request) {
			writeJSON(w, http.StatusOK, `{"user":{"username":"carol"}}`)
		})
		info, err := c.Info(context.Background())
		if err != nil {
			t.Fatalf("Info error: %v", err)
		}
		if info.CanBeLive != nil {
			t.Fatalf("CanBeLive = %v, want nil", *info.CanBeLive)
		}
	})
}

func TestInfoNotLinked(t *testing.T) {
	t.Parallel()

	cases := []struct {
		name     string
		body     string
		wantCode apperr.Code
	}{
		{name: "empty body", body: "", wantCode: apperr.CodeNoTikTokLink},
		{name: "whitespace body", body: " \n\t ", wantCode: apperr.CodeNoTikTokLink},
		{name: "success false", body: `{"success":false,"message":"no linked account"}`, wantCode: apperr.CodeNoTikTokLink},
		{name: "success false eligibility error string", body: `{"success":false,"error":"user_has_no_live_auth"}`, wantCode: apperr.CodeEligibilityDenied},
		{name: "success false eligibility error object", body: `{"success":false,"error":{"code":"scope_not_authorized","message":"missing scope"}}`, wantCode: apperr.CodeEligibilityDenied},
		{name: "success false scope_permission_missed", body: `{"success":false,"error":"scope_permission_missed"}`, wantCode: apperr.CodeEligibilityDenied},
	}
	for _, tc := range cases {
		tc := tc
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			c := testClient(t, "tok", func(w http.ResponseWriter, r *http.Request) {
				writeJSON(w, http.StatusOK, tc.body)
			})
			_, err := c.Info(context.Background())
			wantAppErr(t, err, tc.wantCode)
		})
	}
}

func TestInfoErrors(t *testing.T) {
	t.Parallel()

	t.Run("status mapping", func(t *testing.T) {
		t.Parallel()
		cases := []struct {
			name      string
			status    int
			body      string
			wantCode  apperr.Code
			retryable bool
		}{
			{name: "401", status: http.StatusUnauthorized, body: `{"message":"unauthorized"}`, wantCode: apperr.CodeInvalidToken},
			{name: "403", status: http.StatusForbidden, body: `{"error":"forbidden"}`, wantCode: apperr.CodeInvalidToken},
			{name: "429", status: http.StatusTooManyRequests, body: `{"message":"slow down"}`, wantCode: apperr.CodeRateLimited, retryable: true},
			{name: "500", status: http.StatusInternalServerError, body: `{"message":"upstream broke"}`, wantCode: apperr.CodeUpstream},
			{name: "error object eligibility", status: http.StatusBadRequest, body: `{"error":{"code":"scope_not_authorized","message":"missing scope"}}`, wantCode: apperr.CodeEligibilityDenied},
			{name: "error string eligibility", status: http.StatusBadRequest, body: `{"error":"user_has_no_live_auth"}`, wantCode: apperr.CodeEligibilityDenied},
			{name: "scope permission missed", status: http.StatusBadRequest, body: `{"error":"scope_permission_missed"}`, wantCode: apperr.CodeEligibilityDenied},
		}
		for _, tc := range cases {
			tc := tc
			t.Run(tc.name, func(t *testing.T) {
				t.Parallel()
				c := testClient(t, "tok", func(w http.ResponseWriter, r *http.Request) {
					writeJSON(w, tc.status, tc.body)
				})
				_, err := c.Info(context.Background())
				ae := wantAppErr(t, err, tc.wantCode)
				if ae.Retryable != tc.retryable {
					t.Errorf("Retryable = %v, want %v", ae.Retryable, tc.retryable)
				}
			})
		}
	})

	t.Run("null JSON body", func(t *testing.T) {
		t.Parallel()
		c := testClient(t, "tok", func(w http.ResponseWriter, r *http.Request) {
			writeJSON(w, http.StatusOK, `null`)
		})
		_, err := c.Info(context.Background())
		wantAppErr(t, err, apperr.CodeUpstream)
	})

	t.Run("response body limit", func(t *testing.T) {
		t.Parallel()
		const limit = 1 << 20
		base := `{"user":{"username":"edge"}}`
		// Pad valid JSON with spaces so a truncated read at exactly the limit
		// would still parse successfully; the limit must be enforced explicitly.
		exact := base + strings.Repeat(" ", limit-len(base))
		over := exact + " "

		t.Run("exactly 1 MiB is accepted", func(t *testing.T) {
			t.Parallel()
			c := testClient(t, "tok", func(w http.ResponseWriter, r *http.Request) {
				w.Header().Set("Content-Type", "application/json")
				w.WriteHeader(http.StatusOK)
				_, _ = io.WriteString(w, exact)
			})
			info, err := c.Info(context.Background())
			if err != nil {
				t.Fatalf("Info error: %v", err)
			}
			if info.User.Username != "edge" {
				t.Fatalf("Username = %q, want edge", info.User.Username)
			}
		})

		t.Run("1 MiB + 1 byte returns too large", func(t *testing.T) {
			t.Parallel()
			c := testClient(t, "tok", func(w http.ResponseWriter, r *http.Request) {
				w.Header().Set("Content-Type", "application/json")
				w.WriteHeader(http.StatusOK)
				_, _ = io.WriteString(w, over)
			})
			_, err := c.Info(context.Background())
			ae := wantAppErr(t, err, apperr.CodeUpstream)
			if !strings.Contains(ae.Message, "too large") {
				t.Errorf("message = %q, want response too large", ae.Message)
			}
		})
	})

	t.Run("nil HTTP client uses default", func(t *testing.T) {
		t.Parallel()
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			writeJSON(w, http.StatusOK, `{"user":{"username":"dave"}}`)
		}))
		t.Cleanup(srv.Close)
		c := &Client{Token: "tok", BaseURL: srv.URL + "/api/v5"}
		info, err := c.Info(context.Background())
		if err != nil {
			t.Fatalf("Info error: %v", err)
		}
		if info.User.Username != "dave" {
			t.Fatalf("Username = %q, want dave", info.User.Username)
		}
	})

	t.Run("invalid JSON is safe upstream error", func(t *testing.T) {
		t.Parallel()
		c := testClient(t, "tok", func(w http.ResponseWriter, r *http.Request) {
			writeJSON(w, http.StatusOK, `<html>raw upstream body</html>`)
		})
		_, err := c.Info(context.Background())
		ae := wantAppErr(t, err, apperr.CodeUpstream)
		if strings.Contains(ae.Message, "raw upstream body") || strings.Contains(ae.Message, "<html>") {
			t.Fatalf("error message leaked raw body: %q", ae.Message)
		}
	})

	t.Run("message truncated and token redacted", func(t *testing.T) {
		t.Parallel()
		const token = "super-secret-token"
		long := strings.Repeat("x", 400)
		body := `{"message":"credential ` + token + ` rejected ` + long + `"}`
		c := testClient(t, token, func(w http.ResponseWriter, r *http.Request) {
			writeJSON(w, http.StatusBadRequest, body)
		})
		_, err := c.Info(context.Background())
		ae := wantAppErr(t, err, apperr.CodeUpstream)
		if strings.Contains(ae.Message, token) {
			t.Fatalf("error message leaked token: %q", ae.Message)
		}
		if got := utf8.RuneCountInString(ae.Message); got > 200 {
			t.Fatalf("error message length = %d runes, want <= 200", got)
		}
	})

	t.Run("token redaction is case-insensitive", func(t *testing.T) {
		t.Parallel()
		const token = "AbCd1234EF"
		body := `{"message":"rejected abcd1234ef and aBcD1234eF"}`
		c := testClient(t, token, func(w http.ResponseWriter, r *http.Request) {
			writeJSON(w, http.StatusBadRequest, body)
		})
		_, err := c.Info(context.Background())
		ae := wantAppErr(t, err, apperr.CodeUpstream)
		if strings.Contains(strings.ToLower(ae.Message), strings.ToLower(token)) {
			t.Fatalf("error message leaked token case-insensitively: %q", ae.Message)
		}
		if !strings.Contains(ae.Message, "[redacted]") {
			t.Fatalf("error message = %q, want redacted marker", ae.Message)
		}
	})

	t.Run("short tokens are not redacted", func(t *testing.T) {
		t.Parallel()
		c := testClient(t, "tok", func(w http.ResponseWriter, r *http.Request) {
			writeJSON(w, http.StatusBadRequest, `{"message":"token is invalid"}`)
		})
		_, err := c.Info(context.Background())
		ae := wantAppErr(t, err, apperr.CodeUpstream)
		if ae.Message != "token is invalid" {
			t.Fatalf("message = %q, want %q", ae.Message, "token is invalid")
		}
	})

	t.Run("empty token makes no request", func(t *testing.T) {
		t.Parallel()
		var hits atomic.Int32
		c := testClient(t, "", func(w http.ResponseWriter, r *http.Request) {
			hits.Add(1)
			writeJSON(w, http.StatusOK, `{}`)
		})
		_, err := c.Info(context.Background())
		wantAppErr(t, err, apperr.CodeAuthRequired)
		if hits.Load() != 0 {
			t.Fatalf("server received %d requests, want 0", hits.Load())
		}
	})

	t.Run("network error", func(t *testing.T) {
		t.Parallel()
		const token = "super-secret-token"
		netErr := errors.New("dial failed using " + token)
		rt := roundTripFunc(func(*http.Request) (*http.Response, error) {
			return nil, netErr
		})
		c := &Client{Token: token, BaseURL: "http://127.0.0.1:1/api/v5", HTTP: &http.Client{Transport: rt}}
		_, err := c.Info(context.Background())
		ae := wantAppErr(t, err, apperr.CodeNetwork)
		if !ae.Retryable {
			t.Error("Retryable = false, want true")
		}
		if !errors.Is(err, netErr) {
			t.Fatalf("errors.Is(err, netErr) = false; err = %v", err)
		}
		if strings.Contains(ae.Message, token) {
			t.Fatalf("error message leaked token: %q", ae.Message)
		}
	})

	t.Run("context canceled", func(t *testing.T) {
		t.Parallel()
		c := testClient(t, "tok", func(w http.ResponseWriter, r *http.Request) {
			writeJSON(w, http.StatusOK, `{}`)
		})
		ctx, cancel := context.WithCancel(context.Background())
		cancel()
		_, err := c.Info(ctx)
		if err == nil {
			t.Fatal("expected error for canceled context")
		}
		if !errors.Is(err, context.Canceled) {
			t.Fatalf("errors.Is(err, context.Canceled) = false; err = %v", err)
		}
		wantAppErr(t, err, apperr.CodeNetwork)
	})

	t.Run("context deadline", func(t *testing.T) {
		t.Parallel()
		c := testClient(t, "tok", func(w http.ResponseWriter, r *http.Request) {
			writeJSON(w, http.StatusOK, `{}`)
		})
		ctx, cancel := context.WithDeadline(context.Background(), time.Now().Add(-time.Second))
		defer cancel()
		_, err := c.Info(ctx)
		if !errors.Is(err, context.DeadlineExceeded) {
			t.Fatalf("errors.Is(err, context.DeadlineExceeded) = false; err = %v", err)
		}
		wantAppErr(t, err, apperr.CodeTimeout)
	})
}

func TestSearchEmptyQueryNoRequest(t *testing.T) {
	t.Parallel()
	var hits atomic.Int32
	c := testClient(t, "tok", func(w http.ResponseWriter, r *http.Request) {
		hits.Add(1)
		writeJSON(w, http.StatusOK, `{"categories":[]}`)
	})
	for _, query := range []string{"", "   ", "\t\n"} {
		cats, err := c.Search(context.Background(), query)
		if err != nil {
			t.Fatalf("Search(%q) error: %v", query, err)
		}
		if cats == nil {
			t.Fatalf("Search(%q) returned nil slice, want empty slice", query)
		}
		if len(cats) != 0 {
			t.Fatalf("Search(%q) returned %d categories, want 0", query, len(cats))
		}
	}
	if hits.Load() != 0 {
		t.Fatalf("server received %d requests, want 0", hits.Load())
	}
}

func TestSearchQueryTruncationAndEscaping(t *testing.T) {
	t.Parallel()

	cases := []struct {
		name         string
		query        string
		wantCategory string
		wantRawQuery string
	}{
		{
			name:         "truncate ASCII to 25 runes",
			query:        "abcdefghijklmnopqrstuvwxyz12345",
			wantCategory: "abcdefghijklmnopqrstuvwxy",
			wantRawQuery: "category=abcdefghijklmnopqrstuvwxy",
		},
		{
			name:         "truncate multibyte runes",
			query:        strings.Repeat("é", 30),
			wantCategory: strings.Repeat("é", 25),
			wantRawQuery: "category=" + strings.Repeat("%C3%A9", 25),
		},
		{
			name:         "escape special characters",
			query:        "hello world & more",
			wantCategory: "hello world & more",
			wantRawQuery: "category=hello+world+%26+more",
		},
	}
	for _, tc := range cases {
		tc := tc
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			c := testClient(t, "tok", func(w http.ResponseWriter, r *http.Request) {
				if r.Method != http.MethodGet {
					t.Errorf("method = %q, want GET", r.Method)
				}
				if r.URL.Path != "/api/v5/slobs/tiktok/info" {
					t.Errorf("path = %q, want /api/v5/slobs/tiktok/info", r.URL.Path)
				}
				if got := r.URL.RawQuery; got != tc.wantRawQuery {
					t.Errorf("raw query = %q, want %q", got, tc.wantRawQuery)
				}
				if got := r.URL.Query().Get("category"); got != tc.wantCategory {
					t.Errorf("category query = %q, want %q", got, tc.wantCategory)
				}
				writeJSON(w, http.StatusOK, `{"categories":[]}`)
			})
			cats, err := c.Search(context.Background(), tc.query)
			if err != nil {
				t.Fatalf("Search error: %v", err)
			}
			if len(cats) != 1 || cats[0].FullName != "Other" || !cats[0].Synthetic {
				t.Fatalf("unexpected categories: %+v", cats)
			}
		})
	}
}

func TestSearchCategoriesAndSyntheticOther(t *testing.T) {
	t.Parallel()

	t.Run("appends Other always", func(t *testing.T) {
		t.Parallel()
		c := testClient(t, "tok", func(w http.ResponseWriter, r *http.Request) {
			writeJSON(w, http.StatusOK, `{"categories":[
				{"full_name":"Minecraft","game_mask_id":"123"},
				{"full_name":"Other","game_mask_id":"stale"}
			]}`)
		})
		cats, err := c.Search(context.Background(), "mine")
		if err != nil {
			t.Fatalf("Search error: %v", err)
		}
		if len(cats) != 3 {
			t.Fatalf("len(categories) = %d, want 3: %+v", len(cats), cats)
		}
		if cats[0].FullName != "Minecraft" || cats[0].GameMaskID != "123" || cats[0].Synthetic {
			t.Errorf("unexpected first category: %+v", cats[0])
		}
		if cats[1].FullName != "Other" || cats[1].GameMaskID != "stale" || cats[1].Synthetic {
			t.Errorf("unexpected upstream Other category: %+v", cats[1])
		}
		last := cats[2]
		if last.FullName != "Other" || last.GameMaskID != "" || !last.Synthetic {
			t.Errorf("unexpected synthetic category: %+v", last)
		}
	})

	t.Run("empty categories list", func(t *testing.T) {
		t.Parallel()
		c := testClient(t, "tok", func(w http.ResponseWriter, r *http.Request) {
			writeJSON(w, http.StatusOK, `{"categories":[]}`)
		})
		cats, err := c.Search(context.Background(), "anything")
		if err != nil {
			t.Fatalf("Search error: %v", err)
		}
		if len(cats) != 1 {
			t.Fatalf("len(categories) = %d, want 1", len(cats))
		}
		if cats[0].FullName != "Other" || cats[0].GameMaskID != "" || !cats[0].Synthetic {
			t.Fatalf("unexpected category: %+v", cats[0])
		}
	})
}

func TestSearchErrors(t *testing.T) {
	t.Parallel()

	cases := []struct {
		name     string
		status   int
		body     string
		wantCode apperr.Code
	}{
		{name: "missing categories", status: http.StatusOK, body: `{"user":{"username":"a"}}`, wantCode: apperr.CodeUpstream},
		{name: "null categories", status: http.StatusOK, body: `{"categories":null}`, wantCode: apperr.CodeUpstream},
		{name: "non-array categories", status: http.StatusOK, body: `{"categories":{"full_name":"x"}}`, wantCode: apperr.CodeUpstream},
		{name: "malformed JSON", status: http.StatusOK, body: `{"categories":`, wantCode: apperr.CodeUpstream},
		{name: "401", status: http.StatusUnauthorized, body: `{"message":"bad token"}`, wantCode: apperr.CodeInvalidToken},
		{name: "429", status: http.StatusTooManyRequests, body: `{}`, wantCode: apperr.CodeRateLimited},
	}
	for _, tc := range cases {
		tc := tc
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			c := testClient(t, "tok", func(w http.ResponseWriter, r *http.Request) {
				writeJSON(w, tc.status, tc.body)
			})
			_, err := c.Search(context.Background(), "query")
			wantAppErr(t, err, tc.wantCode)
		})
	}
}

func parseMultipartFields(t *testing.T, r *http.Request) (map[string]string, int) {
	t.Helper()
	ct := r.Header.Get("Content-Type")
	mediaType, params, err := mime.ParseMediaType(ct)
	if err != nil {
		t.Errorf("parse Content-Type %q: %v", ct, err)
		return nil, 0
	}
	if mediaType != "multipart/form-data" {
		t.Errorf("Content-Type media type = %q, want multipart/form-data", mediaType)
	}
	mr := multipart.NewReader(r.Body, params["boundary"])
	fields := make(map[string]string)
	count := 0
	for {
		part, err := mr.NextPart()
		if err == io.EOF {
			break
		}
		if err != nil {
			t.Errorf("read multipart part: %v", err)
			break
		}
		if part.FileName() != "" {
			t.Errorf("part %q has filename %q, want none", part.FormName(), part.FileName())
		}
		if cd := part.Header.Get("Content-Disposition"); strings.Contains(cd, "filename=") {
			t.Errorf("part %q Content-Disposition has filename: %q", part.FormName(), cd)
		}
		value, err := io.ReadAll(part)
		part.Close()
		if err != nil {
			t.Errorf("read part %q: %v", part.FormName(), err)
			continue
		}
		fields[part.FormName()] = string(value)
		count++
	}
	return fields, count
}

func TestStartMultipartAndResult(t *testing.T) {
	t.Parallel()

	cases := []struct {
		name         string
		audienceType string
		wantAudience string
	}{
		{name: "default audience type", audienceType: "", wantAudience: "0"},
		{name: "explicit audience type", audienceType: "1", wantAudience: "1"},
	}
	for _, tc := range cases {
		tc := tc
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			const token = "start-token"
			response := `{"id":"stream-1","rtmp":"rtmp://live.example/app","key":"live-key-123","broadcast_id":"bc-9"}`
			c := testClient(t, token, func(w http.ResponseWriter, r *http.Request) {
				if r.Method != http.MethodPost {
					t.Errorf("method = %q, want POST", r.Method)
				}
				if r.URL.Path != "/api/v5/slobs/tiktok/stream/start" {
					t.Errorf("path = %q, want /api/v5/slobs/tiktok/stream/start", r.URL.Path)
				}
				if got := r.Header.Get("User-Agent"); got != DesktopUserAgent {
					t.Errorf("User-Agent = %q, want DesktopUserAgent", got)
				}
				if got := r.Header.Get("Authorization"); got != "Bearer "+token {
					t.Errorf("Authorization = %q, want Bearer token", got)
				}
				fields, count := parseMultipartFields(t, r)
				if count != 4 {
					t.Errorf("multipart field count = %d, want 4", count)
				}
				want := map[string]string{
					"title":           "My Title",
					"device_platform": "win32",
					"category":        "cat-42",
					"audience_type":   tc.wantAudience,
				}
				for k, v := range want {
					if got, ok := fields[k]; !ok {
						t.Errorf("missing multipart field %q", k)
					} else if got != v {
						t.Errorf("multipart field %q = %q, want %q", k, got, v)
					}
				}
				writeJSON(w, http.StatusOK, response)
			})

			res, err := c.Start(context.Background(), "My Title", "cat-42", tc.audienceType)
			if err != nil {
				t.Fatalf("Start error: %v", err)
			}
			if res.ID != "stream-1" || res.RTMP != "rtmp://live.example/app" ||
				res.Key != "live-key-123" || res.BroadcastID != "bc-9" {
				t.Fatalf("unexpected StartResult: %+v", res)
			}
		})
	}
}

func TestStartErrors(t *testing.T) {
	t.Parallel()

	t.Run("missing required result fields", func(t *testing.T) {
		t.Parallel()
		cases := []struct {
			name string
			body string
		}{
			{name: "missing key", body: `{"id":"s","rtmp":"rtmp://x"}`},
			{name: "missing rtmp", body: `{"id":"s","key":"k"}`},
			{name: "missing id", body: `{"rtmp":"rtmp://x","key":"k"}`},
			{name: "empty body", body: ``},
		}
		for _, tc := range cases {
			tc := tc
			t.Run(tc.name, func(t *testing.T) {
				t.Parallel()
				c := testClient(t, "tok", func(w http.ResponseWriter, r *http.Request) {
					writeJSON(w, http.StatusOK, tc.body)
				})
				_, err := c.Start(context.Background(), "t", "cat", "")
				ae := wantAppErr(t, err, apperr.CodeUpstream)
				if !strings.Contains(ae.Message, "incomplete stream start response") {
					t.Errorf("message = %q, want incomplete stream start response", ae.Message)
				}
			})
		}
	})

	statusCases := []struct {
		name      string
		status    int
		body      string
		wantCode  apperr.Code
		retryable bool
	}{
		{name: "success false already live", status: http.StatusOK, body: `{"success":false,"error":"user_already_live"}`, wantCode: apperr.CodeAlreadyLive},
		{name: "400 already live object", status: http.StatusBadRequest, body: `{"error":{"code":"user_already_live","message":"already live"}}`, wantCode: apperr.CodeAlreadyLive},
		{name: "eligibility", status: http.StatusBadRequest, body: `{"error":"scope_permission_missed"}`, wantCode: apperr.CodeEligibilityDenied},
		{name: "401 invalid token", status: http.StatusUnauthorized, body: `{"message":"bad token"}`, wantCode: apperr.CodeInvalidToken},
		{name: "403 invalid token", status: http.StatusForbidden, body: `{}`, wantCode: apperr.CodeInvalidToken},
		{name: "429 rate limited", status: http.StatusTooManyRequests, body: `{}`, wantCode: apperr.CodeRateLimited, retryable: true},
		{name: "500 upstream", status: http.StatusInternalServerError, body: `{"message":"boom"}`, wantCode: apperr.CodeUpstream},
		{name: "malformed JSON", status: http.StatusOK, body: `{"id":`, wantCode: apperr.CodeUpstream},
	}
	for _, tc := range statusCases {
		tc := tc
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			c := testClient(t, "tok", func(w http.ResponseWriter, r *http.Request) {
				writeJSON(w, tc.status, tc.body)
			})
			_, err := c.Start(context.Background(), "t", "cat", "")
			ae := wantAppErr(t, err, tc.wantCode)
			if ae.Retryable != tc.retryable {
				t.Errorf("Retryable = %v, want %v", ae.Retryable, tc.retryable)
			}
		})
	}

	t.Run("network error", func(t *testing.T) {
		t.Parallel()
		rt := roundTripFunc(func(*http.Request) (*http.Response, error) {
			return nil, errors.New("connection refused")
		})
		c := &Client{Token: "tok", BaseURL: "http://127.0.0.1:1/api/v5", HTTP: &http.Client{Transport: rt}}
		_, err := c.Start(context.Background(), "t", "cat", "")
		ae := wantAppErr(t, err, apperr.CodeNetwork)
		if !ae.Retryable {
			t.Error("Retryable = false, want true")
		}
	})

	t.Run("empty token no request", func(t *testing.T) {
		t.Parallel()
		var hits atomic.Int32
		c := testClient(t, "", func(w http.ResponseWriter, r *http.Request) {
			hits.Add(1)
			writeJSON(w, http.StatusOK, `{}`)
		})
		_, err := c.Start(context.Background(), "t", "cat", "")
		wantAppErr(t, err, apperr.CodeAuthRequired)
		if hits.Load() != 0 {
			t.Fatalf("server received %d requests, want 0", hits.Load())
		}
	})
}

func TestEndUsage(t *testing.T) {
	t.Parallel()
	var hits atomic.Int32
	c := testClient(t, "tok", func(w http.ResponseWriter, r *http.Request) {
		hits.Add(1)
		writeJSON(w, http.StatusOK, `{"success":true}`)
	})
	for _, id := range []string{"", "   ", "\t"} {
		err := c.End(context.Background(), id)
		wantAppErr(t, err, apperr.CodeUsage)
	}
	if hits.Load() != 0 {
		t.Fatalf("server received %d requests, want 0", hits.Load())
	}
}

func TestEndPathEscapingAndSuccess(t *testing.T) {
	t.Parallel()

	cases := []struct {
		name string
		id   string
	}{
		{name: "simple with space", id: "stream 42"},
		{name: "escaped path characters", id: "abc/def x?#"},
	}
	for _, tc := range cases {
		tc := tc
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			const token = "end-token"
			wantPath := "/api/v5/slobs/tiktok/stream/" + url.PathEscape(tc.id) + "/end"
			c := testClient(t, token, func(w http.ResponseWriter, r *http.Request) {
				if r.Method != http.MethodPost {
					t.Errorf("method = %q, want POST", r.Method)
				}
				if got := r.URL.EscapedPath(); got != wantPath {
					t.Errorf("escaped path = %q, want %q", got, wantPath)
				}
				if got := r.Header.Get("User-Agent"); got != DesktopUserAgent {
					t.Errorf("User-Agent = %q, want DesktopUserAgent", got)
				}
				if got := r.Header.Get("Authorization"); got != "Bearer "+token {
					t.Errorf("Authorization = %q, want Bearer token", got)
				}
				writeJSON(w, http.StatusOK, `{"success":true}`)
			})
			if err := c.End(context.Background(), tc.id); err != nil {
				t.Fatalf("End error: %v", err)
			}
		})
	}
}

func TestEndErrors(t *testing.T) {
	t.Parallel()

	cases := []struct {
		name      string
		status    int
		body      string
		wantCode  apperr.Code
		retryable bool
	}{
		{name: "success false", status: http.StatusOK, body: `{"success":false,"message":"cannot end"}`, wantCode: apperr.CodeUpstream},
		{name: "malformed JSON", status: http.StatusOK, body: `{"success":`, wantCode: apperr.CodeUpstream},
		{name: "404 status", status: http.StatusNotFound, body: `{}`, wantCode: apperr.CodeNotFound},
		{name: "404 stream_not_found", status: http.StatusNotFound, body: `{"error":"stream_not_found"}`, wantCode: apperr.CodeNotFound},
		{name: "400 stream_not_found", status: http.StatusBadRequest, body: `{"error":"stream_not_found"}`, wantCode: apperr.CodeNotFound},
		{name: "400 not_found", status: http.StatusBadRequest, body: `{"error":"not_found"}`, wantCode: apperr.CodeNotFound},
		{name: "400 stream_not_found object", status: http.StatusBadRequest, body: `{"error":{"code":"stream_not_found","message":"stream gone"}}`, wantCode: apperr.CodeNotFound},
		{name: "200 success false stream_not_found", status: http.StatusOK, body: `{"success":false,"error":"stream_not_found"}`, wantCode: apperr.CodeNotFound},
		{name: "401", status: http.StatusUnauthorized, body: `{}`, wantCode: apperr.CodeInvalidToken},
		{name: "403", status: http.StatusForbidden, body: `{}`, wantCode: apperr.CodeInvalidToken},
		{name: "429", status: http.StatusTooManyRequests, body: `{}`, wantCode: apperr.CodeRateLimited, retryable: true},
		{name: "500", status: http.StatusInternalServerError, body: `{"message":"failure"}`, wantCode: apperr.CodeUpstream},
	}
	for _, tc := range cases {
		tc := tc
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			c := testClient(t, "tok", func(w http.ResponseWriter, r *http.Request) {
				writeJSON(w, tc.status, tc.body)
			})
			err := c.End(context.Background(), "stream-1")
			ae := wantAppErr(t, err, tc.wantCode)
			if ae.Retryable != tc.retryable {
				t.Errorf("Retryable = %v, want %v", ae.Retryable, tc.retryable)
			}
		})
	}

	t.Run("network error", func(t *testing.T) {
		t.Parallel()
		rt := roundTripFunc(func(*http.Request) (*http.Response, error) {
			return nil, errors.New("connection reset")
		})
		c := &Client{Token: "tok", BaseURL: "http://127.0.0.1:1/api/v5", HTTP: &http.Client{Transport: rt}}
		err := c.End(context.Background(), "stream-1")
		wantAppErr(t, err, apperr.CodeNetwork)
	})

	t.Run("empty token no request", func(t *testing.T) {
		t.Parallel()
		var hits atomic.Int32
		c := testClient(t, "", func(w http.ResponseWriter, r *http.Request) {
			hits.Add(1)
			writeJSON(w, http.StatusOK, `{"success":true}`)
		})
		err := c.End(context.Background(), "stream-1")
		wantAppErr(t, err, apperr.CodeAuthRequired)
		if hits.Load() != 0 {
			t.Fatalf("server received %d requests, want 0", hits.Load())
		}
	})
}
