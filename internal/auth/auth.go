// Package auth implements the Streamlabs OAuth PKCE login flow used by the
// application: PKCE/state generation, the loopback callback listener, the
// authorization-code token exchange, and the end-to-end login orchestration.
package auth

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/jveko/streamlabs-tiktok-stream-key-generator/internal/apperr"
)

// DefaultBaseURL is the Streamlabs origin used when Config.BaseURL is empty.
const DefaultBaseURL = "https://streamlabs.com"

// DesktopUserAgent matches the Streamlabs Desktop client user agent.
const DesktopUserAgent = "Mozilla/5.0 (Windows NT 10.0; Win64; x64) AppleWebKit/537.36 (KHTML, like Gecko) StreamlabsDesktop/1.20.4 Chrome/122.0.6261.156 Electron/29.3.1 Safari/537.36"

const maxResponseBody = 1 << 20

// PKCE holds a generated auth code verifier and its S256 challenge.
type PKCE struct {
	Verifier  string
	Challenge string
}

// NewPKCE generates a 64-byte random verifier (128 hex characters) and its
// unpadded base64url SHA-256 challenge.
func NewPKCE() (PKCE, error) {
	raw := make([]byte, 64)
	if _, err := rand.Read(raw); err != nil {
		return PKCE{}, fmt.Errorf("generate PKCE verifier: %w", err)
	}
	verifier := hex.EncodeToString(raw)
	sum := sha256.Sum256([]byte(verifier))
	challenge := base64.RawURLEncoding.EncodeToString(sum[:])
	return PKCE{Verifier: verifier, Challenge: challenge}, nil
}

// GenerateState returns 32 random bytes hex-encoded (64 characters).
func GenerateState() (string, error) {
	raw := make([]byte, 32)
	if _, err := rand.Read(raw); err != nil {
		return "", fmt.Errorf("generate auth state: %w", err)
	}
	return hex.EncodeToString(raw), nil
}

// FreePort finds an available loopback TCP port. The port is only a hint until
// a listener binds it; StartCallback should generally be passed port 0 instead
// to avoid a bind race.
func FreePort() (int, error) {
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		return 0, apperr.New(apperr.CodeUnsupported, "no free local port available")
	}
	defer ln.Close()
	tcpAddr, ok := ln.Addr().(*net.TCPAddr)
	if !ok {
		return 0, apperr.New(apperr.CodeUnsupported, "no free local port available")
	}
	return tcpAddr.Port, nil
}

// AuthURL builds the Streamlabs desktop login URL. Bare tiktok and
// force_verify query flags are preserved for Streamlabs compatibility.
func AuthURL(baseURL string, port int, challenge, state string) string {
	base := strings.TrimRight(baseURL, "/")
	if base == "" {
		base = DefaultBaseURL
	}
	return base +
		"/slobs/login?skip_splash=true&external=electron&tiktok&force_verify&origin=slobs&port=" +
		strconv.Itoa(port) +
		"&code_challenge=" + url.QueryEscape(challenge) +
		"&code_flow=true&code_challenge_method=S256&state=" + url.QueryEscape(state)
}

// Config configures the auth HTTP client, origin, and browser launcher.
type Config struct {
	HTTP        *http.Client
	BaseURL     string
	OpenBrowser func(url string) error
}

// ExchangeResult is the outcome of exchanging an authorization code.
type ExchangeResult struct {
	Token            string
	PlatformID       string
	PlatformUsername string
}

type callbackOutcome struct {
	code string
	err  error
}

// Callback is a single-use loopback HTTP listener that receives the OAuth
// authorization code from Streamlabs.
type Callback struct {
	expectedState string
	port          int
	ln            net.Listener
	srv           *http.Server

	mu        sync.Mutex
	claimed   bool
	done      bool
	closed    bool
	outcome   callbackOutcome
	doneCh    chan struct{}
	closeOnce sync.Once
	closeErr  error
}

const callbackSuccessHTML = `<!doctype html><html><head><meta charset="utf-8"><title>Streamlabs TikTok</title></head><body><p>Login complete. You can close this window and return to the app.</p></body></html>`
const callbackErrorHTML = `<!doctype html><html><head><meta charset="utf-8"><title>Streamlabs TikTok</title></head><body><p>Login failed. You can close this window and return to the app.</p></body></html>`
const callbackNotFoundHTML = `<!doctype html><html><head><meta charset="utf-8"><title>Streamlabs TikTok</title></head><body><p>Not found.</p></body></html>`

