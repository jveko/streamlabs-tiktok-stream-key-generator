// Package streamlabs implements the Streamlabs v5 API calls used to inspect
// TikTok link state, search categories, and start/end live streams.
package streamlabs

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"mime/multipart"
	"net/http"
	"net/url"
	"regexp"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/jveko/streamlabs-tiktok-stream-key-generator/internal/apperr"
)

// DefaultBaseURL is the Streamlabs v5 API base used when Client.BaseURL is empty.
const DefaultBaseURL = "https://streamlabs.com/api/v5"

// DesktopUserAgent identifies the client as Streamlabs Desktop; the API's
// TikTok endpoints expect this user agent.
const DesktopUserAgent = "Mozilla/5.0 (Windows NT 10.0; Win64; x64) AppleWebKit/537.36 (KHTML, like Gecko) StreamlabsDesktop/1.17.0 Chrome/122.0.6261.156 Electron/29.3.1 Safari/537.36"

const (
	defaultHTTPTimeout   = 30 * time.Second
	maxResponseBodyBytes = 1 << 20
	maxErrorMessageRunes = 200
	maxSearchQueryRunes  = 25
)

// Client is a Streamlabs v5 API client scoped to one bearer token.
type Client struct {
	Token   string
	BaseURL string
	HTTP    *http.Client
}

// New returns a Client with the default base URL and timeout.
func New(token string) *Client {
	return &Client{
		Token:   token,
		BaseURL: DefaultBaseURL,
		HTTP:    &http.Client{Timeout: defaultHTTPTimeout},
	}
}

// User is the Streamlabs TikTok user identity.
type User struct {
	Username    string `json:"username"`
	DisplayName string `json:"display_name,omitempty"`
	OpenID      string `json:"open_id,omitempty"`
	UnionID     string `json:"union_id,omitempty"`
	AvatarURL   string `json:"avatar_url,omitempty"`
}

// ApplicationStatus is the TikTok live application state reported by Streamlabs.
type ApplicationStatus struct {
	Status string `json:"status,omitempty"`
}

// Category is a TikTok live category. Synthetic marks the client-added "Other".
type Category struct {
	FullName   string `json:"full_name"`
	GameMaskID string `json:"game_mask_id"`
	Synthetic  bool   `json:"-"`
}

// Info is the TikTok link and eligibility information returned by Streamlabs.
type Info struct {
	Platform          string            `json:"platform,omitempty"`
	Reason            *int              `json:"reason,omitempty"`
	CanBeLive         *bool             `json:"can_be_live,omitempty"`
	User              User              `json:"user"`
	ApplicationStatus ApplicationStatus `json:"application_status"`
	Categories        []Category        `json:"categories,omitempty"`
}

// StartResult is the stream connection information returned by stream start.
type StartResult struct {
	ID          string `json:"id"`
	RTMP        string `json:"rtmp"`
	Key         string `json:"key"`
	BroadcastID string `json:"broadcast_id,omitempty"`
}

// Info fetches TikTok link, identity, eligibility, and categories.
func (c *Client) Info(ctx context.Context) (*Info, error) {
	status, body, aerr := c.do(ctx, http.MethodGet, "/slobs/tiktok/info", nil, nil, "")
	if aerr != nil {
		return nil, aerr
	}
	if status < 200 || status >= 300 {
		return nil, c.errorForStatus(status, body)
	}
	trimmed := bytes.TrimSpace(body)
	if len(trimmed) == 0 {
		return nil, apperr.New(apperr.CodeNoTikTokLink, "Streamlabs account is not linked to TikTok")
	}
	if bytes.Equal(trimmed, []byte("null")) {
		return nil, malformedResponseError()
	}
	var resp struct {
		Success *bool `json:"success"`
		Info
	}
	if err := json.Unmarshal(trimmed, &resp); err != nil {
		return nil, malformedResponseError()
	}
	if resp.Success != nil && !*resp.Success {
		parsed := parseUpstream(trimmed)
		msg := c.sanitizeMessage(parsed.message)
		if isEligibilityCode(parsed.code) {
			if msg == "" {
				msg = "TikTok live access is not authorized"
			}
			return nil, &apperr.Error{Code: apperr.CodeEligibilityDenied, Message: msg}
		}
		if msg == "" {
			msg = "Streamlabs account is not linked to TikTok"
		}
		return nil, apperr.New(apperr.CodeNoTikTokLink, msg)
	}
	return &resp.Info, nil
}

