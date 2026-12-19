// Package core implements the shared use cases used by the CLI and GUI:
// account resolution and management, category lookup, stream start/preview/stop,
// local token import, and account deletion.
package core

import (
	"context"
	"errors"
	"os"
	"strings"
	"time"

	"github.com/jveko/streamlabs-tiktok-stream-key-generator/internal/apperr"
	"github.com/jveko/streamlabs-tiktok-stream-key-generator/internal/localtoken"
	"github.com/jveko/streamlabs-tiktok-stream-key-generator/internal/store"
	"github.com/jveko/streamlabs-tiktok-stream-key-generator/internal/streamlabs"
)

// API is the subset of the Streamlabs client used by the core service.
type API interface {
	Info(ctx context.Context) (*streamlabs.Info, error)
	Search(ctx context.Context, query string) ([]streamlabs.Category, error)
	Start(ctx context.Context, title, categoryID, audienceType string) (*streamlabs.StartResult, error)
	End(ctx context.Context, streamID string) error
}

// Service holds the store and injectable dependencies for core use cases.
type Service struct {
	Store      *store.Store
	NewAPI     func(token string) API
	Now        func() time.Time
	ScanTokens func(patterns []string) ([]string, localtoken.Stats, error)
}

// New returns a Service backed by st with default dependencies.
func New(st *store.Store) *Service {
	return &Service{Store: st}
}

// AddOptions controls account creation or update from a token.
type AddOptions struct {
	Label            string
	Source           string
	PlatformID       string
	PlatformUsername string
	MakeActive       bool
}

// AddedAccount is the result of storing a token-backed account.
type AddedAccount struct {
	Account      store.Account    `json:"account"`
	Created      bool             `json:"created"`
	TokenBackend string           `json:"tokenBackend"`
	Warnings     []apperr.Warning `json:"warnings"`
}

// StartRequest overrides per-account stream defaults.
type StartRequest struct {
	Title      string
	Category   string
	CategoryID string
	Mature     bool
	MatureSet  bool
	Force      bool
}

// StartPlan is the resolved stream configuration before calling Start.
type StartPlan struct {
	AccountID         string `json:"accountId"`
	Username          string `json:"username"`
	Title             string `json:"title"`
	CategoryName      string `json:"categoryName"`
	CategoryID        string `json:"categoryId"`
	AudienceType      string `json:"audienceType"`
	Mature            bool   `json:"mature"`
	ApplicationStatus string `json:"applicationStatus,omitempty"`
	AlreadyLive       bool   `json:"alreadyLive"`
}

// StartOutcome is the result of starting (or reusing) a stream.
type StartOutcome struct {
	Account     store.Account
	Plan        StartPlan
	AlreadyLive bool
	Warnings    []apperr.Warning
}

// StopOutcome is the result of ending one stream.
type StopOutcome struct {
	AccountID      string `json:"accountId"`
	StreamID       string `json:"streamId"`
	Changed        bool   `json:"changed"`
	AlreadyStopped bool   `json:"alreadyStopped"`
}

// ImportOptions controls local token scanning and import.
type ImportOptions struct {
	Patterns []string
	Use      bool
}

// ImportFailure records one token candidate that could not be imported.
type ImportFailure struct {
	Code    apperr.Code `json:"code"`
	Message string      `json:"message"`
	Hint    string      `json:"hint,omitempty"`
}

// ImportResult summarizes a local token import.
type ImportResult struct {
	FilesScanned int             `json:"filesScanned"`
	Candidates   int             `json:"candidates"`
	Added        []AddedAccount  `json:"added"`
	Invalid      []ImportFailure `json:"invalid"`
}

func (s *Service) apiFor(token string) API {
	if s.NewAPI != nil {
		return s.NewAPI(token)
	}
	return streamlabs.New(token)
}

func (s *Service) nowString() string {
	now := time.Now
	if s.Now != nil {
		now = s.Now
	}
	return now().UTC().Format(time.RFC3339)
}

func isNotFound(err error) bool {
	var ae *apperr.Error
	return errors.As(err, &ae) && ae.Code == apperr.CodeNotFound
}

