package auth

import (
	"context"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/jveko/streamlabs-tiktok-stream-key-generator/internal/apperr"
)

func requireAppErr(t *testing.T, err error, want apperr.Code) *apperr.Error {
	t.Helper()
	if err == nil {
		t.Fatalf("expected error with code %q, got nil", want)
	}
	var ae *apperr.Error
	if !errors.As(err, &ae) {
		t.Fatalf("expected *apperr.Error, got %T: %v", err, err)
	}
	if ae.Code != want {
		t.Fatalf("error code = %q, want %q (message %q)", ae.Code, want, ae.Message)
	}
	return ae
}

func TestNewPKCE(t *testing.T) {
	p, err := NewPKCE()
	if err != nil {
		t.Fatalf("NewPKCE: %v", err)
	}
	if len(p.Verifier) != 128 {
		t.Fatalf("verifier length = %d, want 128", len(p.Verifier))
	}
	if _, err := hex.DecodeString(p.Verifier); err != nil {
		t.Fatalf("verifier is not hex: %v", err)
	}
	sum := sha256.Sum256([]byte(p.Verifier))
	wantChallenge := base64.RawURLEncoding.EncodeToString(sum[:])
	if p.Challenge != wantChallenge {
		t.Fatalf("challenge = %q, want %q", p.Challenge, wantChallenge)
	}
	if strings.Contains(p.Challenge, "=") {
		t.Fatalf("challenge must be unpadded, got %q", p.Challenge)
	}
	if len(p.Challenge) != 43 {
		t.Fatalf("challenge length = %d, want 43", len(p.Challenge))
	}

	p2, err := NewPKCE()
	if err != nil {
		t.Fatalf("NewPKCE second: %v", err)
	}
	if p.Verifier == p2.Verifier {
		t.Fatal("two PKCE verifiers are identical")
	}
	if p.Challenge == p2.Challenge {
		t.Fatal("two PKCE challenges are identical")
	}
}

func TestGenerateState(t *testing.T) {
	s1, err := GenerateState()
	if err != nil {
		t.Fatalf("GenerateState: %v", err)
	}
	if len(s1) != 64 {
		t.Fatalf("state length = %d, want 64", len(s1))
	}
	if _, err := hex.DecodeString(s1); err != nil {
		t.Fatalf("state is not hex: %v", err)
	}
	s2, err := GenerateState()
	if err != nil {
		t.Fatalf("GenerateState second: %v", err)
	}
	if s1 == s2 {
		t.Fatal("two states are identical")
	}
}

func TestAuthURL(t *testing.T) {
	challenge := "challenge+/=value"
	state := "state+/=value"
	raw := AuthURL("https://example.test/", 43210, challenge, state)

	u, err := url.Parse(raw)
	if err != nil {
		t.Fatalf("parse URL: %v", err)
	}
	if u.Scheme != "https" || u.Host != "example.test" {
		t.Fatalf("unexpected base: %s", raw)
	}
	if u.Path != "/slobs/login" {
		t.Fatalf("path = %q, want /slobs/login", u.Path)
	}

	if !strings.Contains(raw, "&tiktok&") {
		t.Fatalf("URL missing bare tiktok flag: %s", raw)
	}
	if !strings.Contains(raw, "&force_verify&") {
		t.Fatalf("URL missing bare force_verify flag: %s", raw)
	}
	if strings.Contains(raw, "tiktok=") || strings.Contains(raw, "force_verify=") {
		t.Fatalf("flags must be bare: %s", raw)
	}
	if strings.Contains(raw, "challenge+/=") || strings.Contains(raw, "state+/=") {
		t.Fatalf("values must be escaped: %s", raw)
	}

	q := u.Query()
	wants := map[string]string{
		"skip_splash":           "true",
		"external":              "electron",
		"origin":                "slobs",
		"port":                  "43210",
		"code_challenge":        challenge,
		"code_flow":             "true",
		"code_challenge_method": "S256",
		"state":                 state,
	}
	for key, want := range wants {
		if got := q.Get(key); got != want {
			t.Errorf("query %s = %q, want %q", key, got, want)
		}
	}
	if !q.Has("tiktok") || !q.Has("force_verify") {
		t.Errorf("query missing bare flags: %v", q)
	}

	// Empty base URL falls back to DefaultBaseURL, and trailing slashes are
	// trimmed.
	def := AuthURL("", 1234, "c", "s")
	if !strings.HasPrefix(def, DefaultBaseURL+"/slobs/login?") {
		t.Fatalf("default base URL not used: %s", def)
	}
}

