package main

import (
	"context"
	"errors"
	"fmt"
	"maps"
	"strings"
	"time"

	"github.com/egoist/mygo"
	"github.com/egoist/mygo/transfer"
	"github.com/egoist/mygo/ui"

	"github.com/jveko/streamlabs-tiktok-stream-key-generator/internal/apperr"
	"github.com/jveko/streamlabs-tiktok-stream-key-generator/internal/auth"
	"github.com/jveko/streamlabs-tiktok-stream-key-generator/internal/core"
	"github.com/jveko/streamlabs-tiktok-stream-key-generator/internal/store"
	"github.com/jveko/streamlabs-tiktok-stream-key-generator/internal/streamlabs"
	"github.com/jveko/streamlabs-tiktok-stream-key-generator/internal/update"
)

const (
	windowTitle    = "StreamLabs TikTok Stream Key Generator"
	liveMonitorURL = "https://livecenter.tiktok.com/live_monitor?lang=en-US"
	helpText       = "1. Connect your TikTok account with Sign in with browser, Import from Streamlabs Desktop, or an access token.\n" +
		"2. Pick the stream title and category, then click Save Defaults.\n" +
		"3. Click Go Live and confirm with Go Live Now to generate the stream URL and stream key.\n" +
		"4. Paste them into your streaming software and check your stream in TikTok Live Monitor."

	actionTimeout = 2 * time.Minute
	loginTimeout  = 5 * time.Minute
	updateTimeout = 15 * time.Second

	statusStarting = "Starting stream…"
	statusEnding   = "Ending stream…"
	statusLive     = "You're live. Paste the stream URL and key into your streaming software."
	statusFailed   = "Stream action failed."
	statusReady    = "Ready to go live."
)

// guiOptions carries the GUI's injectable collaborators and startup state.
type guiOptions struct {
	InitialAccount string
	Version        string
	Login          func(ctx context.Context, cfg auth.Config, opts auth.LoginOptions) (*auth.ExchangeResult, error)
	OpenBrowser    func(string) error
	CheckUpdate    func(ctx context.Context, current string) (*update.Release, error)
	Now            func() time.Time
}

// writeConcealedText writes text to the system clipboard marked confidential.
// It is a variable so tests can observe the concealed write without needing a
// running MyGo application.
var writeConcealedText = func(text string) error {
	return mygo.Clipboard.Write(transfer.TextData(text), mygo.ClipboardOptions{Concealed: true})
}

func copyConcealed(text string) (err error) {
	defer func() {
		if recover() != nil {
			err = errors.New("concealed clipboard unavailable")
		}
	}()
	return writeConcealedText(text)
}

type categorySuggestion struct {
	Category streamlabs.Category
	Key      string
}

type tokenCheckKey struct {
	ID  string
	Seq int
}

// busyKey names one in-flight account operation. Operations are tracked per
// account so work on one account never makes another look busy.
type busyKey struct {
	Op string
	ID string
}

const (
	opRefresh = "refresh"
	opDefault = "default"
	opRemove  = "remove"
	opSave    = "save"
	opPreview = "preview"
	opStart   = "start"
	opStop    = "stop"
)

// liveReview is the preflight confirmation shown before starting a stream.
type liveReview struct {
	AccountID    string
	AccountTitle string
	Username     string
	Title        string
	Category     string
	Audience     string
	Eligibility  string
	Req          core.StartRequest
}

// app holds the GUI's model signals and its service.
type app struct {
	svc  *core.Service
	opts guiOptions

	accounts   *ui.Signal[[]store.Account]
	activeID   *ui.Signal[string]
	selectedID *ui.Signal[string]
	selected   *ui.Signal[*store.Account]
	hasToken   *ui.Signal[bool]
	tokenTick  *ui.Signal[int]

	// Add-account flows (onboarding and Add Account dialog).
	tokenDraft    *ui.Signal[string]
	labelDraft    *ui.Signal[string]
	addNotice     *ui.Signal[string]
	addError      *ui.Signal[string]
	addWarning    *ui.Signal[string]
	tokenFieldErr *ui.Signal[string]
	addBusy       *ui.Signal[bool]
	importBusy    *ui.Signal[bool]
	loginBusy     *ui.Signal[bool]
	loginURL      *ui.Signal[string]
	advancedOpen  *ui.Signal[bool]
	addDialogOpen *ui.Signal[bool]

	// Account actions.
	refreshBusy    *ui.Signal[bool]
	defaultBusy    *ui.Signal[bool]
	removeBusy     *ui.Signal[bool]
	removeOpen     *ui.Signal[bool]
	accountNotice  *ui.Signal[string]
	accountError   *ui.Signal[string]
	accountWarning *ui.Signal[string]

	// Stream details.
	title       *ui.Signal[string]
	category    *ui.Signal[string]
	categoryID  *ui.Signal[string]
	mature      *ui.Signal[bool]
	suggestions *ui.Signal[[]categorySuggestion]
	searchBusy  *ui.Signal[bool]
	searchNote  *ui.Signal[string]
	searchError *ui.Signal[string]
	configBusy  *ui.Signal[bool]
	configError *ui.Signal[string]

	// Stream control/output.
	previewBusy   *ui.Signal[bool]
	liveBusy      *ui.Signal[bool]
	stopBusy      *ui.Signal[bool]
	streamURL     *ui.Signal[string]
	streamKey     *ui.Signal[string]
	streamNotice  *ui.Signal[string]
	streamError   *ui.Signal[string]
	streamWarning *ui.Signal[string]
	revealKey     *ui.Signal[bool]
	liveTick      *ui.Signal[int]
	reviewOpen    *ui.Signal[bool]
	review        *ui.Signal[*liveReview]
	reviewError   *ui.Signal[string]
	endOpen       *ui.Signal[bool]

	// Help and update check.
	updateBusy   *ui.Signal[bool]
	updateNotice *ui.Signal[string]
	updateError  *ui.Signal[string]
	updateURL    *ui.Signal[string]
	helpOpen     *ui.Signal[bool]

	// Main-thread coordination state.
	searchCancel     context.CancelFunc
	searchGen        int
	selectionEpoch   int
	loginCancel      context.CancelFunc
	loginGen         int
	setActiveAccount func(id string) error
	updateAccount    func(id string, mutate func(*store.Account) error) (*store.Account, error)
	restoredLive     map[string]bool
	busyOps          *ui.Signal[map[busyKey]int]
	opSeq            int
	reviewAllowClose bool
}