func firstNonEmpty(values ...string) string {
	for _, v := range values {
		if v != "" {
			return v
		}
	}
	return ""
}

func eligibilityFromInfo(info *streamlabs.Info, checkedAt string) store.Eligibility {
	e := store.Eligibility{
		ApplicationStatus: info.ApplicationStatus.Status,
		CheckedAt:         checkedAt,
	}
	if info.CanBeLive != nil {
		e.CanBeLive = new(*info.CanBeLive)
	}
	if info.Reason != nil {
		e.Reason = new(*info.Reason)
	}
	return e
}

// ResolveAccount selects an account by explicit selector, environment,
// active-account state, or sole-account fallback.
func (s *Service) ResolveAccount(selector string) (*store.Account, error) {
	selector = strings.TrimSpace(selector)
	if selector == "" {
		selector = strings.TrimSpace(os.Getenv("SLOBS_TIKTOK_ACCOUNT"))
	}
	if selector != "" {
		accounts, err := s.Store.ListAccounts()
		if err != nil {
			return nil, err
		}
		for i := range accounts {
			if accounts[i].ID == selector {
				return &accounts[i], nil
			}
		}
		for i := range accounts {
			if accounts[i].Label != "" && strings.EqualFold(accounts[i].Label, selector) {
				return &accounts[i], nil
			}
		}
		for i := range accounts {
			if accounts[i].Identity.Username != "" && strings.EqualFold(accounts[i].Identity.Username, selector) {
				return &accounts[i], nil
			}
		}
		e := apperr.New(apperr.CodeNotFound, "account "+selector+" not found")
		e.Hint = "run sltk accounts list to see available accounts"
		return nil, e
	}

	activeID, err := s.Store.ActiveAccount()
	if err != nil {
		return nil, err
	}
	if activeID != "" {
		acct, err := s.Store.GetAccount(activeID)
		if err == nil {
			return acct, nil
		}
		if !isNotFound(err) {
			return nil, err
		}
	}

	accounts, err := s.Store.ListAccounts()
	if err != nil {
		return nil, err
	}
	switch len(accounts) {
	case 0:
		e := apperr.New(apperr.CodeAuthRequired, "no accounts configured")
		e.Hint = "run sltk auth login to add an account"
		return nil, e
	case 1:
		return &accounts[0], nil
	default:
		candidates := make([]string, len(accounts))
		for i := range accounts {
			candidates[i] = accounts[i].ID
		}
		e := apperr.New(apperr.CodeStateConflict, "multiple accounts configured; choose one")
		e.Hint = "pass --account or run sltk accounts use"
		e.Details = map[string]any{"candidates": candidates}
		return nil, e
	}
}