func TestFreePort(t *testing.T) {
	port, err := FreePort()
	if err != nil {
		t.Fatalf("FreePort: %v", err)
	}
	if port <= 0 || port > 65535 {
		t.Fatalf("port out of range: %d", port)
	}
	ln, err := net.Listen("tcp", net.JoinHostPort("127.0.0.1", strconv.Itoa(port)))
	if err != nil {
		t.Fatalf("FreePort returned unusable port %d: %v", port, err)
	}
	_ = ln.Close()
}

func callbackURL(port int, path string) string {
	return fmt.Sprintf("http://127.0.0.1:%d%s", port, path)
}

func httpGet(t *testing.T, client *http.Client, rawURL string) (*http.Response, string) {
	t.Helper()
	req, err := http.NewRequest(http.MethodGet, rawURL, nil)
	if err != nil {
		t.Fatalf("new request: %v", err)
	}
	resp, err := client.Do(req)
	if err != nil {
		t.Fatalf("GET %s: %v", rawURL, err)
	}
	defer resp.Body.Close()
	body, err := io.ReadAll(resp.Body)
	if err != nil {
		t.Fatalf("read body: %v", err)
	}
	return resp, string(body)
}

func checkSecurityHeaders(t *testing.T, resp *http.Response) {
	t.Helper()
	wants := map[string]string{
		"Content-Type":            "text/html; charset=utf-8",
		"Cache-Control":           "no-store",
		"Pragma":                  "no-cache",
		"Referrer-Policy":         "no-referrer",
		"X-Content-Type-Options":  "nosniff",
		"Content-Security-Policy": "default-src 'none'",
	}
	for key, want := range wants {
		if got := resp.Header.Get(key); got != want {
			t.Errorf("header %s = %q, want %q", key, got, want)
		}
	}
}

func TestCallbackSuccessMatchingState(t *testing.T) {
	state, err := GenerateState()
	if err != nil {
		t.Fatal(err)
	}
	cb, err := StartCallback(0, state)
	if err != nil {
		t.Fatalf("StartCallback: %v", err)
	}
	if cb.Port() <= 0 {
		t.Fatalf("callback port = %d", cb.Port())
	}

	client := &http.Client{Timeout: 2 * time.Second}
	resp, body := httpGet(t, client, callbackURL(cb.Port(), "/?success=true&code=code-123&state="+url.QueryEscape(state)))
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("status = %d, want 200", resp.StatusCode)
	}
	checkSecurityHeaders(t, resp)
	if strings.Contains(body, "code-123") || strings.Contains(body, state) {
		t.Fatalf("response body echoed query values: %q", body)
	}

	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()
	code, err := cb.Wait(ctx)
	if err != nil {
		t.Fatalf("Wait: %v", err)
	}
	if code != "code-123" {
		t.Fatalf("code = %q, want code-123", code)
	}
	if err := cb.Close(); err != nil {
		t.Fatalf("Close: %v", err)
	}
	if err := cb.Close(); err != nil {
		t.Fatalf("second Close: %v", err)
	}
}

func TestCallbackAcceptCallbackPathAndMissingState(t *testing.T) {
	cb, err := StartCallback(0, "expected-state")
	if err != nil {
		t.Fatalf("StartCallback: %v", err)
	}
	client := &http.Client{Timeout: 2 * time.Second}
	resp, _ := httpGet(t, client, callbackURL(cb.Port(), "/callback?success=true&code=abc"))
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("status = %d, want 200", resp.StatusCode)
	}

	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()
	code, err := cb.Wait(ctx)
	if err != nil {
		t.Fatalf("Wait: %v", err)
	}
	if code != "abc" {
		t.Fatalf("code = %q, want abc", code)
	}
}