// newApp builds the GUI model from the store and injects defaults.
func newApp(svc *core.Service, opts guiOptions) *app {
	if opts.Login == nil {
		opts.Login = auth.Login
	}
	if opts.OpenBrowser == nil {
		opts.OpenBrowser = auth.OpenBrowser
	}
	if opts.CheckUpdate == nil {
		opts.CheckUpdate = update.CheckLatest
	}
	if opts.Now == nil {
		opts.Now = time.Now
	}
	if svc.Now == nil {
		svc.Now = opts.Now
	}
	a := &app{
		svc:  svc,
		opts: opts,
		setActiveAccount: func(id string) error {
			return svc.Store.SetActiveAccount(id)
		},
		updateAccount: func(id string, mutate func(*store.Account) error) (*store.Account, error) {
			return svc.Store.UpdateAccount(id, mutate)
		},
		busyOps: ui.NewSignalFunc(map[busyKey]int{}, maps.Equal),

		accounts:   ui.NewSignalFunc([]store.Account{}, nil),
		activeID:   ui.NewSignal(""),
		selectedID: ui.NewSignal(""),
		selected:   ui.NewSignal[*store.Account](nil),
		hasToken:   ui.NewSignal(false),
		tokenTick:  ui.NewSignal(0),

		tokenDraft:    ui.NewSignal(""),
		labelDraft:    ui.NewSignal(""),
		addNotice:     ui.NewSignal(""),
		addError:      ui.NewSignal(""),
		addWarning:    ui.NewSignal(""),
		tokenFieldErr: ui.NewSignal(""),
		addBusy:       ui.NewSignal(false),
		importBusy:    ui.NewSignal(false),
		loginBusy:     ui.NewSignal(false),
		loginURL:      ui.NewSignal(""),
		advancedOpen:  ui.NewSignal(false),
		addDialogOpen: ui.NewSignal(false),

		refreshBusy:    ui.NewSignal(false),
		defaultBusy:    ui.NewSignal(false),
		removeBusy:     ui.NewSignal(false),
		removeOpen:     ui.NewSignal(false),
		accountNotice:  ui.NewSignal(""),
		accountError:   ui.NewSignal(""),
		accountWarning: ui.NewSignal(""),

		title:       ui.NewSignal(""),
		category:    ui.NewSignal(""),
		categoryID:  ui.NewSignal(""),
		mature:      ui.NewSignal(false),
		suggestions: ui.NewSignalFunc([]categorySuggestion{}, nil),
		searchBusy:  ui.NewSignal(false),
		searchNote:  ui.NewSignal(""),
		searchError: ui.NewSignal(""),
		configBusy:  ui.NewSignal(false),
		configError: ui.NewSignal(""),

		previewBusy:   ui.NewSignal(false),
		liveBusy:      ui.NewSignal(false),
		stopBusy:      ui.NewSignal(false),
		streamURL:     ui.NewSignal(""),
		streamKey:     ui.NewSignal(""),
		streamNotice:  ui.NewSignal(""),
		streamError:   ui.NewSignal(""),
		streamWarning: ui.NewSignal(""),
		revealKey:     ui.NewSignal(false),
		liveTick:      ui.NewSignal(0),
		reviewOpen:    ui.NewSignal(false),
		review:        ui.NewSignal[*liveReview](nil),
		reviewError:   ui.NewSignal(""),
		endOpen:       ui.NewSignal(false),

		updateBusy:   ui.NewSignal(false),
		updateNotice: ui.NewSignal(""),
		updateError:  ui.NewSignal(""),
		updateURL:    ui.NewSignal(""),
		helpOpen:     ui.NewSignal(false),
	}

	accounts, active, err := a.storeSnapshot()
	a.restoredLive = map[string]bool{}
	for _, acct := range accounts {
		if acct.Live != nil {
			a.restoredLive[acct.ID] = true
		}
	}
	a.applyAccounts(accounts, active, opts.InitialAccount, true)
	if err != nil {
		a.accountError.Set(userError(err))
	}
	return a
}

func (a *app) beginOp(op, id string) int {
	a.opSeq++
	next := make(map[busyKey]int, len(a.busyOps.Peek())+1)
	maps.Copy(next, a.busyOps.Peek())
	next[busyKey{Op: op, ID: id}] = a.opSeq
	a.busyOps.Set(next)
	a.syncOpSignals()
	return a.opSeq
}

func (a *app) endOp(op, id string, token int) {
	key := busyKey{Op: op, ID: id}
	cur := a.busyOps.Peek()
	if cur[key] != token {
		return
	}
	next := make(map[busyKey]int, len(cur))
	for k, v := range cur {
		if k != key {
			next[k] = v
		}
	}
	a.busyOps.Set(next)
	a.syncOpSignals()
}

func (a *app) anyOpBusy(op string) bool {
	for k := range a.busyOps.Peek() {
		if k.Op == op {
			return true
		}
	}
	return false
}

func (a *app) syncOpSignals() {
	a.refreshBusy.Set(a.anyOpBusy(opRefresh))
	a.defaultBusy.Set(a.anyOpBusy(opDefault))
	a.removeBusy.Set(a.anyOpBusy(opRemove))
	a.configBusy.Set(a.anyOpBusy(opSave))
	a.previewBusy.Set(a.anyOpBusy(opPreview))
	a.liveBusy.Set(a.anyOpBusy(opStart))
	a.stopBusy.Set(a.anyOpBusy(opStop))
}

// opBusy reads the busy map for handlers (no subscription).
func (a *app) opBusy(op, id string) bool {
	return id != "" && a.busyOps.Peek()[busyKey{Op: op, ID: id}] != 0
}

// opBusyView reads the busy map inside a binding, following changes.
func (a *app) opBusyView(op, id string) bool {
	return id != "" && a.busyOps.Get()[busyKey{Op: op, ID: id}] != 0
}