// AddAccount validates a token with Streamlabs and creates or updates the
// matching account without ever exposing the token in its result.
func (s *Service) AddAccount(ctx context.Context, token string, opts AddOptions) (*AddedAccount, error) {
	token = strings.TrimSpace(token)
	if token == "" {
		return nil, apperr.New(apperr.CodeAuthRequired, "token is required")
	}
	api := s.apiFor(token)
	info, err := api.Info(ctx)
	if err != nil {
		return nil, err
	}
	if info == nil {
		return nil, apperr.New(apperr.CodeUpstream, "missing account info from Streamlabs")
	}

	now := s.nowString()
	username := info.User.Username
	if username == "" {
		username = opts.PlatformUsername
	}
	id := store.MakeAccountID(opts.PlatformID, username, info.User.OpenID, token)

	existing, err := s.Store.GetAccount(id)
	if err != nil {
		if !isNotFound(err) {
			return nil, err
		}
		existing = nil
	}
	if existing == nil && username != "" {
		accounts, err := s.Store.ListAccounts()
		if err != nil {
			return nil, err
		}
		for i := range accounts {
			if accounts[i].Identity.Username != "" && strings.EqualFold(accounts[i].Identity.Username, username) {
				acct := accounts[i]
				existing = &acct
				break
			}
		}
	}

	created := existing == nil
	var acct store.Account
	if created {
		acct = store.Account{
			SchemaVersion: 1,
			ID:            id,
			Label:         opts.Label,
			CreatedAt:     now,
			UpdatedAt:     now,
		}
	} else {
		acct = *existing
		if opts.Label != "" {
			acct.Label = opts.Label
		}
	}

	if opts.PlatformID != "" {
		acct.Identity.PlatformID = opts.PlatformID
	}
	if username != "" {
		acct.Identity.Username = username
	}
	if info.User.DisplayName != "" {
		acct.Identity.DisplayName = info.User.DisplayName
	}
	if info.User.OpenID != "" {
		acct.Identity.OpenID = info.User.OpenID
	}
	if created {
		if opts.Source != "" {
			acct.Identity.Source = opts.Source
		} else {
			acct.Identity.Source = "token"
		}
	} else if opts.Source != "" {
		acct.Identity.Source = opts.Source
	}
	acct.Identity.VerifiedAt = now
	acct.Eligibility = eligibilityFromInfo(info, now)
	acct.UpdatedAt = now

	backend, err := s.Store.SetToken(acct.ID, token)
	if err != nil {
		return nil, err
	}

	warnings := make([]apperr.Warning, 0, 2)
	if backend == "file" {
		warnings = append(warnings, apperr.Warning{
			Code:    "file_token_store",
			Message: "token stored in a fallback file because the system keyring is unavailable",
		})
	}
	if info.CanBeLive != nil && !*info.CanBeLive {
		warnings = append(warnings, apperr.Warning{
			Code:    "not_eligible",
			Message: "account is not eligible to go live on TikTok",
		})
	}

	if err := s.Store.SaveAccount(&acct); err != nil {
		return nil, err
	}

	active, err := s.Store.ActiveAccount()
	if err != nil {
		return nil, err
	}
	if opts.MakeActive || active == "" {
		if err := s.Store.SetActiveAccount(acct.ID); err != nil {
			return nil, err
		}
	}

	return &AddedAccount{
		Account:      acct,
		Created:      created,
		TokenBackend: backend,
		Warnings:     warnings,
	}, nil
}

// RefreshAccount reloads identity and eligibility for an existing account.
func (s *Service) RefreshAccount(ctx context.Context, id string) (*store.Account, error) {
	account, err := s.Store.GetAccount(id)
	if err != nil {
		return nil, err
	}
	token, err := s.Store.Token(id)
	if err != nil {
		return nil, err
	}
	api := s.apiFor(token)
	info, err := api.Info(ctx)
	if err != nil {
		return nil, err
	}
	if info == nil {
		return nil, apperr.New(apperr.CodeUpstream, "missing account info from Streamlabs")
	}

	now := s.nowString()
	eligibility := eligibilityFromInfo(info, now)
	updated, err := s.Store.UpdateAccount(account.ID, func(a *store.Account) error {
		if info.User.Username != "" {
			a.Identity.Username = info.User.Username
		}
		if info.User.DisplayName != "" {
			a.Identity.DisplayName = info.User.DisplayName
		}
		if info.User.OpenID != "" {
			a.Identity.OpenID = info.User.OpenID
		}
		a.Eligibility = eligibility
		return nil
	})
	if err != nil {
		return nil, err
	}
	return updated, nil
}

// SearchCategories searches categories using the account's token.
func (s *Service) SearchCategories(ctx context.Context, accountID, query string) ([]streamlabs.Category, error) {
	if _, err := s.Store.GetAccount(accountID); err != nil {
		return nil, err
	}
	token, err := s.Store.Token(accountID)
	if err != nil {
		return nil, err
	}
	categories, err := s.apiFor(token).Search(ctx, query)
	if err != nil {
		return nil, err
	}
	if categories == nil {
		categories = []streamlabs.Category{}
	}
	return categories, nil
}

func findCategory(ctx context.Context, api API, query string) (*streamlabs.Category, error) {
	categories, err := api.Search(ctx, query)
	if err != nil {
		return nil, err
	}
	for i := range categories {
		if categories[i].FullName == query {
			c := categories[i]
			return &c, nil
		}
	}
	suggestions := make([]string, 0, 8)
	for i := range categories {
		if categories[i].FullName == "" {
			continue
		}
		suggestions = append(suggestions, categories[i].FullName)
		if len(suggestions) == 8 {
			break
		}
	}
	e := apperr.New(apperr.CodeNotFound, "category not found: "+query)
	e.Hint = "choose a suggestion or pass --category-id"
	e.Details = map[string]any{"suggestions": suggestions}
	return nil, e
}

