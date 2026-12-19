// Package update compares application versions and checks GitHub for the
// latest release.
package update

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"strings"
	"time"

	"github.com/jveko/streamlabs-tiktok-stream-key-generator/internal/apperr"
)

const (
	defaultRepo      = "jveko/streamlabs-tiktok-stream-key-generator"
	defaultBaseURL   = "https://api.github.com"
	defaultTimeout   = 10 * time.Second
	maxResponseBytes = 1 << 20
)

// Release describes the result of an update check.
type Release struct {
	Current         string `json:"current"`
	Latest          string `json:"latest"`
	UpdateAvailable bool   `json:"updateAvailable"`
	URL             string `json:"url,omitempty"`
	Notes           string `json:"notes,omitempty"`
}

// Checker queries the GitHub latest-release endpoint. Zero values fall back
// to the default repository, base URL, and an HTTP client with a 10s timeout.
type Checker struct {
	Repo    string
	HTTP    *http.Client
	BaseURL string
}

// DefaultChecker returns a Checker for the project's GitHub repository.
func DefaultChecker() *Checker {
	return &Checker{Repo: defaultRepo}
}

// CheckLatest checks for a newer release than current using DefaultChecker.
func CheckLatest(ctx context.Context, current string) (*Release, error) {
	return DefaultChecker().Check(ctx, current)
}

type parsedVersion struct {
	core   []string
	pre    []string
	hasPre bool
}

func parseVersion(s string) (parsedVersion, bool) {
	s = strings.TrimSpace(s)
	s = strings.TrimPrefix(s, "v")
	if i := strings.IndexByte(s, '+'); i >= 0 {
		s = s[:i]
	}
	corePart := s
	prePart := ""
	hasPre := false
	if i := strings.IndexByte(s, '-'); i >= 0 {
		corePart = s[:i]
		prePart = s[i+1:]
		hasPre = true
	}
	if corePart == "" {
		return parsedVersion{}, false
	}
	fields := strings.Split(corePart, ".")
	for _, f := range fields {
		if f == "" || !allDigits(f) {
			return parsedVersion{}, false
		}
	}
	var pre []string
	if hasPre {
		if prePart == "" {
			return parsedVersion{}, false
		}
		pre = strings.Split(prePart, ".")
		for _, id := range pre {
			if id == "" {
				return parsedVersion{}, false
			}
		}
	}
	return parsedVersion{core: fields, pre: pre, hasPre: hasPre}, true
}

func allDigits(s string) bool {
	for i := range s {
		if s[i] < '0' || s[i] > '9' {
			return false
		}
	}
	return len(s) > 0
}

func trimLeadingZeros(s string) string {
	t := strings.TrimLeft(s, "0")
	if t == "" {
		return "0"
	}
	return t
}

func compareNumeric(a, b string) int {
	a = trimLeadingZeros(a)
	b = trimLeadingZeros(b)
	if len(a) != len(b) {
		if len(a) < len(b) {
			return -1
		}
		return 1
	}
	return strings.Compare(a, b)
}

// Compare compares two semver-style versions. Leading "v" and build metadata
// are ignored, core fields are compared numerically with missing fields
// treated as zero, and prereleases sort before the corresponding release.
// Prerelease identifiers are compared numerically when both are numeric and
// lexically otherwise. Invalid versions fall back to lexical comparison.
func Compare(a, b string) int {
	va, okA := parseVersion(a)
	vb, okB := parseVersion(b)
	if !okA || !okB {
		return strings.Compare(strings.TrimSpace(a), strings.TrimSpace(b))
	}

	n := len(va.core)
	if len(vb.core) > n {
		n = len(vb.core)
	}
	for i := range n {
		x, y := "0", "0"
		if i < len(va.core) {
			x = va.core[i]
		}
		if i < len(vb.core) {
			y = vb.core[i]
		}
		if c := compareNumeric(x, y); c != 0 {
			return c
		}
	}

	if va.hasPre != vb.hasPre {
		if va.hasPre {
			return -1
		}
		return 1
	}
	if !va.hasPre {
		return 0
	}

	n = len(va.pre)
	if len(vb.pre) < n {
		n = len(vb.pre)
	}
	for i := range n {
		x, y := va.pre[i], vb.pre[i]
		xNum, yNum := allDigits(x), allDigits(y)
		switch {
		case xNum && yNum:
			if c := compareNumeric(x, y); c != 0 {
				return c
			}
		case xNum != yNum:
			// Semver: numeric identifiers have lower precedence than
			// non-numeric identifiers.
			if xNum {
				return -1
			}
			return 1
		default:
			if c := strings.Compare(x, y); c != 0 {
				return c
			}
		}
	}
	switch {
	case len(va.pre) < len(vb.pre):
		return -1
	case len(va.pre) > len(vb.pre):
		return 1
	default:
		return 0
	}
}