func (a *app) streamBusy(id string) bool {
	return a.opBusy(opPreview, id) || a.opBusy(opStart, id) || a.opBusy(opStop, id)
}

func (a *app) streamBusyView(id string) bool {
	return a.opBusyView(opPreview, id) || a.opBusyView(opStart, id) || a.opBusyView(opStop, id)
}

func (a *app) reviewStartBusy() bool {
	rv := a.review.Peek()
	return rv != nil && a.opBusy(opStart, rv.AccountID)
}

func (a *app) reviewStartBusyView() bool {
	rv := a.review.Get()
	return rv != nil && a.opBusyView(opStart, rv.AccountID)
}

func (a *app) closeReviewForAccountChange() {
	if a.reviewOpen.Peek() && a.reviewStartBusy() {
		a.reviewAllowClose = true
	}
	a.reviewOpen.Set(false)
	a.review.Set(nil)
	a.reviewError.Set("")
}

func (a *app) storeSnapshot() ([]store.Account, string, error) {
	accounts, err := a.svc.Store.ListAccounts()
	if err != nil {
		return nil, "", err
	}
	active, err := a.svc.Store.ActiveAccount()
	if err != nil {
		return accounts, "", err
	}
	return accounts, active, nil
}

func findAccountExact(accounts []store.Account, id string) (store.Account, bool) {
	for i := range accounts {
		if accounts[i].ID == id {
			return accounts[i], true
		}
	}
	return store.Account{}, false
}

func findAccountSelector(accounts []store.Account, selector string) (store.Account, bool) {
	selector = strings.TrimSpace(selector)
	if selector == "" {
		return store.Account{}, false
	}
	if acct, ok := findAccountExact(accounts, selector); ok {
		return acct, true
	}
	for i := range accounts {
		if accounts[i].Label != "" && strings.EqualFold(accounts[i].Label, selector) {
			return accounts[i], true
		}
	}
	sel := strings.TrimPrefix(selector, "@")
	for i := range accounts {
		if accounts[i].Identity.Username != "" && strings.EqualFold(accounts[i].Identity.Username, sel) {
			return accounts[i], true
		}
	}
	return store.Account{}, false
}

// applyAccounts replaces the account list and active marker. selectID is an
// explicit selector (ID, label, or username); when empty or unmatched the
// current selection, active account, or first account is kept.
func (a *app) applyAccounts(accounts []store.Account, active, selectID string, resetDrafts bool) {
	if accounts == nil {
		accounts = []store.Account{}
	}
	a.accounts.Set(accounts)
	a.activeID.Set(active)

	trySelect := func(acct store.Account) bool {
		same := acct.ID == a.selectedID.Peek()
		if !same || resetDrafts {
			a.loadAccount(acct)
			return true
		}
		cp := acct
		a.selected.Set(&cp)
		return true
	}

	if selectID != "" {
		if acct, ok := findAccountSelector(accounts, selectID); ok {
			if trySelect(acct) {
				return
			}
		}
	}
	if cur := a.selectedID.Peek(); cur != "" {
		if acct, ok := findAccountExact(accounts, cur); ok {
			trySelect(acct)
			return
		}
	}
	if active != "" {
		if acct, ok := findAccountExact(accounts, active); ok {
			if trySelect(acct) {
				return
			}
		}
	}
	if len(accounts) > 0 {
		trySelect(accounts[0])
		return
	}
	a.clearSelection()
}

// refreshSelectedPointer updates the selected account copy from the list
// without changing drafts or selection.
func (a *app) refreshSelectedPointer(accounts []store.Account, active string) {
	if accounts == nil {
		accounts = []store.Account{}
	}
	a.accounts.Set(accounts)
	a.activeID.Set(active)
	id := a.selectedID.Peek()
	if id == "" {
		return
	}
	if acct, ok := findAccountExact(accounts, id); ok {
		cp := acct
		a.selected.Set(&cp)
		return
	}
	a.clearSelection()
}

// reconcileStreamFields refreshes the displayed stream URL/key from the
// persisted live state of the selected account. It reports whether the
// completed account is still selected.
func (a *app) reconcileStreamFields(accounts []store.Account, accountID string) bool {
	if a.selectedID.Peek() != accountID {
		return false
	}
	acct, ok := findAccountExact(accounts, accountID)
	if !ok || acct.Live == nil {
		a.streamURL.Set("")
		a.streamKey.Set("")
		a.revealKey.Set(false)
		return true
	}
	a.streamURL.Set(acct.Live.RTMP)
	a.streamKey.Set(acct.Live.Key)
	a.revealKey.Set(false)
	return true
}

func (a *app) loadAccount(acct store.Account) {
	a.selectionEpoch++
	a.cancelSearch()
	cp := acct
	a.selectedID.Set(cp.ID)
	a.selected.Set(&cp)
	a.hasToken.Set(false)
	a.tokenTick.Update(func(n int) int { return n + 1 })
	a.accountNotice.Set("")
	a.accountError.Set("")
	a.accountWarning.Set("")
	a.streamNotice.Set("")
	a.streamError.Set("")
	a.streamWarning.Set("")
	a.closeReviewForAccountChange()
	a.endOpen.Set(false)
	a.removeOpen.Set(false)
	a.revealKey.Set(false)
	a.searchNote.Set("")
	a.searchError.Set("")
	a.searchBusy.Set(false)
	a.suggestions.Set([]categorySuggestion{})
	a.configError.Set("")

	title := cp.Defaults.Title
	if title == "" && cp.Live != nil {
		title = cp.Live.Title
	}
	category := cp.Defaults.Category
	categoryID := cp.Defaults.CategoryID
	audience := cp.Defaults.AudienceType
	if category == "" && cp.Live != nil {
		category = cp.Live.Category
	}
	if categoryID == "" && cp.Live != nil {
		categoryID = cp.Live.CategoryID
	}
	if audience == "" && cp.Live != nil {
		audience = cp.Live.AudienceType
	}
	a.title.Set(title)
	a.category.Set(category)
	a.categoryID.Set(categoryID)
	a.mature.Set(audience == "1")
	if cp.Live != nil {
		a.streamURL.Set(cp.Live.RTMP)
		a.streamKey.Set(cp.Live.Key)
	} else {
		a.streamURL.Set("")
		a.streamKey.Set("")
	}
}