// ResolveCategory resolves an exact category name via search.
func (s *Service) ResolveCategory(ctx context.Context, accountID, query string) (*streamlabs.Category, error) {
	query = strings.TrimSpace(query)
	if query == "" {
		return nil, apperr.New(apperr.CodeUsage, "category query is required")
	}
	if _, err := s.Store.GetAccount(accountID); err != nil {
		return nil, err
	}
	token, err := s.Store.Token(accountID)
	if err != nil {
		return nil, err
	}
	return findCategory(ctx, s.apiFor(token), query)
}

type startResolution struct {
	plan        StartPlan
	info        *streamlabs.Info
	eligibility store.Eligibility
}

func (s *Service) resolveStart(ctx context.Context, account *store.Account, api API, req StartRequest, now string) (*startResolution, error) {
	title := strings.TrimSpace(req.Title)
	if title == "" {
		title = strings.TrimSpace(account.Defaults.Title)
	}
	if title == "" {
		e := apperr.New(apperr.CodeUsage, "title is required")
		e.Hint = "pass --title or config set title"
		return nil, e
	}

	defaults := account.Defaults
	catID := strings.TrimSpace(req.CategoryID)
	catName := strings.TrimSpace(req.Category)
	switch {
	case catID != "":
		if catName == "" && catID == defaults.CategoryID {
			catName = defaults.Category
		}
	case catName != "":
		cat, err := findCategory(ctx, api, catName)
		if err != nil {
			return nil, err
		}
		catID = cat.GameMaskID
		catName = cat.FullName
	case defaults.CategoryID != "":
		catID = defaults.CategoryID
		catName = defaults.Category
	default:
		query := strings.TrimSpace(defaults.Category)
		if query == "" {
			e := apperr.New(apperr.CodeUsage, "category is required")
			e.Hint = "pass --category or config set category"
			return nil, e
		}
		cat, err := findCategory(ctx, api, query)
		if err != nil {
			return nil, err
		}
		catID = cat.GameMaskID
		catName = cat.FullName
	}
	if catID == "" && catName != "Other" {
		e := apperr.New(apperr.CodeUsage, "category has no id: "+catName)
		e.Hint = "choose another category or pass --category-id"
		return nil, e
	}

	audience := "0"
	if req.MatureSet {
		if req.Mature {
			audience = "1"
		} else {
			audience = "0"
		}
	} else if account.Defaults.AudienceType != "" {
		audience = account.Defaults.AudienceType
	}

	info, err := api.Info(ctx)
	if err != nil {
		return nil, err
	}
	if info == nil {
		return nil, apperr.New(apperr.CodeUpstream, "missing account info from Streamlabs")
	}
	if info.CanBeLive != nil && !*info.CanBeLive {
		e := apperr.New(apperr.CodeEligibilityDenied, "account is not eligible to go live on TikTok")
		e.Hint = "check your TikTok LIVE access in Streamlabs"
		e.Details = map[string]any{
			"canBeLive":         false,
			"applicationStatus": info.ApplicationStatus.Status,
		}
		return nil, e
	}

	plan := StartPlan{
		AccountID:         account.ID,
		Username:          firstNonEmpty(info.User.Username, account.Identity.Username),
		Title:             title,
		CategoryName:      catName,
		CategoryID:        catID,
		AudienceType:      audience,
		Mature:            audience == "1",
		ApplicationStatus: info.ApplicationStatus.Status,
		AlreadyLive:       account.Live != nil,
	}
	return &startResolution{
		plan:        plan,
		info:        info,
		eligibility: eligibilityFromInfo(info, now),
	}, nil
}