func TestCallbackRejectsWrongState(t *testing.T) {
	cb, err := StartCallback(0, "expected-state")
	if err != nil {
		t.Fatalf("StartCallback: %v", err)
	}
	client := &http.Client{Timeout: 2 * time.Second}
	resp, body := httpGet(t, client, callbackURL(cb.Port(), "/?success=true&code=abc&state=wrong-state"))
	if resp.StatusCode != http.StatusBadRequest {
		t.Fatalf("status = %d, want 400", resp.StatusCode)
	}
	checkSecurityHeaders(t, resp)
	if strings.Contains(body, "abc") || strings.Contains(body, "wrong-state") {
		t.Fatalf("response body echoed query values: %q", body)
	}

	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()
	_, err = cb.Wait(ctx)
	requireAppErr(t, err, apperr.CodeAuthRequired)
}

func TestCallbackRejectsProviderError(t *testing.T) {
	cb, err := StartCallback(0, "expected-state")
	if err != nil {
		t.Fatalf("StartCallback: %v", err)
	}
	client := &http.Client{Timeout: 2 * time.Second}
	resp, body := httpGet(t, client, callbackURL(cb.Port(), "/?error=access_denied&success=false"))
	if resp.StatusCode != http.StatusBadRequest {
		t.Fatalf("status = %d, want 400", resp.StatusCode)
	}
	checkSecurityHeaders(t, resp)
	if strings.Contains(body, "access_denied") {
		t.Fatalf("response body echoed provider error: %q", body)
	}

	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()
	_, err = cb.Wait(ctx)
	requireAppErr(t, err, apperr.CodeAuthRequired)
}

func TestCallbackRejectsMalformedQueries(t *testing.T) {
	cases := []string{
		"/?success=true",
		"/?success=true&code=",
		"/?code=abc",
		"/?success=false&code=abc",
		"/?success=true&code=a&code=b",
	}
	for _, path := range cases {
		t.Run(path, func(t *testing.T) {
			cb, err := StartCallback(0, "expected-state")
			if err != nil {
				t.Fatalf("StartCallback: %v", err)
			}
			defer cb.Close()
			client := &http.Client{Timeout: 2 * time.Second}
			resp, _ := httpGet(t, client, callbackURL(cb.Port(), path))
			if resp.StatusCode != http.StatusBadRequest {
				t.Fatalf("status = %d, want 400", resp.StatusCode)
			}
			// Malformed callbacks must not complete the waiter; a valid
			// callback can still arrive.
			ctx, cancel := context.WithTimeout(context.Background(), 20*time.Millisecond)
			defer cancel()
			_, err = cb.Wait(ctx)
			requireAppErr(t, err, apperr.CodeTimeout)
		})
	}
}

func httpGetWithHost(t *testing.T, client *http.Client, rawURL, host string) (*http.Response, string) {
	t.Helper()
	req, err := http.NewRequest(http.MethodGet, rawURL, nil)
	if err != nil {
		t.Fatalf("new request: %v", err)
	}
	req.Host = host
	resp, err := client.Do(req)
	if err != nil {
		t.Fatalf("GET %s with Host %q: %v", rawURL, host, err)
	}
	defer resp.Body.Close()
	body, err := io.ReadAll(resp.Body)
	if err != nil {
		t.Fatalf("read body: %v", err)
	}
	return resp, string(body)
}

func TestCallbackAcceptsLoopbackHosts(t *testing.T) {
	for _, hostFn := range []struct {
		name string
		host func(port int) string
	}{
		{name: "ipv4", host: func(p int) string { return fmt.Sprintf("127.0.0.1:%d", p) }},
		{name: "localhost", host: func(p int) string { return fmt.Sprintf("localhost:%d", p) }},
		{name: "localhost uppercase", host: func(p int) string { return fmt.Sprintf("LOCALHOST:%d", p) }},
		{name: "ipv6", host: func(p int) string { return fmt.Sprintf("[::1]:%d", p) }},
	} {
		t.Run(hostFn.name, func(t *testing.T) {
			state := "expected-state"
			cb, err := StartCallback(0, state)
			if err != nil {
				t.Fatalf("StartCallback: %v", err)
			}
			defer cb.Close()
			client := &http.Client{Timeout: 2 * time.Second}
			path := "/?success=true&code=host-code&state=" + url.QueryEscape(state)
			resp, _ := httpGetWithHost(t, client, callbackURL(cb.Port(), path), hostFn.host(cb.Port()))
			if resp.StatusCode != http.StatusOK {
				t.Fatalf("status = %d, want 200", resp.StatusCode)
			}
			checkSecurityHeaders(t, resp)

			ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
			defer cancel()
			code, err := cb.Wait(ctx)
			if err != nil {
				t.Fatalf("Wait: %v", err)
			}
			if code != "host-code" {
				t.Fatalf("code = %q, want host-code", code)
			}
		})
	}
}