func (a *app) clearSelection() {
	a.selectionEpoch++
	a.cancelSearch()
	a.selectedID.Set("")
	a.selected.Set(nil)
	a.title.Set("")
	a.category.Set("")
	a.categoryID.Set("")
	a.mature.Set(false)
	a.suggestions.Set([]categorySuggestion{})
	a.searchNote.Set("")
	a.searchError.Set("")
	a.searchBusy.Set(false)
	a.streamURL.Set("")
	a.streamKey.Set("")
	a.revealKey.Set(false)
	a.removeOpen.Set(false)
	a.accountNotice.Set("")
	a.accountError.Set("")
	a.accountWarning.Set("")
	a.streamNotice.Set("")
	a.streamError.Set("")
	a.streamWarning.Set("")
	a.closeReviewForAccountChange()
	a.endOpen.Set(false)
	a.configError.Set("")
	a.hasToken.Set(false)
	a.tokenTick.Update(func(n int) int { return n + 1 })
}

func (a *app) cancelSearch() {
	if a.searchCancel != nil {
		a.searchCancel()
		a.searchCancel = nil
	}
	a.searchGen++
	a.searchBusy.Set(false)
}

func (a *app) selectAccount(id string) {
	if id == "" {
		return
	}
	if cur := a.selected.Peek(); cur != nil && cur.ID == id {
		return
	}
	if acct, ok := findAccountExact(a.accounts.Peek(), id); ok {
		a.loadAccount(acct)
	}
}

func accountTitle(a store.Account) string {
	if strings.TrimSpace(a.Label) != "" {
		return a.Label
	}
	if a.Identity.Username != "" {
		return a.Identity.Username
	}
	return a.ID
}

func accountHeading(a store.Account) string {
	if strings.TrimSpace(a.Label) != "" {
		return a.Label
	}
	if a.Identity.Username != "" {
		return "@" + a.Identity.Username
	}
	return a.ID
}

func usernameText(a store.Account) string {
	if a.Identity.Username == "" {
		return "unknown"
	}
	return "@" + a.Identity.Username
}

func handleText(a store.Account) string {
	if a.Identity.Username != "" {
		return "@" + a.Identity.Username
	}
	return accountTitle(a)
}

func accountDescriptor(a store.Account) string {
	if strings.TrimSpace(a.Label) != "" && a.Identity.Username != "" {
		return a.Label + " (@" + a.Identity.Username + ")"
	}
	if a.Identity.Username != "" {
		return "@" + a.Identity.Username
	}
	return accountTitle(a)
}

func statusText(a store.Account) string {
	if a.Eligibility.ApplicationStatus == "" {
		return "unknown"
	}
	return a.Eligibility.ApplicationStatus
}

func eligibilityInfo(a *store.Account) (label string, tone noticeTone) {
	if a == nil || a.Eligibility.CanBeLive == nil {
		return "Not checked", toneNeutral
	}
	if *a.Eligibility.CanBeLive {
		return "Eligible", toneSuccess
	}
	return "Not eligible", toneWarning
}

func accountMeta(a *store.Account) string {
	if a == nil {
		return ""
	}
	parts := make([]string, 0, 3)
	if a.Eligibility.ApplicationStatus != "" {
		parts = append(parts, "Application status: "+a.Eligibility.ApplicationStatus)
	}
	if a.Eligibility.CheckedAt != "" {
		parts = append(parts, "Last checked: "+formatTimestamp(a.Eligibility.CheckedAt))
	}
	if a.Identity.Source != "" {
		parts = append(parts, "Source: "+a.Identity.Source)
	}
	return strings.Join(parts, " · ")
}

func formatTimestamp(value string) string {
	t, err := time.Parse(time.RFC3339, value)
	if err != nil {
		return value
	}
	return t.Format("2006-01-02 15:04:05")
}

func accountCanGoLive(a *store.Account) bool {
	return a != nil && (a.Eligibility.CanBeLive == nil || *a.Eligibility.CanBeLive)
}

func userError(err error) string {
	if err == nil {
		return ""
	}
	var ae *apperr.Error
	if errors.As(err, &ae) {
		if ae.Hint != "" {
			return ae.Message + " (" + ae.Hint + ")"
		}
		return ae.Message
	}
	return err.Error()
}

func makeSuggestions(categories []streamlabs.Category) []categorySuggestion {
	limit := len(categories)
	if limit > 8 {
		limit = 8
	}
	out := make([]categorySuggestion, 0, limit)
	for i := range limit {
		c := categories[i]
		out = append(out, categorySuggestion{
			Category: c,
			Key:      fmt.Sprintf("%d:%s:%s", i, c.FullName, c.GameMaskID),
		})
	}
	return out
}

func warningsText(warnings []apperr.Warning) string {
	if len(warnings) == 0 {
		return ""
	}
	parts := make([]string, 0, len(warnings))
	seen := make(map[string]bool, len(warnings))
	for _, w := range warnings {
		msg := strings.TrimSpace(w.Message)
		if msg != "" && !seen[msg] {
			seen[msg] = true
			parts = append(parts, msg)
		}
	}
	return strings.Join(parts, " ")
}

// watchSelectionToken verifies that the selected account still has a token.
func (a *app) watchSelectionToken(id string) {
	if id == "" {
		a.hasToken.Set(false)
		return
	}
	a.hasToken.Set(false)
	c := ui.Current()
	go func() {
		_, err := a.svc.Store.Token(id)
		ok := err == nil
		c.Post(func() {
			if a.selectedID.Peek() == id {
				a.hasToken.Set(ok)
			}
		})
	}()
}

func (a *app) resetAddState() {
	if a.loginCancel != nil {
		a.loginGen++
		a.loginCancel()
		a.loginCancel = nil
	}
	a.loginBusy.Set(false)
	a.loginURL.Set("")
	a.tokenDraft.Set("")
	a.labelDraft.Set("")
	a.addNotice.Set("")
	a.addError.Set("")
	a.addWarning.Set("")
	a.tokenFieldErr.Set("")
	a.advancedOpen.Set(false)
}