// Search searches TikTok categories. The query is truncated to 25 runes to
// preserve the Streamlabs Desktop wire behavior, and a synthetic "Other"
// category is always appended.
func (c *Client) Search(ctx context.Context, query string) ([]Category, error) {
	if strings.TrimSpace(query) == "" {
		return []Category{}, nil
	}
	if runes := []rune(query); len(runes) > maxSearchQueryRunes {
		query = string(runes[:maxSearchQueryRunes])
	}
	q := url.Values{}
	q.Set("category", query)
	status, body, aerr := c.do(ctx, http.MethodGet, "/slobs/tiktok/info", q, nil, "")
	if aerr != nil {
		return nil, aerr
	}
	if status < 200 || status >= 300 {
		return nil, c.errorForStatus(status, body)
	}
	trimmed := bytes.TrimSpace(body)
	if len(trimmed) == 0 {
		return nil, apperr.New(apperr.CodeUpstream, "Streamlabs response is missing categories")
	}
	var resp struct {
		Success    *bool           `json:"success"`
		Categories json.RawMessage `json:"categories"`
	}
	if err := json.Unmarshal(trimmed, &resp); err != nil {
		return nil, malformedResponseError()
	}
	if resp.Success != nil && !*resp.Success {
		return nil, c.errorForStatus(status, trimmed)
	}
	rawCategories := bytes.TrimSpace(resp.Categories)
	if len(rawCategories) == 0 || bytes.Equal(rawCategories, []byte("null")) {
		return nil, apperr.New(apperr.CodeUpstream, "Streamlabs response is missing categories")
	}
	var categories []Category
	if err := json.Unmarshal(rawCategories, &categories); err != nil {
		return nil, apperr.New(apperr.CodeUpstream, "Streamlabs response has invalid categories")
	}
	categories = append(categories, Category{FullName: "Other", Synthetic: true})
	return categories, nil
}

// Start begins a live stream using multipart form fields, matching the
// Streamlabs Desktop wire format.
func (c *Client) Start(ctx context.Context, title, categoryID, audienceType string) (*StartResult, error) {
	if audienceType == "" {
		audienceType = "0"
	}
	var buf bytes.Buffer
	mw := multipart.NewWriter(&buf)
	fields := []struct {
		name  string
		value string
	}{
		{"title", title},
		{"device_platform", "win32"},
		{"category", categoryID},
		{"audience_type", audienceType},
	}
	for _, field := range fields {
		part, err := mw.CreateFormField(field.name)
		if err != nil {
			return nil, apperr.New(apperr.CodeInternal, "failed to build multipart request")
		}
		if _, err := io.WriteString(part, field.value); err != nil {
			return nil, apperr.New(apperr.CodeInternal, "failed to build multipart request")
		}
	}
	contentType := mw.FormDataContentType()
	if err := mw.Close(); err != nil {
		return nil, apperr.New(apperr.CodeInternal, "failed to build multipart request")
	}
	status, body, aerr := c.do(ctx, http.MethodPost, "/slobs/tiktok/stream/start", nil, buf.Bytes(), contentType)
	if aerr != nil {
		return nil, aerr
	}
	if status < 200 || status >= 300 {
		return nil, c.errorForStatus(status, body)
	}
	trimmed := bytes.TrimSpace(body)
	if len(trimmed) == 0 {
		return nil, apperr.New(apperr.CodeUpstream, "incomplete stream start response")
	}
	var resp struct {
		Success *bool `json:"success"`
		StartResult
	}
	if err := json.Unmarshal(trimmed, &resp); err != nil {
		return nil, malformedResponseError()
	}
	if resp.Success != nil && !*resp.Success {
		return nil, c.errorForStatus(status, trimmed)
	}
	if resp.ID == "" || resp.RTMP == "" || resp.Key == "" {
		parsed := parseUpstream(trimmed)
		if (parsed.success == nil || !*parsed.success) && (parsed.code != "" || parsed.message != "") {
			return nil, c.errorForStatus(status, trimmed)
		}
		return nil, apperr.New(apperr.CodeUpstream, "incomplete stream start response")
	}
	result := resp.StartResult
	return &result, nil
}