func TestCallbackRejectsInvalidHostsAndStillCompletesLater(t *testing.T) {
	state := "expected-state"
	codeStr := "secret-code"
	cb, err := StartCallback(0, state)
	if err != nil {
		t.Fatalf("StartCallback: %v", err)
	}
	defer cb.Close()
	client := &http.Client{Timeout: 2 * time.Second}
	path := "/?success=true&code=" + codeStr + "&state=" + url.QueryEscape(state)

	invalidHosts := []string{
		"evil.example",
		fmt.Sprintf("evil.example:%d", cb.Port()),
		fmt.Sprintf("localhost:%d", cb.Port()+1),
		fmt.Sprintf("127.0.0.1:%d", cb.Port()+1),
		fmt.Sprintf("[::1]:%d", cb.Port()+1),
	}
	for _, host := range invalidHosts {
		resp, body := httpGetWithHost(t, client, callbackURL(cb.Port(), path), host)
		if resp.StatusCode != http.StatusBadRequest && resp.StatusCode != http.StatusMisdirectedRequest {
			t.Fatalf("Host %q status = %d, want 400 or 421", host, resp.StatusCode)
		}
		checkSecurityHeaders(t, resp)
		if strings.Contains(body, codeStr) || strings.Contains(body, state) {
			t.Fatalf("response body echoed query values for Host %q: %q", host, body)
		}
	}

	// A callback with no Host header (e.g. HTTP/1.0) must also be rejected
	// without completing the wait.
	req := httptest.NewRequest(http.MethodGet, path, nil)
	req.Host = ""
	rec := httptest.NewRecorder()
	cb.ServeHTTP(rec, req)
	if rec.Code != http.StatusBadRequest && rec.Code != http.StatusMisdirectedRequest {
		t.Fatalf("missing Host status = %d, want 400 or 421", rec.Code)
	}
	checkSecurityHeaders(t, rec.Result())
	if strings.Contains(rec.Body.String(), codeStr) || strings.Contains(rec.Body.String(), state) {
		t.Fatalf("missing Host response echoed query values: %q", rec.Body.String())
	}

	// The wait is still pending; a legitimate callback completes it.
	resp, _ := httpGet(t, client, callbackURL(cb.Port(), path))
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("valid status = %d, want 200", resp.StatusCode)
	}

	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()
	gotCode, err := cb.Wait(ctx)
	if err != nil {
		t.Fatalf("Wait: %v", err)
	}
	if gotCode != codeStr {
		t.Fatalf("code = %q, want %q", gotCode, codeStr)
	}
}

func TestCallbackWrongPathKeepsWaiting(t *testing.T) {
	state := "expected-state"
	cb, err := StartCallback(0, state)
	if err != nil {
		t.Fatalf("StartCallback: %v", err)
	}
	defer cb.Close()
	client := &http.Client{Timeout: 2 * time.Second}

	resp, _ := httpGet(t, client, callbackURL(cb.Port(), "/favicon.ico"))
	if resp.StatusCode != http.StatusNotFound {
		t.Fatalf("status = %d, want 404", resp.StatusCode)
	}
	checkSecurityHeaders(t, resp)

	resp, _ = httpGet(t, client, callbackURL(cb.Port(), "/?success=true&code=valid&state="+url.QueryEscape(state)))
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("status = %d, want 200", resp.StatusCode)
	}

	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()
	code, err := cb.Wait(ctx)
	if err != nil {
		t.Fatalf("Wait: %v", err)
	}
	if code != "valid" {
		t.Fatalf("code = %q, want valid", code)
	}
}

func TestCallbackRejectsNonGET(t *testing.T) {
	cb, err := StartCallback(0, "expected-state")
	if err != nil {
		t.Fatalf("StartCallback: %v", err)
	}
	defer cb.Close()
	client := &http.Client{Timeout: 2 * time.Second}
	req, err := http.NewRequest(http.MethodPost, callbackURL(cb.Port(), "/?success=true&code=abc"), nil)
	if err != nil {
		t.Fatal(err)
	}
	resp, err := client.Do(req)
	if err != nil {
		t.Fatalf("POST: %v", err)
	}
	resp.Body.Close()
	if resp.StatusCode != http.StatusMethodNotAllowed {
		t.Fatalf("status = %d, want 405", resp.StatusCode)
	}
	checkSecurityHeaders(t, resp)

	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Millisecond)
	defer cancel()
	_, err = cb.Wait(ctx)
	requireAppErr(t, err, apperr.CodeTimeout)
}