func (a *app) setAddOutcome(msg, warn string) {
	a.addError.Set("")
	a.addNotice.Set(msg)
	a.addWarning.Set(warn)
	a.accountError.Set("")
	a.accountNotice.Set(msg)
	a.accountWarning.Set(warn)
	a.tokenFieldErr.Set("")
	a.tokenDraft.Set("")
	a.labelDraft.Set("")
	if a.addDialogOpen.Peek() {
		a.addDialogOpen.Set(false)
	} else {
		a.addNotice.Set("")
		a.addWarning.Set("")
	}
	a.advancedOpen.Set(false)
}

func (a *app) reportAddError(msg string) {
	a.addNotice.Set("")
	a.addWarning.Set("")
	a.addError.Set(msg)
	if !a.addDialogOpen.Peek() && len(a.accounts.Peek()) > 0 {
		a.accountError.Set(msg)
	}
}

// setStaleAddOutcome shows add/import/login completion feedback when the
// completion belongs to an old selection or the dialog was closed: the add
// surface when it is visible, otherwise the selected account's notice area.
func (a *app) setStaleAddOutcome(msg, warn string) {
	if a.addDialogOpen.Peek() || len(a.accounts.Peek()) == 0 {
		a.addNotice.Set(msg)
		a.addWarning.Set(warn)
		return
	}
	a.accountNotice.Set(msg)
	a.accountWarning.Set(warn)
}

func (a *app) addToken() {
	if a.addBusy.Peek() || a.importBusy.Peek() || a.loginBusy.Peek() {
		return
	}
	token := strings.TrimSpace(a.tokenDraft.Peek())
	label := strings.TrimSpace(a.labelDraft.Peek())
	a.addNotice.Set("")
	a.addError.Set("")
	a.addWarning.Set("")
	if token == "" {
		if a.tokenFieldErr.Peek() != "Token is required." {
			a.tokenFieldErr.Set("Token is required.")
			ui.Current().Announce("Token is required.")
		}
		return
	}
	a.tokenFieldErr.Set("")
	c := ui.Current()
	epoch := a.selectionEpoch
	a.addBusy.Set(true)
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), actionTimeout)
		defer cancel()
		added, addErr := a.svc.AddAccount(ctx, token, core.AddOptions{Label: label, Source: "token"})
		var accounts []store.Account
		var active string
		err := addErr
		if err == nil {
			accounts, active, err = a.storeSnapshot()
		}
		c.Post(func() {
			a.addBusy.Set(false)
			if err != nil {
				a.reportAddError(userError(err))
				return
			}
			title := accountTitle(added.Account)
			msg := "Account updated: " + title
			if added.Created {
				msg = "Account added: " + title
			}
			warn := warningsText(added.Warnings)
			if epoch != a.selectionEpoch {
				a.applyAccounts(accounts, active, a.selectedID.Peek(), false)
				a.setStaleAddOutcome(msg, warn)
				clearString(a.tokenDraft, a.labelDraft)
				a.tokenFieldErr.Set("")
				announceOutcome(c, msg, warn)
				return
			}
			a.applyAccounts(accounts, active, added.Account.ID, true)
			a.setAddOutcome(msg, warn)
			announceOutcome(c, msg, warn)
		})
	}()
}

func (a *app) loadFromPC() {
	if a.importBusy.Peek() || a.addBusy.Peek() || a.loginBusy.Peek() {
		return
	}
	c := ui.Current()
	epoch := a.selectionEpoch
	a.addNotice.Set("")
	a.addError.Set("")
	a.addWarning.Set("")
	a.importBusy.Set(true)
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), actionTimeout)
		defer cancel()
		res, err := a.svc.ImportLocal(ctx, core.ImportOptions{})
		var accounts []store.Account
		var active string
		if err == nil {
			if len(res.Added) > 0 {
				if act, actErr := a.svc.Store.ActiveAccount(); actErr == nil && act == "" {
					if setErr := a.svc.Store.SetActiveAccount(res.Added[0].Account.ID); setErr != nil {
						err = setErr
					}
				}
			}
			if err == nil {
				accounts, active, err = a.storeSnapshot()
			}
		}
		c.Post(func() {
			a.importBusy.Set(false)
			if err != nil {
				a.reportAddError(userError(err))
				return
			}
			switch {
			case len(res.Added) > 0:
				msg := fmt.Sprintf("Loaded %d account(s) from Streamlabs Desktop.", len(res.Added))
				if len(res.Invalid) > 0 {
					msg += fmt.Sprintf(" %d token(s) could not be imported.", len(res.Invalid))
				}
				var warnings []apperr.Warning
				for _, added := range res.Added {
					warnings = append(warnings, added.Warnings...)
				}
				warn := warningsText(warnings)
				target := res.Added[0].Account.ID
				if epoch != a.selectionEpoch {
					a.applyAccounts(accounts, active, a.selectedID.Peek(), false)
					a.setStaleAddOutcome(msg, warn)
					announceOutcome(c, msg, warn)
					return
				}
				a.applyAccounts(accounts, active, target, true)
				a.setAddOutcome(msg, warn)
				announceOutcome(c, msg, warn)
			case len(res.Invalid) > 0:
				a.applyAccounts(accounts, active, a.selectedID.Peek(), false)
				a.reportAddError("Could not import local token(s): " + res.Invalid[0].Message)
			default:
				a.applyAccounts(accounts, active, a.selectedID.Peek(), false)
				a.setStaleAddOutcome("No Streamlabs Desktop tokens found.", "")
			}
		})
	}()
}