// StartCallback binds 127.0.0.1:<port> exactly once (port 0 chooses an
// ephemeral port) and serves the OAuth callback.
func StartCallback(port int, expectedState string) (*Callback, error) {
	ln, err := net.Listen("tcp", net.JoinHostPort("127.0.0.1", strconv.Itoa(port)))
	if err != nil {
		return nil, apperr.New(apperr.CodeUnsupported, "callback port unavailable")
	}
	tcpAddr, ok := ln.Addr().(*net.TCPAddr)
	if !ok {
		_ = ln.Close()
		return nil, apperr.New(apperr.CodeUnsupported, "callback port unavailable")
	}

	c := &Callback{
		expectedState: expectedState,
		port:          tcpAddr.Port,
		ln:            ln,
		doneCh:        make(chan struct{}),
	}
	c.srv = &http.Server{
		Handler:           c,
		ReadHeaderTimeout: 5 * time.Second,
		ReadTimeout:       10 * time.Second,
		WriteTimeout:      10 * time.Second,
		IdleTimeout:       15 * time.Second,
	}
	go func() {
		_ = c.srv.Serve(ln)
	}()
	return c, nil
}

// Port returns the actual bound loopback port.
func (c *Callback) Port() int { return c.port }

func setCallbackHeaders(w http.ResponseWriter) {
	h := w.Header()
	h.Set("Content-Type", "text/html; charset=utf-8")
	h.Set("Cache-Control", "no-store")
	h.Set("Pragma", "no-cache")
	h.Set("Referrer-Policy", "no-referrer")
	h.Set("X-Content-Type-Options", "nosniff")
	h.Set("Content-Security-Policy", "default-src 'none'")
}

func writeCallbackResponse(w http.ResponseWriter, status int, body string) {
	setCallbackHeaders(w)
	w.Header().Set("Content-Length", strconv.Itoa(len(body)))
	w.WriteHeader(status)
	_, _ = io.WriteString(w, body)
	if flusher, ok := w.(http.Flusher); ok {
		flusher.Flush()
	}
}

func (c *Callback) claim() bool {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.done || c.claimed || c.closed {
		return false
	}
	c.claimed = true
	return true
}

func (c *Callback) complete(outcome callbackOutcome) {
	c.mu.Lock()
	if !c.done {
		c.done = true
		c.outcome = outcome
		close(c.doneCh)
	}
	c.mu.Unlock()
	_ = c.ln.Close()
}

func (c *Callback) finishError(w http.ResponseWriter, message string) {
	if !c.claim() {
		writeCallbackResponse(w, http.StatusBadRequest, callbackErrorHTML)
		return
	}
	writeCallbackResponse(w, http.StatusBadRequest, callbackErrorHTML)
	c.complete(callbackOutcome{err: apperr.New(apperr.CodeAuthRequired, message)})
}

// validHost accepts only loopback Host headers naming this callback port.
func (c *Callback) validHost(host string) bool {
	if host == "" {
		return false
	}
	hostname, port, err := net.SplitHostPort(host)
	if err != nil || port != strconv.Itoa(c.port) {
		return false
	}
	if hostname == "127.0.0.1" || hostname == "::1" {
		return true
	}
	return strings.EqualFold(hostname, "localhost")
}