// End ends the live stream with the given stream ID.
func (c *Client) End(ctx context.Context, streamID string) error {
	if strings.TrimSpace(streamID) == "" {
		return apperr.New(apperr.CodeUsage, "stream id is required")
	}
	path := "/slobs/tiktok/stream/" + url.PathEscape(streamID) + "/end"
	status, body, aerr := c.do(ctx, http.MethodPost, path, nil, nil, "")
	if aerr != nil {
		return aerr
	}
	if status < 200 || status >= 300 {
		return c.errorForStatus(status, body)
	}
	trimmed := bytes.TrimSpace(body)
	if len(trimmed) == 0 {
		return nil
	}
	var resp struct {
		Success *bool `json:"success"`
	}
	if err := json.Unmarshal(trimmed, &resp); err != nil {
		return malformedResponseError()
	}
	if resp.Success != nil {
		if !*resp.Success {
			return c.errorForStatus(status, trimmed)
		}
		return nil
	}
	if parsed := parseUpstream(trimmed); parsed.code != "" || parsed.message != "" {
		return c.errorForStatus(status, trimmed)
	}
	return nil
}

func (c *Client) do(ctx context.Context, method, path string, query url.Values, body []byte, contentType string) (int, []byte, *apperr.Error) {
	if c == nil {
		return 0, nil, apperr.New(apperr.CodeAuthRequired, "Streamlabs token is required")
	}
	token := strings.TrimSpace(c.Token)
	if token == "" {
		return 0, nil, apperr.New(apperr.CodeAuthRequired, "Streamlabs token is required")
	}
	base := strings.TrimRight(strings.TrimSpace(c.BaseURL), "/")
	if base == "" {
		base = DefaultBaseURL
	}
	endpoint := base + path
	if len(query) > 0 {
		endpoint += "?" + query.Encode()
	}
	var reader io.Reader
	if body != nil {
		reader = bytes.NewReader(body)
	}
	req, err := http.NewRequestWithContext(ctx, method, endpoint, reader)
	if err != nil {
		return 0, nil, apperr.New(apperr.CodeInternal, "failed to create Streamlabs request")
	}
	req.Header.Set("User-Agent", DesktopUserAgent)
	req.Header.Set("Authorization", "Bearer "+token)
	if contentType != "" {
		req.Header.Set("Content-Type", contentType)
	}
	hc := c.HTTP
	if hc == nil {
		hc = &http.Client{Timeout: defaultHTTPTimeout}
	}
	resp, err := hc.Do(req)
	if err != nil {
		return 0, nil, c.transportError(err)
	}
	defer resp.Body.Close()
	data, err := io.ReadAll(io.LimitReader(resp.Body, maxResponseBodyBytes+1))
	if err != nil {
		if errors.Is(err, context.Canceled) {
			return 0, nil, &apperr.Error{Code: apperr.CodeNetwork, Message: "Streamlabs request canceled", Cause: err}
		}
		if errors.Is(err, context.DeadlineExceeded) {
			return 0, nil, &apperr.Error{Code: apperr.CodeTimeout, Message: "Streamlabs request timed out", Retryable: true, Cause: err}
		}
		return 0, nil, &apperr.Error{Code: apperr.CodeNetwork, Message: "failed to read Streamlabs response", Retryable: true, Cause: err}
	}
	if len(data) > maxResponseBodyBytes {
		return 0, nil, apperr.New(apperr.CodeUpstream, "Streamlabs response is too large")
	}
	return resp.StatusCode, data, nil
}

func (c *Client) transportError(err error) *apperr.Error {
	switch {
	case errors.Is(err, context.Canceled):
		return &apperr.Error{Code: apperr.CodeNetwork, Message: "Streamlabs request canceled", Cause: err}
	case errors.Is(err, context.DeadlineExceeded):
		return &apperr.Error{Code: apperr.CodeTimeout, Message: "Streamlabs request timed out", Retryable: true, Cause: err}
	default:
		return &apperr.Error{
			Code:      apperr.CodeNetwork,
			Message:   c.sanitizeMessage("network error: " + err.Error()),
			Retryable: true,
			Cause:     err,
		}
	}
}

func malformedResponseError() *apperr.Error {
	return apperr.New(apperr.CodeUpstream, "invalid JSON response from Streamlabs")
}

type upstreamParse struct {
	success *bool
	code    string
	message string
}