func (a *app) loginFromWeb() {
	if a.loginBusy.Peek() || a.addBusy.Peek() || a.importBusy.Peek() {
		return
	}
	c := ui.Current()
	epoch := a.selectionEpoch
	label := strings.TrimSpace(a.labelDraft.Peek())
	if a.loginCancel != nil {
		a.loginCancel()
		a.loginCancel = nil
	}
	a.loginGen++
	gen := a.loginGen
	ctx, cancel := context.WithTimeout(context.Background(), loginTimeout)
	a.loginCancel = cancel
	a.loginURL.Set("")
	a.addNotice.Set("")
	a.addError.Set("")
	a.addWarning.Set("")
	a.loginBusy.Set(true)
	cfg := auth.Config{OpenBrowser: a.opts.OpenBrowser}
	opts := auth.LoginOptions{
		Timeout: loginTimeout,
		OnURL: func(url string) {
			c.Post(func() {
				if gen != a.loginGen || !a.loginBusy.Peek() {
					return
				}
				a.loginURL.Set(url)
			})
		},
	}
	go func() {
		defer cancel()
		res, err := a.opts.Login(ctx, cfg, opts)
		var added *core.AddedAccount
		var accounts []store.Account
		var active string
		if err == nil {
			if res == nil || strings.TrimSpace(res.Token) == "" {
				err = apperr.New(apperr.CodeAuthRequired, "login did not return a token")
			} else {
				added, err = a.svc.AddAccount(ctx, res.Token, core.AddOptions{
					Label:            label,
					Source:           "web_login",
					PlatformID:       res.PlatformID,
					PlatformUsername: res.PlatformUsername,
				})
			}
		}
		if err == nil {
			accounts, active, err = a.storeSnapshot()
		}
		c.Post(func() {
			if gen != a.loginGen {
				return
			}
			a.loginCancel = nil
			a.loginBusy.Set(false)
			a.loginURL.Set("")
			if err != nil {
				a.reportAddError(userError(err))
				return
			}
			title := accountTitle(added.Account)
			msg := "Logged in: " + title
			warn := warningsText(added.Warnings)
			a.labelDraft.Set("")
			if epoch != a.selectionEpoch {
				a.applyAccounts(accounts, active, a.selectedID.Peek(), false)
				a.setStaleAddOutcome(msg, warn)
				announceOutcome(c, msg, warn)
				return
			}
			a.applyAccounts(accounts, active, added.Account.ID, true)
			a.setAddOutcome(msg, warn)
			announceOutcome(c, msg, warn)
		})
	}()
}

func (a *app) cancelLogin() {
	if !a.loginBusy.Peek() {
		return
	}
	a.loginGen++
	if a.loginCancel != nil {
		a.loginCancel()
		a.loginCancel = nil
	}
	a.loginBusy.Set(false)
	a.loginURL.Set("")
	a.addError.Set("")
	a.addWarning.Set("")
	a.addNotice.Set("Login cancelled.")
}

func (a *app) copyLoginURL() {
	url := a.loginURL.Peek()
	if url == "" {
		return
	}
	c := ui.Current()
	c.Clipboard().SetText(url)
	c.Toast("Login link copied.")
}

func (a *app) openLoginURL() {
	url := a.loginURL.Peek()
	if url == "" {
		return
	}
	ui.Current().OpenURL(url)
}

func (a *app) refreshAccount() {
	acct := a.selected.Peek()
	if acct == nil {
		return
	}
	id := acct.ID
	if a.opBusy(opRefresh, id) {
		return
	}
	c := ui.Current()
	a.accountNotice.Set("")
	a.accountError.Set("")
	token := a.beginOp(opRefresh, id)
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), actionTimeout)
		defer cancel()
		_, err := a.svc.RefreshAccount(ctx, id)
		var accounts []store.Account
		var active string
		if err == nil {
			accounts, active, err = a.storeSnapshot()
		}
		c.Post(func() {
			a.endOp(opRefresh, id, token)
			if err != nil {
				if a.selectedID.Peek() == id {
					a.accountError.Set(userError(err))
				}
				return
			}
			if a.selectedID.Peek() != id {
				a.refreshSelectedPointer(accounts, active)
				return
			}
			a.applyAccounts(accounts, active, id, false)
			a.accountNotice.Set("Account refreshed.")
			c.Announce("Account refreshed.")
		})
	}()
}

func (a *app) setDefault() {
	acct := a.selected.Peek()
	if acct == nil {
		return
	}
	id := acct.ID
	if a.activeID.Peek() == id || a.opBusy(opDefault, id) {
		return
	}
	c := ui.Current()
	a.accountNotice.Set("")
	a.accountError.Set("")
	token := a.beginOp(opDefault, id)
	go func() {
		err := a.setActiveAccount(id)
		var accounts []store.Account
		var active string
		if err == nil {
			accounts, active, err = a.storeSnapshot()
		}
		c.Post(func() {
			a.endOp(opDefault, id, token)
			if err != nil {
				if a.selectedID.Peek() == id {
					a.accountError.Set(userError(err))
				}
				return
			}
			if a.selectedID.Peek() != id {
				a.refreshSelectedPointer(accounts, active)
				return
			}
			a.applyAccounts(accounts, active, id, false)
			a.accountNotice.Set("Active account updated.")
			c.Announce("Active account updated.")
		})
	}()
}

func (a *app) requestRemove() {
	acct := a.selected.Peek()
	if acct == nil || a.opBusy(opRemove, acct.ID) {
		return
	}
	a.accountNotice.Set("")
	a.accountError.Set("")
	if a.streamBusy(acct.ID) {
		a.accountError.Set("Wait for the current stream action to finish before removing this account.")
		return
	}
	if acct.Live != nil {
		a.accountError.Set("Stop the live stream before removing this account.")
		return
	}
	a.removeOpen.Set(true)
}

func (a *app) confirmRemove() {
	acct := a.selected.Peek()
	if acct == nil || a.opBusy(opRemove, acct.ID) {
		a.removeOpen.Set(false)
		return
	}
	if a.streamBusy(acct.ID) {
		a.removeOpen.Set(false)
		a.accountError.Set("Wait for the current stream action to finish before removing this account.")
		return
	}
	if acct.Live != nil {
		a.removeOpen.Set(false)
		a.accountError.Set("Stop the live stream before removing this account.")
		return
	}
	a.removeOpen.Set(false)
	id := acct.ID
	name := accountDescriptor(*acct)
	c := ui.Current()
	a.accountNotice.Set("")
	a.accountError.Set("")
	token := a.beginOp(opRemove, id)
	go func() {
		err := a.svc.DeleteAccount(id, false)
		var accounts []store.Account
		var active string
		if err == nil {
			accounts, active, err = a.storeSnapshot()
		}
		c.Post(func() {
			a.endOp(opRemove, id, token)
			if err != nil {
				if a.selectedID.Peek() == id {
					a.accountError.Set(userError(err))
				}
				return
			}
			delete(a.restoredLive, id)
			if a.selectedID.Peek() != id {
				a.applyAccounts(accounts, active, a.selectedID.Peek(), false)
				c.Toast("Account removed: " + name + ".")
				return
			}
			a.applyAccounts(accounts, active, "", true)
			c.Toast("Account removed: " + name + ".")
		})
	}()
}