func (c *Callback) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet {
		writeCallbackResponse(w, http.StatusMethodNotAllowed, callbackErrorHTML)
		return
	}
	if r.URL.Path != "/" && r.URL.Path != "/callback" {
		writeCallbackResponse(w, http.StatusNotFound, callbackNotFoundHTML)
		return
	}
	if !c.validHost(r.Host) {
		writeCallbackResponse(w, http.StatusBadRequest, callbackErrorHTML)
		return
	}

	c.mu.Lock()
	terminal := c.done || c.claimed || c.closed
	c.mu.Unlock()
	if terminal {
		writeCallbackResponse(w, http.StatusBadRequest, callbackErrorHTML)
		return
	}

	q := r.URL.Query()
	if _, hasError := q["error"]; hasError {
		c.finishError(w, "authorization was denied or failed")
		return
	}

	codes, hasCode := q["code"]
	if !hasCode || len(codes) != 1 || codes[0] == "" || q.Get("success") != "true" {
		writeCallbackResponse(w, http.StatusBadRequest, callbackErrorHTML)
		return
	}

	// Streamlabs Desktop's externalLogin builds the auth URL with only
	// port/code_challenge/code_flow=true (no state), and its callback reads
	// only success and code, so Streamlabs does not echo state. Accept a
	// missing state for compatibility; when state is present it must match
	// the expected value in constant time. PKCE S256 still binds the code to
	// this client's verifier.
	if stateValues, hasState := q["state"]; hasState {
		if len(stateValues) != 1 ||
			subtle.ConstantTimeCompare([]byte(stateValues[0]), []byte(c.expectedState)) != 1 {
			c.finishError(w, "callback state mismatch")
			return
		}
	}

	code := codes[0]
	if !c.claim() {
		writeCallbackResponse(w, http.StatusBadRequest, callbackErrorHTML)
		return
	}
	writeCallbackResponse(w, http.StatusOK, callbackSuccessHTML)
	c.complete(callbackOutcome{code: code})
}

func (c *Callback) shutdown() error {
	c.mu.Lock()
	c.closed = true
	if !c.done {
		c.done = true
		c.outcome = callbackOutcome{err: apperr.New(apperr.CodeAuthRequired, "login callback closed")}
		close(c.doneCh)
	}
	c.mu.Unlock()

	ctx, cancel := context.WithTimeout(context.Background(), 100*time.Millisecond)
	defer cancel()
	if err := c.srv.Shutdown(ctx); err != nil {
		_ = c.srv.Close()
	}
	_ = c.ln.Close()
	return nil
}

// Wait waits for the callback result or context completion. On deadline it
// returns CodeTimeout; on cancellation it returns ctx.Err(). In every case the
// listener is shut down and the callback is marked closed.
func (c *Callback) Wait(ctx context.Context) (string, error) {
	select {
	case <-c.doneCh:
		c.mu.Lock()
		outcome := c.outcome
		c.mu.Unlock()
		_ = c.Close()
		if outcome.err != nil {
			return "", outcome.err
		}
		return outcome.code, nil
	case <-ctx.Done():
		_ = c.Close()
		if errors.Is(ctx.Err(), context.DeadlineExceeded) {
			return "", apperr.New(apperr.CodeTimeout, "login timed out")
		}
		return "", ctx.Err()
	}
}

// Close shuts down the callback listener and unblocks Wait with an error if no
// callback completed. It is safe to call multiple times.
func (c *Callback) Close() error {
	c.closeOnce.Do(func() {
		c.closeErr = c.shutdown()
	})
	return c.closeErr
}