// PreviewStart resolves the start plan, checks eligibility, and refreshes the
// stored eligibility without starting a stream.
func (s *Service) PreviewStart(ctx context.Context, accountID string, req StartRequest) (*StartPlan, error) {
	account, err := s.Store.GetAccount(accountID)
	if err != nil {
		return nil, err
	}
	token, err := s.Store.Token(accountID)
	if err != nil {
		return nil, err
	}
	now := s.nowString()
	resolved, err := s.resolveStart(ctx, account, s.apiFor(token), req, now)
	if err != nil {
		return nil, err
	}
	updated, err := s.Store.UpdateAccount(accountID, func(a *store.Account) error {
		if resolved.info.User.Username != "" {
			a.Identity.Username = resolved.info.User.Username
		}
		a.Eligibility = resolved.eligibility
		return nil
	})
	if err != nil {
		return nil, err
	}
	plan := resolved.plan
	plan.AccountID = updated.ID
	plan.Username = updated.Identity.Username
	return &plan, nil
}

func planFromLive(account *store.Account) StartPlan {
	live := account.Live
	audience := live.AudienceType
	if audience == "" {
		audience = "0"
	}
	return StartPlan{
		AccountID:         account.ID,
		Username:          account.Identity.Username,
		Title:             live.Title,
		CategoryName:      live.Category,
		CategoryID:        live.CategoryID,
		AudienceType:      audience,
		Mature:            audience == "1",
		ApplicationStatus: account.Eligibility.ApplicationStatus,
		AlreadyLive:       true,
	}
}

// StartStream starts a stream or reports an already-live account without a
// network call unless Force is set. Live state is persisted before returning.
func (s *Service) StartStream(ctx context.Context, accountID string, req StartRequest) (*StartOutcome, error) {
	account, err := s.Store.GetAccount(accountID)
	if err != nil {
		return nil, err
	}
	if account.Live != nil && !req.Force {
		return &StartOutcome{
			Account:     *account,
			Plan:        planFromLive(account),
			AlreadyLive: true,
			Warnings:    []apperr.Warning{},
		}, nil
	}

	token, err := s.Store.Token(accountID)
	if err != nil {
		return nil, err
	}
	now := s.nowString()
	api := s.apiFor(token)
	resolved, err := s.resolveStart(ctx, account, api, req, now)
	if err != nil {
		return nil, err
	}
	result, err := api.Start(ctx, resolved.plan.Title, resolved.plan.CategoryID, resolved.plan.AudienceType)
	if err != nil {
		return nil, err
	}
	if result == nil {
		return nil, apperr.New(apperr.CodeUpstream, "incomplete stream start response")
	}

	updated, err := s.Store.UpdateAccount(accountID, func(a *store.Account) error {
		if resolved.info.User.Username != "" {
			a.Identity.Username = resolved.info.User.Username
		}
		a.Eligibility = resolved.eligibility
		a.Live = &store.LiveState{
			StreamID:     result.ID,
			RTMP:         result.RTMP,
			Key:          result.Key,
			Title:        resolved.plan.Title,
			Category:     resolved.plan.CategoryName,
			CategoryID:   resolved.plan.CategoryID,
			AudienceType: resolved.plan.AudienceType,
			StartedAt:    now,
		}
		return nil
	})
	if err != nil {
		e := apperr.New(apperr.CodeInternal, "stream started but live state could not be saved")
		e.Hint = "stop the stream using the stream id or clear the stale live state"
		e.Details = map[string]any{
			"streamId":  result.ID,
			"rtmpUrl":   result.RTMP,
			"streamKey": result.Key,
		}
		return nil, e
	}

	plan := resolved.plan
	plan.AccountID = updated.ID
	plan.Username = updated.Identity.Username
	return &StartOutcome{
		Account:     *updated,
		Plan:        plan,
		AlreadyLive: false,
		Warnings:    []apperr.Warning{},
	}, nil
}