func (a *app) categoryEdited() {
	a.categoryID.Set("")
	a.cancelSearch()
	a.suggestions.Set([]categorySuggestion{})
	a.searchNote.Set("")
	a.searchError.Set("")
}

func (a *app) chooseCategory(cat streamlabs.Category) {
	a.category.Set(cat.FullName)
	a.categoryID.Set(cat.GameMaskID)
	a.cancelSearch()
	a.suggestions.Set([]categorySuggestion{})
	a.searchError.Set("")
	a.searchNote.Set("Category selected: " + cat.FullName)
}

func (a *app) searchCategories() {
	acct := a.selected.Peek()
	if acct == nil {
		a.searchNote.Set("")
		a.searchError.Set("Select an account first.")
		return
	}
	query := strings.TrimSpace(a.category.Peek())
	a.searchNote.Set("")
	a.searchError.Set("")
	if query == "" {
		a.searchError.Set("Enter a category name to search.")
		return
	}
	if a.searchBusy.Peek() {
		return
	}
	a.cancelSearch()
	ctx, cancel := context.WithTimeout(context.Background(), actionTimeout)
	gen := a.searchGen
	a.searchCancel = cancel
	a.searchBusy.Set(true)
	a.searchNote.Set("Searching…")
	a.suggestions.Set([]categorySuggestion{})
	accountID := acct.ID
	c := ui.Current()
	go func() {
		defer cancel()
		cats, err := a.svc.SearchCategories(ctx, accountID, query)
		c.Post(func() {
			if gen != a.searchGen {
				return
			}
			a.searchCancel = nil
			a.searchBusy.Set(false)
			if err != nil {
				a.searchNoticeError(userError(err))
				return
			}
			a.suggestions.Set(makeSuggestions(cats))
			if len(cats) == 0 {
				a.searchNote.Set("No categories found.")
			} else {
				a.searchNote.Set(fmt.Sprintf("%d category result(s). Click a suggestion to select it.", len(cats)))
			}
		})
	}()
}

func (a *app) searchNoticeError(msg string) {
	a.searchNote.Set("")
	a.searchError.Set(msg)
}

func (a *app) saveConfig() {
	acct := a.selected.Peek()
	if acct == nil {
		return
	}
	id := acct.ID
	if a.opBusy(opSave, id) {
		return
	}
	if !a.hasToken.Peek() {
		a.configError.Set("Add a token for this account to save defaults.")
		return
	}
	title := strings.TrimSpace(a.title.Peek())
	category := strings.TrimSpace(a.category.Peek())
	categoryID := strings.TrimSpace(a.categoryID.Peek())
	audience := "0"
	if a.mature.Peek() {
		audience = "1"
	}
	c := ui.Current()
	a.configError.Set("")
	token := a.beginOp(opSave, id)
	go func() {
		updated, err := a.updateAccount(id, func(acct *store.Account) error {
			acct.Defaults.Title = title
			acct.Defaults.Category = category
			acct.Defaults.CategoryID = categoryID
			acct.Defaults.AudienceType = audience
			return nil
		})
		var accounts []store.Account
		var active string
		if err == nil {
			accounts, active, err = a.storeSnapshot()
		}
		c.Post(func() {
			a.endOp(opSave, id, token)
			if err != nil {
				if a.selectedID.Peek() == id {
					a.configError.Set(userError(err))
				}
				return
			}
			if a.selectedID.Peek() != id {
				a.refreshSelectedPointer(accounts, active)
				return
			}
			a.applyAccounts(accounts, active, updated.ID, false)
			a.configError.Set("")
			c.Toast("Saved for " + handleText(*updated) + ".")
		})
	}()
}

func (a *app) canGoLive() bool {
	acct := a.selected.Get()
	if acct == nil || !a.hasToken.Get() || acct.Live != nil || !accountCanGoLive(acct) {
		return false
	}
	return !a.streamBusyView(acct.ID)
}

func (a *app) canEndLive() bool {
	acct := a.selected.Get()
	if acct == nil || acct.Live == nil {
		return false
	}
	return !a.streamBusyView(acct.ID)
}

func (a *app) goLive() {
	acct := a.selected.Peek()
	if acct == nil {
		return
	}
	id := acct.ID
	if !a.hasToken.Peek() || acct.Live != nil || !accountCanGoLive(acct) || a.streamBusy(id) {
		return
	}
	req := core.StartRequest{
		Title:      strings.TrimSpace(a.title.Peek()),
		Category:   strings.TrimSpace(a.category.Peek()),
		CategoryID: strings.TrimSpace(a.categoryID.Peek()),
		Mature:     a.mature.Peek(),
		MatureSet:  true,
	}
	c := ui.Current()
	a.accountNotice.Set("")
	a.streamNotice.Set("")
	a.streamError.Set("")
	a.streamWarning.Set("")
	token := a.beginOp(opPreview, id)
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), actionTimeout)
		defer cancel()
		plan, err := a.svc.PreviewStart(ctx, id, req)
		var accounts []store.Account
		var active string
		if err == nil {
			accounts, active, err = a.storeSnapshot()
		}
		c.Post(func() {
			a.endOp(opPreview, id, token)
			if err != nil {
				if a.selectedID.Peek() == id {
					a.streamError.Set(userError(err))
				}
				return
			}
			if plan == nil {
				if a.selectedID.Peek() == id {
					a.streamError.Set("Preview did not return a plan.")
				}
				return
			}
			if a.selectedID.Peek() != id {
				a.refreshSelectedPointer(accounts, active)
				return
			}
			a.applyAccounts(accounts, active, id, false)
			acctNow, ok := findAccountExact(accounts, id)
			if !ok {
				acctNow = *acct
			}
			if plan.AlreadyLive {
				a.reconcileStreamFields(accounts, id)
				a.streamNotice.Set("Stream is already live.")
				return
			}
			audience := "Everyone"
			if plan.Mature {
				audience = "18+"
			}
			category := plan.CategoryName
			if category == "" {
				category = "(not set)"
			}
			eligibilityLabel, _ := eligibilityInfo(&acctNow)
			a.review.Set(&liveReview{
				AccountID:    id,
				AccountTitle: accountDescriptor(acctNow),
				Username:     plan.Username,
				Title:        plan.Title,
				Category:     category,
				Audience:     audience,
				Eligibility:  eligibilityLabel,
				Req:          req,
			})
			a.reviewError.Set("")
			a.reviewOpen.Set(true)
		})
	}()
}