// Exchange exchanges an authorization code for a Streamlabs OAuth token. It
// intentionally uses GET to match the Streamlabs desktop client behavior.
func Exchange(ctx context.Context, cfg Config, code, verifier string) (*ExchangeResult, error) {
	base := strings.TrimRight(cfg.BaseURL, "/")
	if base == "" {
		base = DefaultBaseURL
	}
	endpoint := base + "/api/v5/slobs/auth/data?code_verifier=" +
		url.QueryEscape(verifier) + "&code=" + url.QueryEscape(code)

	req, err := http.NewRequestWithContext(ctx, http.MethodGet, endpoint, nil)
	if err != nil {
		return nil, apperr.New(apperr.CodeUpstream, "invalid token exchange request")
	}
	req.Header.Set("User-Agent", DesktopUserAgent)
	req.Header.Set("Accept", "*/*")
	req.Header.Set("Accept-Language", "en-US")
	req.Header.Set("Sec-Fetch-Site", "cross-site")
	req.Header.Set("Sec-Fetch-Mode", "cors")
	req.Header.Set("Sec-Fetch-Dest", "empty")

	client := cfg.HTTP
	if client == nil {
		client = &http.Client{Timeout: 30 * time.Second}
	}
	resp, err := client.Do(req)
	if err != nil {
		if ctxErr := ctx.Err(); ctxErr != nil {
			if errors.Is(ctxErr, context.DeadlineExceeded) {
				return nil, &apperr.Error{Code: apperr.CodeTimeout, Message: "token exchange timed out", Retryable: true}
			}
			return nil, ctxErr
		}
		return nil, &apperr.Error{Code: apperr.CodeNetwork, Message: "token exchange request failed", Retryable: true}
	}
	defer resp.Body.Close()

	switch resp.StatusCode {
	case http.StatusOK:
		// Continue to parse the response.
	case http.StatusUnauthorized, http.StatusForbidden:
		return nil, apperr.New(apperr.CodeAuthRequired, "token exchange was not authorized")
	case http.StatusTooManyRequests:
		return nil, &apperr.Error{Code: apperr.CodeRateLimited, Message: "token exchange rate limited", Retryable: true}
	default:
		return nil, apperr.New(apperr.CodeUpstream, fmt.Sprintf("token exchange failed with HTTP status %d", resp.StatusCode))
	}

	body, err := io.ReadAll(io.LimitReader(resp.Body, maxResponseBody+1))
	if err != nil {
		return nil, &apperr.Error{Code: apperr.CodeNetwork, Message: "failed to read token exchange response", Retryable: true}
	}
	if len(body) > maxResponseBody {
		return nil, apperr.New(apperr.CodeUpstream, "token exchange response too large")
	}

	var envelope struct {
		Success *bool `json:"success"`
		Data    *struct {
			OAuthToken       string          `json:"oauth_token"`
			PlatformID       json.RawMessage `json:"platform_id"`
			PlatformUsername string          `json:"platform_username"`
		} `json:"data"`
	}
	if err := json.Unmarshal(body, &envelope); err != nil {
		return nil, apperr.New(apperr.CodeUpstream, "invalid token exchange response")
	}
	if envelope.Data == nil || (envelope.Success != nil && !*envelope.Success) ||
		envelope.Data.OAuthToken == "" {
		return nil, apperr.New(apperr.CodeAuthRequired, "token exchange failed")
	}
	return &ExchangeResult{
		Token:            envelope.Data.OAuthToken,
		PlatformID:       parsePlatformID(envelope.Data.PlatformID),
		PlatformUsername: envelope.Data.PlatformUsername,
	}, nil
}

func parsePlatformID(raw json.RawMessage) string {
	s := strings.TrimSpace(string(raw))
	if s == "" || s == "null" {
		return ""
	}
	if s[0] == '"' {
		var out string
		if err := json.Unmarshal(raw, &out); err != nil {
			return ""
		}
		return out
	}
	if s[0] == '-' || (s[0] >= '0' && s[0] <= '9') {
		return s
	}
	return ""
}

// LoginOptions controls the interactive login flow.
type LoginOptions struct {
	Timeout      time.Duration
	CallbackPort int
	NoBrowser    bool
	OnURL        func(string)
}

// Login runs the full PKCE login flow: start the loopback callback, build the
// auth URL, hand it to OnURL and optionally the browser, wait for the code,
// then exchange it for a token.
func Login(ctx context.Context, cfg Config, opts LoginOptions) (*ExchangeResult, error) {
	timeout := opts.Timeout
	if timeout <= 0 {
		timeout = 5 * time.Minute
	}

	pkce, err := NewPKCE()
	if err != nil {
		return nil, apperr.New(apperr.CodeInternal, "failed to generate PKCE parameters")
	}
	state, err := GenerateState()
	if err != nil {
		return nil, apperr.New(apperr.CodeInternal, "failed to generate login state")
	}

	cb, err := StartCallback(opts.CallbackPort, state)
	if err != nil {
		return nil, err
	}
	defer cb.Close()

	// Start the login deadline before emitting the URL or launching the
	// browser so a slow launcher cannot outlive the configured timeout.
	waitCtx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()

	loginURL := AuthURL(cfg.BaseURL, cb.Port(), pkce.Challenge, state)
	if opts.OnURL != nil {
		opts.OnURL(loginURL)
	}
	if !opts.NoBrowser && cfg.OpenBrowser != nil {
		// Launch without blocking the login deadline; launcher errors are
		// ignored and the URL has already been handed to OnURL.
		go func() {
			_ = cfg.OpenBrowser(loginURL)
		}()
	}

	code, err := cb.Wait(waitCtx)
	if err != nil {
		return nil, err
	}
	return Exchange(waitCtx, cfg, code, pkce.Verifier)
}