func TestCallbackSubsequentRequestDoesNotResignal(t *testing.T) {
	state := "expected-state"
	cb, err := StartCallback(0, state)
	if err != nil {
		t.Fatalf("StartCallback: %v", err)
	}
	transport := &http.Transport{}
	defer transport.CloseIdleConnections()
	client := &http.Client{Timeout: 2 * time.Second, Transport: transport}

	resp, _ := httpGet(t, client, callbackURL(cb.Port(), "/?success=true&code=first&state="+url.QueryEscape(state)))
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("first status = %d, want 200", resp.StatusCode)
	}
	resp, _ = httpGet(t, client, callbackURL(cb.Port(), "/?success=true&code=second&state="+url.QueryEscape(state)))
	if resp.StatusCode != http.StatusBadRequest && resp.StatusCode != http.StatusNotFound {
		t.Fatalf("second status = %d, want 400 or 404", resp.StatusCode)
	}

	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()
	code, err := cb.Wait(ctx)
	if err != nil {
		t.Fatalf("Wait: %v", err)
	}
	if code != "first" {
		t.Fatalf("code = %q, want first", code)
	}
}

func TestStartCallbackBindConflict(t *testing.T) {
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatalf("listen: %v", err)
	}
	defer ln.Close()
	port := ln.Addr().(*net.TCPAddr).Port

	cb, err := StartCallback(port, "expected-state")
	if cb != nil {
		_ = cb.Close()
		t.Fatal("StartCallback returned a callback despite bind conflict")
	}
	ae := requireAppErr(t, err, apperr.CodeUnsupported)
	if !strings.Contains(ae.Message, "callback port unavailable") {
		t.Fatalf("message = %q, want callback port unavailable", ae.Message)
	}
}