func (a *app) cancelReview() {
	if a.reviewStartBusy() {
		return
	}
	a.reviewOpen.Set(false)
	a.review.Set(nil)
	a.reviewError.Set("")
}

func (a *app) confirmGoLive() {
	rv := a.review.Peek()
	if rv == nil {
		return
	}
	id := rv.AccountID
	if a.selectedID.Peek() != id || a.streamBusy(id) {
		return
	}
	req := rv.Req
	c := ui.Current()
	a.reviewError.Set("")
	a.streamError.Set("")
	a.streamWarning.Set("")
	token := a.beginOp(opStart, id)
	c.Announce(statusStarting)
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), actionTimeout)
		defer cancel()
		outcome, err := a.svc.StartStream(ctx, id, req)
		var accounts []store.Account
		var active string
		if err == nil {
			accounts, active, err = a.storeSnapshot()
		}
		c.Post(func() {
			a.endOp(opStart, id, token)
			if err != nil {
				msg := userError(err)
				if cur := a.review.Peek(); a.reviewOpen.Peek() && cur != nil && cur.AccountID == id {
					a.reviewError.Set(msg)
				}
				if a.selectedID.Peek() == id {
					a.streamError.Set(msg)
				}
				return
			}
			a.reviewOpen.Set(false)
			a.review.Set(nil)
			a.reviewError.Set("")
			delete(a.restoredLive, id)
			notice := ""
			if outcome != nil && outcome.AlreadyLive {
				notice = "Stream is already live."
			}
			if a.selectedID.Peek() != id {
				a.refreshSelectedPointer(accounts, active)
				return
			}
			a.applyAccounts(accounts, active, id, false)
			a.reconcileStreamFields(accounts, id)
			a.streamWarning.Set("")
			a.streamError.Set("")
			a.streamNotice.Set(notice)
			c.Announce("You are live.")
			c.Announce(statusLive)
		})
	}()
}

func (a *app) requestEndLive() {
	acct := a.selected.Peek()
	if acct == nil || acct.Live == nil || a.streamBusy(acct.ID) {
		return
	}
	a.streamNotice.Set("")
	a.streamError.Set("")
	a.streamWarning.Set("")
	a.endOpen.Set(true)
}

func (a *app) confirmEndLive() {
	acct := a.selected.Peek()
	a.endOpen.Set(false)
	if acct == nil || acct.Live == nil || a.streamBusy(acct.ID) {
		return
	}
	id := acct.ID
	c := ui.Current()
	a.streamNotice.Set("")
	a.streamError.Set("")
	a.streamWarning.Set("")
	token := a.beginOp(opStop, id)
	c.Announce(statusEnding)
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), actionTimeout)
		defer cancel()
		out, err := a.svc.StopStream(ctx, id, "")
		var accounts []store.Account
		var active string
		if err == nil {
			accounts, active, err = a.storeSnapshot()
		}
		c.Post(func() {
			a.endOp(opStop, id, token)
			if err != nil {
				if a.selectedID.Peek() == id {
					a.streamError.Set(userError(err))
				}
				return
			}
			notice := ""
			if out != nil && out.AlreadyStopped {
				notice = "Stream was already stopped."
			}
			delete(a.restoredLive, id)
			if a.selectedID.Peek() != id {
				a.refreshSelectedPointer(accounts, active)
				return
			}
			a.applyAccounts(accounts, active, id, false)
			a.reconcileStreamFields(accounts, id)
			a.streamWarning.Set("")
			a.streamError.Set("")
			a.streamNotice.Set(notice)
			c.Toast("LIVE ended.")
		})
	}()
}

func (a *app) copyURL() {
	url := a.streamURL.Peek()
	if url == "" {
		return
	}
	c := ui.Current()
	a.streamWarning.Set("")
	c.Clipboard().SetText(url)
	c.Toast("Stream URL copied.")
}

func (a *app) copyKey() {
	key := a.streamKey.Peek()
	if key == "" {
		return
	}
	c := ui.Current()
	if err := copyConcealed(key); err != nil {
		c.Clipboard().SetText(key)
		msg := "Stream key copied (concealed clipboard unavailable)."
		a.streamWarning.Set(msg)
		c.Announce(msg)
		return
	}
	a.streamWarning.Set("")
	c.Toast("Stream key copied (concealed).")
}

func (a *app) checkForUpdates() {
	if a.updateBusy.Peek() {
		return
	}
	c := ui.Current()
	a.updateNotice.Set("")
	a.updateError.Set("")
	a.updateURL.Set("")
	a.updateBusy.Set(true)
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), updateTimeout)
		defer cancel()
		release, err := a.opts.CheckUpdate(ctx, a.opts.Version)
		c.Post(func() {
			a.updateBusy.Set(false)
			if err != nil {
				a.updateError.Set(userError(err))
				return
			}
			if release == nil {
				a.updateError.Set("Update check returned no result.")
				return
			}
			if release.UpdateAvailable {
				a.updateNotice.Set(fmt.Sprintf("Update available: %s (current %s).", release.Latest, release.Current))
				a.updateURL.Set(release.URL)
				return
			}
			current := release.Current
			if current == "" {
				current = a.opts.Version
			}
			a.updateNotice.Set(fmt.Sprintf("You are up to date (%s).", current))
		})
	}()
}

func announceOutcome(c *ui.Context, msg, warn string) {
	c.Announce(msg)
	if warn != "" {
		c.Announce(warn)
	}
}

func clearString(signals ...*ui.Signal[string]) {
	for _, sig := range signals {
		sig.Set("")
	}
}