func parseUpstream(body []byte) upstreamParse {
	var out upstreamParse
	var raw map[string]json.RawMessage
	if err := json.Unmarshal(body, &raw); err != nil {
		return out
	}
	if v, ok := raw["success"]; ok {
		var b bool
		if err := json.Unmarshal(v, &b); err == nil {
			out.success = &b
		}
	}
	out.message = firstJSONString(raw["message"], raw["error_description"], raw["detail"])
	if v, ok := raw["error"]; ok && len(v) > 0 && !bytes.Equal(bytes.TrimSpace(v), []byte("null")) {
		var s string
		if err := json.Unmarshal(v, &s); err == nil {
			s = strings.TrimSpace(s)
			if s != "" {
				if out.code == "" {
					out.code = s
				}
				if out.message == "" && !isSpecialErrorCode(s) {
					out.message = s
				}
			}
		} else {
			var obj map[string]any
			if err := json.Unmarshal(v, &obj); err == nil {
				if out.code == "" {
					out.code = mapString(obj, "code", "error", "type")
				}
				if out.message == "" {
					out.message = mapString(obj, "message", "description", "detail", "error_description")
				}
			}
		}
	}
	if out.code == "" {
		out.code = firstJSONString(raw["code"], raw["error_code"])
	}
	if !isSpecialErrorCode(out.code) && isSpecialErrorCode(out.message) {
		out.code = out.message
		out.message = ""
	}
	return out
}

func firstJSONString(values ...json.RawMessage) string {
	for _, v := range values {
		if len(v) == 0 {
			continue
		}
		var s string
		if json.Unmarshal(v, &s) == nil {
			if s = strings.TrimSpace(s); s != "" {
				return s
			}
		}
	}
	return ""
}

func mapString(m map[string]any, keys ...string) string {
	for _, key := range keys {
		if v, ok := m[key]; ok {
			if s, ok := v.(string); ok {
				if s = strings.TrimSpace(s); s != "" {
					return s
				}
			}
		}
	}
	return ""
}

func normalizeCode(code string) string {
	return strings.ToLower(strings.TrimSpace(code))
}

func isAlreadyLiveCode(code string) bool {
	return normalizeCode(code) == "user_already_live"
}

func isEligibilityCode(code string) bool {
	switch normalizeCode(code) {
	case "user_has_no_live_auth", "scope_not_authorized", "scope_permission_missed":
		return true
	}
	return false
}

func isNotFoundCode(code string) bool {
	switch normalizeCode(code) {
	case "stream_not_found", "not_found":
		return true
	}
	return false
}

func isSpecialErrorCode(code string) bool {
	return isAlreadyLiveCode(code) || isEligibilityCode(code) || isNotFoundCode(code)
}

func (c *Client) errorForStatus(status int, body []byte) *apperr.Error {
	parsed := parseUpstream(body)
	msg := c.sanitizeMessage(parsed.message)
	if isAlreadyLiveCode(parsed.code) {
		if msg == "" {
			msg = "a stream is already live"
		}
		return &apperr.Error{Code: apperr.CodeAlreadyLive, Message: msg}
	}
	if isEligibilityCode(parsed.code) {
		if msg == "" {
			msg = "TikTok live access is not authorized"
		}
		return &apperr.Error{Code: apperr.CodeEligibilityDenied, Message: msg}
	}
	if isNotFoundCode(parsed.code) || status == http.StatusNotFound {
		if msg == "" {
			msg = "Streamlabs resource not found"
		}
		return &apperr.Error{Code: apperr.CodeNotFound, Message: msg}
	}
	switch status {
	case http.StatusUnauthorized, http.StatusForbidden:
		if msg == "" {
			msg = "Streamlabs token is invalid or expired"
		}
		return &apperr.Error{Code: apperr.CodeInvalidToken, Message: msg}
	case http.StatusTooManyRequests:
		if msg == "" {
			msg = "Streamlabs rate limit exceeded"
		}
		return &apperr.Error{Code: apperr.CodeRateLimited, Message: msg, Retryable: true}
	}
	if msg == "" {
		msg = "Streamlabs request failed"
	}
	return &apperr.Error{Code: apperr.CodeUpstream, Message: msg}
}

func (c *Client) sanitizeMessage(msg string) string {
	msg = strings.TrimSpace(msg)
	if c != nil {
		raw := c.Token
		if trimmed := strings.TrimSpace(raw); trimmed != "" && trimmed != raw {
			msg = redactTokenFold(msg, trimmed)
		}
		if raw != "" {
			msg = redactTokenFold(msg, raw)
		}
	}
	if utf8.RuneCountInString(msg) > maxErrorMessageRunes {
		msg = string([]rune(msg)[:maxErrorMessageRunes])
	}
	return msg
}

const minRedactedTokenRunes = 4

func redactTokenFold(msg, token string) string {
	if utf8.RuneCountInString(token) < minRedactedTokenRunes {
		return msg
	}
	re, err := regexp.Compile("(?i)" + regexp.QuoteMeta(token))
	if err != nil {
		return msg
	}
	return re.ReplaceAllString(msg, "[redacted]")
}