func TestCallbackTimeout(t *testing.T) {
	cb, err := StartCallback(0, "expected-state")
	if err != nil {
		t.Fatalf("StartCallback: %v", err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Millisecond)
	defer cancel()
	_, err = cb.Wait(ctx)
	requireAppErr(t, err, apperr.CodeTimeout)
}

func TestCallbackCancel(t *testing.T) {
	cb, err := StartCallback(0, "expected-state")
	if err != nil {
		t.Fatalf("StartCallback: %v", err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	_, err = cb.Wait(ctx)
	if !errors.Is(err, context.Canceled) {
		t.Fatalf("Wait error = %v, want context.Canceled", err)
	}
}

func TestCallbackCloseUnblocksWait(t *testing.T) {
	cb, err := StartCallback(0, "expected-state")
	if err != nil {
		t.Fatalf("StartCallback: %v", err)
	}
	if err := cb.Close(); err != nil {
		t.Fatalf("Close: %v", err)
	}
	if err := cb.Close(); err != nil {
		t.Fatalf("second Close: %v", err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()
	_, err = cb.Wait(ctx)
	if err == nil {
		t.Fatal("Wait returned nil error after Close")
	}
}

func TestExchangeSuccess(t *testing.T) {
	var gotQuery url.Values
	var gotHeaders http.Header
	var gotMethod, gotPath string

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		gotMethod = r.Method
		gotPath = r.URL.Path
		gotQuery = r.URL.Query()
		gotHeaders = r.Header.Clone()
		w.Header().Set("Content-Type", "application/json")
		_, _ = io.WriteString(w, `{"success":true,"data":{"oauth_token":"token-xyz","platform_id":"98765","platform_username":"alice"}}`)
	}))
	defer srv.Close()

	verifier := "verifier+with/special=chars"
	code := "code+with/special=chars"
	res, err := Exchange(context.Background(), Config{HTTP: srv.Client(), BaseURL: srv.URL + "/"}, code, verifier)
	if err != nil {
		t.Fatalf("Exchange: %v", err)
	}
	if gotMethod != http.MethodGet {
		t.Errorf("method = %q, want GET", gotMethod)
	}
	if gotPath != "/api/v5/slobs/auth/data" {
		t.Errorf("path = %q, want /api/v5/slobs/auth/data", gotPath)
	}
	if gotQuery.Get("code") != code {
		t.Errorf("query code = %q, want %q", gotQuery.Get("code"), code)
	}
	if gotQuery.Get("code_verifier") != verifier {
		t.Errorf("query code_verifier = %q, want %q", gotQuery.Get("code_verifier"), verifier)
	}
	wantHeaders := map[string]string{
		"User-Agent":      DesktopUserAgent,
		"Accept":          "*/*",
		"Accept-Language": "en-US",
		"Sec-Fetch-Site":  "cross-site",
		"Sec-Fetch-Mode":  "cors",
		"Sec-Fetch-Dest":  "empty",
	}
	for key, want := range wantHeaders {
		if got := gotHeaders.Get(key); got != want {
			t.Errorf("header %s = %q, want %q", key, got, want)
		}
	}
	if authz := gotHeaders.Get("Authorization"); authz != "" {
		t.Errorf("unexpected Authorization header: %q", authz)
	}
	if res.Token != "token-xyz" || res.PlatformID != "98765" || res.PlatformUsername != "alice" {
		t.Errorf("result = %+v", res)
	}
}

func TestExchangeResponseVariations(t *testing.T) {
	tests := []struct {
		name         string
		body         string
		wantToken    string
		wantPlatform string
		wantUsername string
	}{
		{
			name:         "numeric platform id",
			body:         `{"success":true,"data":{"oauth_token":"tok1","platform_id":1234567890123,"platform_username":"bob"}}`,
			wantToken:    "tok1",
			wantPlatform: "1234567890123",
			wantUsername: "bob",
		},
		{
			name:         "missing platform fields tolerated",
			body:         `{"success":true,"data":{"oauth_token":"tok2"}}`,
			wantToken:    "tok2",
			wantPlatform: "",
			wantUsername: "",
		},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				_, _ = io.WriteString(w, tc.body)
			}))
			defer srv.Close()
			res, err := Exchange(context.Background(), Config{HTTP: srv.Client(), BaseURL: srv.URL}, "c", "v")
			if err != nil {
				t.Fatalf("Exchange: %v", err)
			}
			if res.Token != tc.wantToken || res.PlatformID != tc.wantPlatform || res.PlatformUsername != tc.wantUsername {
				t.Fatalf("result = %+v", res)
			}
		})
	}
}

func TestExchangeErrors(t *testing.T) {
	tests := []struct {
		name      string
		status    int
		body      string
		wantCode  apperr.Code
		retryable bool
	}{
		{name: "401", status: http.StatusUnauthorized, body: `{"success":false}`, wantCode: apperr.CodeAuthRequired},
		{name: "403", status: http.StatusForbidden, body: `forbidden`, wantCode: apperr.CodeAuthRequired},
		{name: "429", status: http.StatusTooManyRequests, body: `slow down`, wantCode: apperr.CodeRateLimited, retryable: true},
		{name: "500", status: http.StatusInternalServerError, body: `boom secret`, wantCode: apperr.CodeUpstream},
		{name: "success false", status: http.StatusOK, body: `{"success":false,"data":{"oauth_token":"should-not-leak"}}`, wantCode: apperr.CodeAuthRequired},
		{name: "missing token", status: http.StatusOK, body: `{"success":true,"data":{"platform_id":"1"}}`, wantCode: apperr.CodeAuthRequired},
		{name: "invalid json", status: http.StatusOK, body: `{"success":true,`, wantCode: apperr.CodeUpstream},
		{name: "empty body", status: http.StatusOK, body: ``, wantCode: apperr.CodeUpstream},
		{name: "oversized body", status: http.StatusOK, body: oversizedBody(), wantCode: apperr.CodeUpstream},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				w.WriteHeader(tc.status)
				_, _ = io.WriteString(w, tc.body)
			}))
			defer srv.Close()
			res, err := Exchange(context.Background(), Config{HTTP: srv.Client(), BaseURL: srv.URL}, "secret-code", "secret-verifier")
			if res != nil {
				t.Fatalf("result = %+v, want nil", res)
			}
			ae := requireAppErr(t, err, tc.wantCode)
			if ae.Retryable != tc.retryable {
				t.Errorf("retryable = %v, want %v", ae.Retryable, tc.retryable)
			}
			if strings.Contains(ae.Message, "secret-code") || strings.Contains(ae.Message, "secret-verifier") {
				t.Errorf("error message leaked code/verifier: %q", ae.Message)
			}
			if strings.Contains(ae.Message, "should-not-leak") || strings.Contains(ae.Message, "boom secret") {
				t.Errorf("error message leaked response body: %q", ae.Message)
			}
		})
	}
}