type githubRelease struct {
	TagName string `json:"tag_name"`
	HTMLURL string `json:"html_url"`
	Body    string `json:"body"`
}

// Check fetches the latest GitHub release for the configured repository and
// compares it with current.
func (c *Checker) Check(ctx context.Context, current string) (*Release, error) {
	if c == nil {
		c = DefaultChecker()
	}
	repo := strings.TrimSpace(c.Repo)
	if repo == "" {
		repo = defaultRepo
	}
	baseURL := strings.TrimSpace(c.BaseURL)
	if baseURL == "" {
		baseURL = defaultBaseURL
	}
	baseURL = strings.TrimRight(baseURL, "/")

	endpoint := baseURL + "/repos/" + repo + "/releases/latest"
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, endpoint, nil)
	if err != nil {
		return nil, apperr.New(apperr.CodeInternal, "invalid update check URL")
	}
	req.Header.Set("Accept", "application/vnd.github+json")
	req.Header.Set("User-Agent", "sltk/"+current)

	client := c.HTTP
	if client == nil {
		client = &http.Client{Timeout: defaultTimeout}
	}
	resp, err := client.Do(req)
	if err != nil {
		return nil, &apperr.Error{
			Code:      apperr.CodeNetwork,
			Message:   "failed to check for updates: " + err.Error(),
			Retryable: true,
		}
	}
	defer resp.Body.Close()

	body, err := io.ReadAll(io.LimitReader(resp.Body, maxResponseBytes+1))
	if err != nil {
		return nil, &apperr.Error{
			Code:      apperr.CodeNetwork,
			Message:   "failed to read update response",
			Retryable: true,
		}
	}
	if len(body) > maxResponseBytes {
		return nil, apperr.New(apperr.CodeUpstream, "release response too large")
	}

	if resp.StatusCode != http.StatusOK {
		return nil, statusError(resp, body)
	}

	var payload githubRelease
	if err := json.Unmarshal(body, &payload); err != nil {
		return nil, apperr.New(apperr.CodeUpstream, "invalid release response from GitHub")
	}
	latest := strings.TrimPrefix(strings.TrimSpace(payload.TagName), "v")
	if latest == "" {
		return nil, apperr.New(apperr.CodeUpstream, "empty release tag in GitHub response")
	}
	return &Release{
		Current:         current,
		Latest:          latest,
		UpdateAvailable: Compare(latest, current) > 0,
		URL:             payload.HTMLURL,
		Notes:           payload.Body,
	}, nil
}

func statusError(resp *http.Response, body []byte) *apperr.Error {
	if resp.StatusCode == http.StatusTooManyRequests {
		return rateLimitError()
	}
	if resp.StatusCode == http.StatusForbidden && isRateLimited(resp, body) {
		return rateLimitError()
	}
	if resp.StatusCode == http.StatusNotFound {
		return apperr.New(apperr.CodeUpstream, "no release found")
	}
	return apperr.New(apperr.CodeUpstream, fmt.Sprintf("github release check failed with HTTP %d", resp.StatusCode))
}

func rateLimitError() *apperr.Error {
	return &apperr.Error{
		Code:      apperr.CodeRateLimited,
		Message:   "github rate limit exceeded while checking for updates",
		Retryable: true,
	}
}

func isRateLimited(resp *http.Response, body []byte) bool {
	if strings.TrimSpace(resp.Header.Get("X-RateLimit-Remaining")) == "0" {
		return true
	}
	if resp.Header.Get("Retry-After") != "" {
		return true
	}
	lower := strings.ToLower(string(body))
	return strings.Contains(lower, "rate limit")
}