// StopStream ends a stream by explicit ID or the account's persisted live
// stream ID, clearing persisted live state only after the API succeeds.
func (s *Service) StopStream(ctx context.Context, accountID, streamID string) (*StopOutcome, error) {
	account, err := s.Store.GetAccount(accountID)
	if err != nil {
		return nil, err
	}
	target := strings.TrimSpace(streamID)
	if target == "" && account.Live != nil {
		target = account.Live.StreamID
	}
	if target == "" {
		return &StopOutcome{
			AccountID:      account.ID,
			StreamID:       "",
			Changed:        false,
			AlreadyStopped: true,
		}, nil
	}
	token, err := s.Store.Token(accountID)
	if err != nil {
		return nil, err
	}
	if err := s.apiFor(token).End(ctx, target); err != nil {
		var ae *apperr.Error
		if errors.As(err, &ae) && ae.Code == apperr.CodeNotFound {
			changed := false
			if account.Live != nil && account.Live.StreamID == target {
				if _, clearErr := s.Store.UpdateAccount(accountID, func(a *store.Account) error {
					a.Live = nil
					return nil
				}); clearErr != nil {
					return nil, clearErr
				}
				changed = true
			}
			return &StopOutcome{
				AccountID:      account.ID,
				StreamID:       target,
				Changed:        changed,
				AlreadyStopped: true,
			}, nil
		}
		return nil, err
	}
	if account.Live != nil && account.Live.StreamID == target {
		if _, err := s.Store.UpdateAccount(accountID, func(a *store.Account) error {
			a.Live = nil
			return nil
		}); err != nil {
			return nil, err
		}
	}
	return &StopOutcome{
		AccountID:      account.ID,
		StreamID:       target,
		Changed:        true,
		AlreadyStopped: false,
	}, nil
}

// StopAllStale stops every account with persisted live state, collecting
// successful outcomes and returning the first error encountered.
func (s *Service) StopAllStale(ctx context.Context) ([]StopOutcome, error) {
	accounts, err := s.Store.ListAccounts()
	if err != nil {
		return nil, err
	}
	outcomes := make([]StopOutcome, 0)
	var firstErr error
	for i := range accounts {
		if accounts[i].Live == nil {
			continue
		}
		out, err := s.StopStream(ctx, accounts[i].ID, "")
		if err != nil {
			if firstErr == nil {
				firstErr = err
			}
			continue
		}
		if out != nil {
			outcomes = append(outcomes, *out)
		}
	}
	return outcomes, firstErr
}

func mapScanError(err error) error {
	var ae *apperr.Error
	if errors.As(err, &ae) {
		return ae
	}
	return apperr.New(apperr.CodeInternal, "local token scan failed")
}

// ImportLocal scans Streamlabs Desktop token files and adds each candidate.
func (s *Service) ImportLocal(ctx context.Context, opts ImportOptions) (*ImportResult, error) {
	patterns := opts.Patterns
	if len(patterns) == 0 {
		var err error
		patterns, err = localtoken.DefaultPatterns()
		if err != nil {
			return nil, mapScanError(err)
		}
	}
	scan := s.ScanTokens
	if scan == nil {
		scan = localtoken.Scan
	}
	tokens, stats, err := scan(patterns)
	if err != nil {
		return nil, mapScanError(err)
	}

	result := &ImportResult{
		FilesScanned: stats.FilesScanned,
		Candidates:   len(tokens),
		Added:        make([]AddedAccount, 0, len(tokens)),
		Invalid:      []ImportFailure{},
	}
	for _, token := range tokens {
		added, err := s.AddAccount(ctx, token, AddOptions{Source: "desktop_scan"})
		if err != nil {
			failure := ImportFailure{
				Code:    apperr.CodeInternal,
				Message: err.Error(),
			}
			var ae *apperr.Error
			if errors.As(err, &ae) {
				failure = ImportFailure{
					Code:    ae.Code,
					Message: ae.Message,
					Hint:    ae.Hint,
				}
			}
			result.Invalid = append(result.Invalid, failure)
			continue
		}
		result.Added = append(result.Added, *added)
	}
	if opts.Use && len(result.Added) > 0 {
		if err := s.Store.SetActiveAccount(result.Added[0].Account.ID); err != nil {
			return nil, err
		}
	}
	return result, nil
}

// DeleteAccount removes an account unless it has live state and force is false.
func (s *Service) DeleteAccount(id string, force bool) error {
	account, err := s.Store.GetAccount(id)
	if err != nil {
		return err
	}
	if account.Live != nil && !force {
		e := apperr.New(apperr.CodeStateConflict, "account has an active stream")
		e.Hint = "stop the stream first or pass --force"
		return e
	}
	return s.Store.DeleteAccount(account.ID)
}