func oversizedBody() string {
	return `{"success":true,"data":{"oauth_token":"x"},"pad":"` + strings.Repeat("a", 1<<20) + `"}`
}

func TestExchangeNetworkError(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {}))
	baseURL := srv.URL
	client := srv.Client()
	srv.Close()

	res, err := Exchange(context.Background(), Config{HTTP: client, BaseURL: baseURL}, "secret-code", "secret-verifier")
	if res != nil {
		t.Fatalf("result = %+v, want nil", res)
	}
	ae := requireAppErr(t, err, apperr.CodeNetwork)
	if !ae.Retryable {
		t.Error("network error should be retryable")
	}
	if strings.Contains(ae.Message, "secret-code") || strings.Contains(ae.Message, "secret-verifier") {
		t.Errorf("error message leaked code/verifier: %q", ae.Message)
	}
}

func TestLoginEndToEnd(t *testing.T) {
	var exchangeCalls atomic.Int32
	var authURL string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/api/v5/slobs/auth/data" {
			http.NotFound(w, r)
			return
		}
		exchangeCalls.Add(1)
		u, err := url.Parse(authURL)
		if err != nil {
			t.Errorf("parse auth URL: %v", err)
			return
		}
		challenge := u.Query().Get("code_challenge")
		verifier := r.URL.Query().Get("code_verifier")
		sum := sha256.Sum256([]byte(verifier))
		if want := base64.RawURLEncoding.EncodeToString(sum[:]); challenge != want {
			t.Errorf("challenge/verifier mismatch: challenge=%q want=%q", challenge, want)
		}
		if r.URL.Query().Get("code") != "abc" {
			t.Errorf("exchange code = %q, want abc", r.URL.Query().Get("code"))
		}
		w.Header().Set("Content-Type", "application/json")
		_, _ = io.WriteString(w, `{"success":true,"data":{"oauth_token":"login-token","platform_id":42,"platform_username":"alice"}}`)
	}))
	defer srv.Close()

	var onURLCount, browserCount atomic.Int32
	var browserURLMu sync.Mutex
	var browserURL string
	cfg := Config{
		BaseURL: srv.URL,
		HTTP:    srv.Client(),
		OpenBrowser: func(rawURL string) error {
			browserCount.Add(1)
			browserURLMu.Lock()
			browserURL = rawURL
			browserURLMu.Unlock()
			u, err := url.Parse(rawURL)
			if err != nil {
				return err
			}
			q := u.Query()
			cbURL := fmt.Sprintf("http://127.0.0.1:%s/?success=true&code=abc&state=%s", q.Get("port"), url.QueryEscape(q.Get("state")))
			client := &http.Client{Timeout: 2 * time.Second}
			resp, err := client.Get(cbURL)
			if err != nil {
				return err
			}
			defer resp.Body.Close()
			_, _ = io.Copy(io.Discard, resp.Body)
			return nil
		},
	}

	res, err := Login(context.Background(), cfg, LoginOptions{
		Timeout: 2 * time.Second,
		OnURL: func(u string) {
			authURL = u
			onURLCount.Add(1)
		},
	})
	if err != nil {
		t.Fatalf("Login: %v", err)
	}
	if res.Token != "login-token" || res.PlatformID != "42" || res.PlatformUsername != "alice" {
		t.Fatalf("result = %+v", res)
	}
	if onURLCount.Load() != 1 {
		t.Errorf("OnURL calls = %d, want 1", onURLCount.Load())
	}
	if browserCount.Load() != 1 {
		t.Errorf("OpenBrowser calls = %d, want 1", browserCount.Load())
	}
	browserURLMu.Lock()
	gotBrowserURL := browserURL
	browserURLMu.Unlock()
	if gotBrowserURL != authURL {
		t.Errorf("browser URL %q != OnURL %q", gotBrowserURL, authURL)
	}
	if exchangeCalls.Load() != 1 {
		t.Errorf("exchange calls = %d, want 1", exchangeCalls.Load())
	}
	u, err := url.Parse(authURL)
	if err != nil {
		t.Fatalf("parse auth URL: %v", err)
	}
	if u.Query().Get("code_challenge_method") != "S256" || u.Query().Get("state") == "" {
		t.Errorf("auth URL missing PKCE/state params: %s", authURL)
	}
}

func TestLoginNoBrowser(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = io.WriteString(w, `{"success":true,"data":{"oauth_token":"tok","platform_id":"7","platform_username":"carol"}}`)
	}))
	defer srv.Close()

	var browserCalled atomic.Bool
	cfg := Config{
		BaseURL: srv.URL,
		HTTP:    srv.Client(),
		OpenBrowser: func(string) error {
			browserCalled.Store(true)
			return nil
		},
	}
	res, err := Login(context.Background(), cfg, LoginOptions{
		Timeout:   2 * time.Second,
		NoBrowser: true,
		OnURL: func(rawURL string) {
			u, err := url.Parse(rawURL)
			if err != nil {
				t.Errorf("parse auth URL: %v", err)
				return
			}
			q := u.Query()
			cbURL := fmt.Sprintf("http://127.0.0.1:%s/callback?success=true&code=xyz&state=%s", q.Get("port"), url.QueryEscape(q.Get("state")))
			resp, err := http.Get(cbURL)
			if err != nil {
				t.Errorf("callback GET: %v", err)
				return
			}
			defer resp.Body.Close()
			_, _ = io.Copy(io.Discard, resp.Body)
		},
	})
	if err != nil {
		t.Fatalf("Login: %v", err)
	}
	if browserCalled.Load() {
		t.Error("OpenBrowser was called despite NoBrowser")
	}
	if res.Token != "tok" || res.PlatformID != "7" || res.PlatformUsername != "carol" {
		t.Fatalf("result = %+v", res)
	}
}

func TestLoginTimeout(t *testing.T) {
	var called atomic.Bool
	cfg := Config{
		OpenBrowser: func(string) error {
			called.Store(true)
			return nil
		},
	}
	start := time.Now()
	res, err := Login(context.Background(), cfg, LoginOptions{
		Timeout:   30 * time.Millisecond,
		NoBrowser: true,
	})
	if res != nil {
		t.Fatalf("result = %+v, want nil", res)
	}
	requireAppErr(t, err, apperr.CodeTimeout)
	if called.Load() {
		t.Error("OpenBrowser was called despite NoBrowser")
	}
	if elapsed := time.Since(start); elapsed > 2*time.Second {
		t.Fatalf("Login timeout took too long: %v", elapsed)
	}
}

func TestLoginTimeoutDuringBrowserLaunch(t *testing.T) {
	var launched atomic.Bool
	cfg := Config{
		OpenBrowser: func(string) error {
			launched.Store(true)
			time.Sleep(600 * time.Millisecond)
			return nil
		},
	}
	start := time.Now()
	res, err := Login(context.Background(), cfg, LoginOptions{Timeout: 150 * time.Millisecond})
	if res != nil {
		t.Fatalf("result = %+v, want nil", res)
	}
	requireAppErr(t, err, apperr.CodeTimeout)
	elapsed := time.Since(start)
	if elapsed >= 500*time.Millisecond {
		t.Fatalf("Login waited %v for blocking OpenBrowser; want prompt timeout", elapsed)
	}
	if !launched.Load() {
		t.Error("OpenBrowser was not launched")
	}
}

func TestLoginContextCanceled(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	_, err := Login(ctx, Config{}, LoginOptions{Timeout: 2 * time.Second, NoBrowser: true})
	if !errors.Is(err, context.Canceled) {
		t.Fatalf("Login error = %v, want context.Canceled", err)
	}
}

func TestOpenBrowserInvalidURL(t *testing.T) {
	for _, raw := range []string{"", "not a url", "javascript:alert(1)", "file:///etc/passwd", "ftp://example.com/file"} {
		if err := OpenBrowser(raw); err == nil {
			t.Errorf("OpenBrowser(%q) returned nil, want error", raw)
		}
	}
}
