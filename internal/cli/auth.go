package cli

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"fmt"
	"io"
	"os"
	"strings"
	"time"

	"github.com/jveko/streamlabs-tiktok-stream-key-generator/internal/apperr"
	"github.com/jveko/streamlabs-tiktok-stream-key-generator/internal/auth"
	"github.com/jveko/streamlabs-tiktok-stream-key-generator/internal/core"
	"github.com/jveko/streamlabs-tiktok-stream-key-generator/internal/localtoken"
	"github.com/jveko/streamlabs-tiktok-stream-key-generator/internal/store"
)

const (
	defaultLoginTimeout = 5 * time.Minute
	maxTokenInput       = 64 * 1024
)

func (r *runCtx) dispatchAuth(args []string) cmdResult {
	if len(args) == 0 {
		r.command = "auth"
		return cmdResult{err: usageErr("auth requires a subcommand", "available: login, add, import-local, status, logout")}
	}
	switch args[0] {
	case "login":
		r.command = "auth.login"
		return r.cmdAuthLogin(args[1:])
	case "add":
		r.command = "auth.add"
		return r.cmdAuthAdd(args[1:])
	case "import-local":
		r.command = "auth.import-local"
		return r.cmdAuthImportLocal(args[1:])
	case "status":
		r.command = "auth.status"
		return r.cmdAuthStatus(args[1:])
	case "logout":
		r.command = "auth.logout"
		return r.cmdAuthLogout(args[1:])
	default:
		r.command = "auth." + args[0]
		return cmdResult{err: usageErr("unknown auth subcommand: "+args[0], "available: login, add, import-local, status, logout")}
	}
}

func (r *runCtx) authConfig() auth.Config {
	return auth.Config{BaseURL: r.dep.AuthBaseURL, OpenBrowser: r.dep.OpenBrowser}
}

func (r *runCtx) loginTimeout() time.Duration {
	if r.g.Timeout > 0 {
		return r.g.Timeout
	}
	return defaultLoginTimeout
}

func (r *runCtx) addedAccountResult(added *core.AddedAccount) cmdResult {
	warnings := added.Warnings
	if warnings == nil {
		warnings = []apperr.Warning{}
	}
	active := false
	if st, err := r.openStore(); err == nil {
		if id, err := st.ActiveAccount(); err == nil && id == added.Account.ID {
			active = true
		}
	}
	verb := "added"
	if !added.Created {
		verb = "updated"
	}
	var b strings.Builder
	fmt.Fprintf(&b, "%s account %s\n", verb, added.Account.ID)
	if added.Account.Identity.Username != "" {
		fmt.Fprintf(&b, "username: %s\n", added.Account.Identity.Username)
	}
	if added.Account.Label != "" {
		fmt.Fprintf(&b, "label: %s\n", added.Account.Label)
	}
	if active {
		b.WriteString("active: true\n")
	}
	return cmdResult{data: added, warnings: warnings, text: b.String()}
}

func (r *runCtx) addLoginAccount(ctx context.Context, res *auth.ExchangeResult, label string, use bool) cmdResult {
	if res == nil {
		return cmdResult{err: apperr.New(apperr.CodeInternal, "login returned no credentials")}
	}
	svc, err := r.service()
	if err != nil {
		return cmdResult{err: err}
	}
	added, err := svc.AddAccount(ctx, res.Token, core.AddOptions{
		Label:            label,
		Source:           "web_login",
		PlatformID:       res.PlatformID,
		PlatformUsername: res.PlatformUsername,
		MakeActive:       use,
	})
	if err != nil {
		return cmdResult{err: err}
	}
	return r.addedAccountResult(added)
}

func (r *runCtx) cmdAuthLogin(args []string) cmdResult {
	fs := newFlagSet("auth login")
	noBrowser := fs.Bool("no-browser", false, "print URL instead of opening browser")
	manual := fs.Bool("manual", false, "manual authorization code exchange")
	code := fs.String("code", "", "authorization code for --manual")
	loginID := fs.String("login-id", "", "pending login id to wait for")
	wait := fs.Bool("wait", false, "wait for detached login")
	detach := fs.Bool("detach", false, "detach login helper")
	callbackPort := fs.Int("callback-port", 0, "loopback callback port")
	label := fs.String("label", "", "account label")
	use := fs.Bool("use", false, "make account active")
	pos, err := parseFlags(fs, args)
	if err != nil {
		return cmdResult{err: err}
	}
	if len(pos) > 0 {
		return cmdResult{err: usageErr("auth login takes no positional arguments", "")}
	}
	if *callbackPort < 0 || *callbackPort > 65535 {
		return cmdResult{err: usageErr("--callback-port must be between 1 and 65535", "")}
	}
	if *manual && (*detach || *loginID != "" || *wait) {
		return cmdResult{err: usageErr("--manual cannot be combined with --detach, --wait, or --login-id", "")}
	}
	if *detach && *loginID != "" {
		return cmdResult{err: usageErr("--detach cannot be combined with --login-id", "")}
	}
	if *wait && *loginID == "" {
		return cmdResult{err: usageErr("--wait requires --login-id", "")}
	}
	if *loginID != "" && !*wait {
		return cmdResult{err: usageErr("--login-id requires --wait", "")}
	}

	switch {
	case *wait:
		return r.authLoginWait(*loginID)
	case *detach:
		return r.authLoginDetach(*callbackPort, *label, *use)
	case *manual:
		return r.authLoginManual(*code, *callbackPort, *label, *use)
	default:
		return r.cmdAuthLoginForeground(*noBrowser, *callbackPort, *label, *use)
	}
}

func (r *runCtx) logLoginURL(u string) {
	fmt.Fprintf(r.stderr, "Open this URL to sign in:\n%s\n", u)
}

func (r *runCtx) cmdAuthLoginForeground(noBrowser bool, callbackPort int, label string, use bool) cmdResult {
	useBrowser := !noBrowser && r.dep.IsTTY && !r.g.JSON && !r.g.NDJSON
	cfg := r.authConfig()
	opts := auth.LoginOptions{
		Timeout:      r.loginTimeout(),
		CallbackPort: callbackPort,
		NoBrowser:    !useBrowser,
		OnURL: func(u string) {
			r.logLoginURL(u)
			r.emitEvent("login.url", map[string]any{"url": u})
		},
	}
	res, err := r.dep.Login(r.ctx, cfg, opts)
	if err != nil {
		return cmdResult{err: err}
	}
	return r.addLoginAccount(r.ctx, res, label, use)
}

func (r *runCtx) authLoginManual(code string, callbackPort int, label string, use bool) cmdResult {
	pkce, err := auth.NewPKCE()
	if err != nil {
		return cmdResult{err: apperr.New(apperr.CodeInternal, "failed to generate PKCE parameters")}
	}
	state, err := auth.GenerateState()
	if err != nil {
		return cmdResult{err: apperr.New(apperr.CodeInternal, "failed to generate login state")}
	}
	port := callbackPort
	if port <= 0 {
		port, err = auth.FreePort()
		if err != nil {
			return cmdResult{err: err}
		}
	}
	loginURL := auth.AuthURL(r.dep.AuthBaseURL, port, pkce.Challenge, state)
	r.logLoginURL(loginURL)
	r.emitEvent("login.url", map[string]any{"url": loginURL})

	code = strings.TrimSpace(code)
	if code == "" {
		if !r.dep.IsTTY {
			return cmdResult{err: usageErr("authorization code is required", "pass --code <code> or run on a TTY")}
		}
		_, _ = fmt.Fprint(r.stderr, "Enter authorization code: ")
		code = readInputLine(r.dep.Stdin)
		if code == "" {
			return cmdResult{err: usageErr("authorization code is required", "pass --code <code>")}
		}
	}
	cfg := r.authConfig()
	res, err := r.dep.Exchange(r.ctx, cfg, code, pkce.Verifier)
	if err != nil {
		return cmdResult{err: err}
	}
	return r.addLoginAccount(r.ctx, res, label, use)
}

func randomLoginID() (string, error) {
	raw := make([]byte, 8)
	if _, err := rand.Read(raw); err != nil {
		return "", apperr.New(apperr.CodeInternal, "failed to generate login id")
	}
	return hex.EncodeToString(raw), nil
}

func (r *runCtx) authLoginDetach(callbackPort int, label string, use bool) cmdResult {
	loginID, err := randomLoginID()
	if err != nil {
		return cmdResult{err: err}
	}
	pkce, err := auth.NewPKCE()
	if err != nil {
		return cmdResult{err: apperr.New(apperr.CodeInternal, "failed to generate PKCE parameters")}
	}
	state, err := auth.GenerateState()
	if err != nil {
		return cmdResult{err: apperr.New(apperr.CodeInternal, "failed to generate login state")}
	}
	port := callbackPort
	if port <= 0 {
		port, err = auth.FreePort()
		if err != nil {
			return cmdResult{err: err}
		}
	}
	loginURL := auth.AuthURL(r.dep.AuthBaseURL, port, pkce.Challenge, state)
	expiresAt := r.dep.Now().Add(r.loginTimeout()).UTC().Format(time.RFC3339)
	st, err := r.openStore()
	if err != nil {
		return cmdResult{err: err}
	}
	pending := &store.PendingLogin{
		LoginID:      loginID,
		Verifier:     pkce.Verifier,
		State:        state,
		CallbackPort: port,
		URL:          loginURL,
		ExpiresAt:    expiresAt,
		Status:       "pending",
		Label:        label,
		Use:          use,
	}
	if err := st.SavePendingLogin(pending); err != nil {
		return cmdResult{err: err}
	}
	if err := r.dep.StartDetached(loginID, st.Dir()); err != nil {
		pending.Status = "failed"
		pending.ErrorCode = string(apperr.CodeInternal)
		pending.ErrorMessage = "failed to start detached login helper"
		_ = st.SavePendingLogin(pending)
		return cmdResult{err: apperr.New(apperr.CodeInternal, "failed to start detached login helper")}
	}
	r.logLoginURL(loginURL)
	r.emitEvent("login.url", map[string]any{"url": loginURL, "loginId": loginID})

	hint := "run sltk auth login --wait --login-id " + loginID + " --json"
	data := struct {
		Status       string `json:"status"`
		LoginID      string `json:"loginId"`
		URL          string `json:"url"`
		CallbackPort int    `json:"callbackPort"`
		ExpiresAt    string `json:"expiresAt"`
		Hint         string `json:"hint"`
	}{
		Status:       "pending",
		LoginID:      loginID,
		URL:          loginURL,
		CallbackPort: port,
		ExpiresAt:    expiresAt,
		Hint:         hint,
	}
	text := fmt.Sprintf("login pending: %s\nurl: %s\ncallbackPort: %d\nexpiresAt: %s\nhint: %s\n",
		loginID, loginURL, port, expiresAt, hint)
	return cmdResult{data: data, text: text, exit: 9, hasExit: true}
}

type loginWaitData struct {
	Status    string         `json:"status"`
	LoginID   string         `json:"loginId"`
	AccountID string         `json:"accountId"`
	Account   *store.Account `json:"account"`
}

func (r *runCtx) authLoginWait(loginID string) cmdResult {
	st, err := r.openStore()
	if err != nil {
		return cmdResult{err: err}
	}
	start := r.dep.Now()
	defaultExpiry := start.Add(defaultLoginTimeout)
	for {
		p, err := st.GetPendingLogin(loginID)
		if err != nil {
			return cmdResult{err: err}
		}
		switch p.Status {
		case "succeeded":
			svc, err := r.service()
			if err != nil {
				return cmdResult{err: err}
			}
			acct, err := svc.Store.GetAccount(p.AccountID)
			if err != nil {
				return cmdResult{err: err}
			}
			data := loginWaitData{
				Status:    "succeeded",
				LoginID:   loginID,
				AccountID: acct.ID,
				Account:   acct,
			}
			text := fmt.Sprintf("logged in as %s (%s)\n", acct.Identity.Username, acct.ID)
			if acct.Identity.Username == "" {
				text = fmt.Sprintf("logged in: %s\n", acct.ID)
			}
			return cmdResult{data: data, text: text}
		case "failed", "error":
			code := apperr.Code(p.ErrorCode)
			if code == "" {
				code = apperr.CodeAuthRequired
			}
			msg := p.ErrorMessage
			if msg == "" {
				msg = "login failed"
			}
			return cmdResult{err: apperr.New(code, msg)}
		case "", "pending":
			expires := defaultExpiry
			if p.ExpiresAt != "" {
				if parsed, perr := time.Parse(time.RFC3339, p.ExpiresAt); perr == nil {
					expires = parsed
				}
			}
			if !r.dep.Now().Before(expires) {
				e := apperr.New(apperr.CodeTimeout, "login expired")
				e.Hint = "run sltk auth login again"
				return cmdResult{err: e}
			}
		default:
			return cmdResult{err: apperr.New(apperr.CodeInternal, "unknown pending login status: "+p.Status)}
		}
		timer := time.NewTimer(r.dep.PollInterval)
		select {
		case <-r.ctx.Done():
			timer.Stop()
			return cmdResult{err: r.ctx.Err()}
		case <-timer.C:
		}
	}
}

func (r *runCtx) cmdAuthHelper(args []string) cmdResult {
	fail := func(err error, hasExit bool) cmdResult {
		res := cmdResult{err: err}
		if hasExit {
			res.hasExit = true
			res.exit = 1
		}
		return res
	}
	if len(args) != 1 || strings.TrimSpace(args[0]) == "" {
		return fail(usageErr("__auth-helper requires a login id", ""), true)
	}
	loginID := args[0]
	st, err := r.openStore()
	if err != nil {
		return fail(err, true)
	}
	pending, err := st.GetPendingLogin(loginID)
	if err != nil {
		return fail(err, true)
	}
	failPending := func(err error) cmdResult {
		ae, _ := mapError(err)
		pending.Status = "failed"
		pending.ErrorCode = string(ae.Code)
		pending.ErrorMessage = ae.Message
		_ = st.SavePendingLogin(pending)
		return fail(err, true)
	}

	expires := r.dep.Now().Add(defaultLoginTimeout)
	if pending.ExpiresAt != "" {
		if parsed, perr := time.Parse(time.RFC3339, pending.ExpiresAt); perr == nil {
			expires = parsed
		}
	}
	if !r.dep.Now().Before(expires) {
		return failPending(apperr.New(apperr.CodeTimeout, "login expired"))
	}

	cb, err := auth.StartCallback(pending.CallbackPort, pending.State)
	if err != nil {
		return failPending(err)
	}
	defer cb.Close()

	remaining := expires.Sub(r.dep.Now())
	if remaining <= 0 {
		return failPending(apperr.New(apperr.CodeTimeout, "login expired"))
	}
	waitCtx, cancel := context.WithTimeout(r.ctx, remaining)
	defer cancel()
	code, err := cb.Wait(waitCtx)
	if err != nil {
		return failPending(err)
	}
	res, err := r.dep.Exchange(waitCtx, r.authConfig(), code, pending.Verifier)
	if err != nil {
		return failPending(err)
	}
	svc, err := r.service()
	if err != nil {
		return failPending(err)
	}
	added, err := svc.AddAccount(waitCtx, res.Token, core.AddOptions{
		Label:            pending.Label,
		Source:           "web_login",
		PlatformID:       res.PlatformID,
		PlatformUsername: res.PlatformUsername,
		MakeActive:       pending.Use,
	})
	if err != nil {
		return failPending(err)
	}
	pending.Status = "succeeded"
	pending.AccountID = added.Account.ID
	pending.ErrorCode = ""
	pending.ErrorMessage = ""
	if err := st.SavePendingLogin(pending); err != nil {
		return fail(err, true)
	}
	return cmdResult{silent: true}
}

func readTokenInput(r io.Reader) (string, error) {
	data, err := io.ReadAll(io.LimitReader(r, maxTokenInput+1))
	if err != nil {
		return "", usageErr("cannot read token input", "")
	}
	if len(data) > maxTokenInput {
		return "", usageErr("token input exceeds 64 KiB", "")
	}
	return strings.TrimSpace(string(data)), nil
}

func (r *runCtx) cmdAuthAdd(args []string) cmdResult {
	fs := newFlagSet("auth add")
	tokenFile := fs.String("token-file", "-", "file containing token, or - for stdin")
	label := fs.String("label", "", "account label")
	use := fs.Bool("use", false, "make account active")
	pos, err := parseFlags(fs, args)
	if err != nil {
		return cmdResult{err: err}
	}
	if len(pos) > 0 {
		return cmdResult{err: usageErr("auth add takes no positional arguments", "pass --token-file or pipe the token on stdin")}
	}
	var reader io.Reader
	if *tokenFile == "-" || *tokenFile == "" {
		reader = r.dep.Stdin
	} else {
		f, err := os.Open(*tokenFile)
		if err != nil {
			return cmdResult{err: usageErr("cannot read token file", "check the path passed to --token-file")}
		}
		defer f.Close()
		reader = f
	}
	token, err := readTokenInput(reader)
	if err != nil {
		return cmdResult{err: err}
	}
	if token == "" {
		return cmdResult{err: usageErr("token is required", "pipe a token on stdin or pass --token-file PATH")}
	}
	svc, err := r.service()
	if err != nil {
		return cmdResult{err: err}
	}
	added, err := svc.AddAccount(r.ctx, token, core.AddOptions{
		Label:      *label,
		Source:     "token",
		MakeActive: *use,
	})
	if err != nil {
		return cmdResult{err: err}
	}
	return r.addedAccountResult(added)
}

func (r *runCtx) cmdAuthImportLocal(args []string) cmdResult {
	fs := newFlagSet("auth import-local")
	path := fs.String("path", "", "leveldb directory or glob")
	use := fs.Bool("use", false, "make first imported account active")
	pos, err := parseFlags(fs, args)
	if err != nil {
		return cmdResult{err: err}
	}
	if len(pos) > 0 {
		return cmdResult{err: usageErr("auth import-local takes no positional arguments", "")}
	}
	patterns, err := localtoken.PatternsForPath(strings.TrimSpace(*path))
	if err != nil {
		ae, _ := mapError(err)
		if ae.Code != apperr.CodeUsage {
			ae = usageErr("invalid --path: "+ae.Message, "")
		}
		return cmdResult{err: ae}
	}
	svc, err := r.service()
	if err != nil {
		return cmdResult{err: err}
	}
	result, err := svc.ImportLocal(r.ctx, core.ImportOptions{Patterns: patterns, Use: *use})
	if err != nil {
		return cmdResult{err: err}
	}
	warnings := []apperr.Warning{}
	if result.FilesScanned == 0 {
		warnings = append(warnings, apperr.Warning{
			Code:    "no_local_data",
			Message: "no Streamlabs Desktop token files found",
		})
	}
	var b strings.Builder
	fmt.Fprintf(&b, "filesScanned: %d\ncandidates: %d\nadded: %d\ninvalid: %d\n",
		result.FilesScanned, result.Candidates, len(result.Added), len(result.Invalid))
	for _, a := range result.Added {
		fmt.Fprintf(&b, "added %s\n", a.Account.ID)
	}
	for _, inv := range result.Invalid {
		fmt.Fprintf(&b, "invalid (%s): %s\n", inv.Code, inv.Message)
	}
	res := cmdResult{data: result, warnings: warnings, text: b.String()}
	if len(result.Added) == 0 && len(result.Invalid) > 0 {
		res.hasExit = true
		res.exit = exitCodeForCode(result.Invalid[0].Code)
		if res.exit == 0 {
			res.exit = 1
		}
	}
	return res
}

type authStatusAccount struct {
	ID           string `json:"id"`
	Label        string `json:"label"`
	Username     string `json:"username"`
	Active       bool   `json:"active"`
	TokenPresent bool   `json:"tokenPresent"`
	Live         bool   `json:"live"`
}

func authStatusEntry(a *store.Account, activeID string, tokenPresent bool) authStatusAccount {
	return authStatusAccount{
		ID:           a.ID,
		Label:        a.Label,
		Username:     a.Identity.Username,
		Active:       activeID != "" && a.ID == activeID,
		TokenPresent: tokenPresent,
		Live:         a.Live != nil,
	}
}

func authStatusResult(activeID string, entries []authStatusAccount, includeHeader bool) cmdResult {
	var b strings.Builder
	if includeHeader {
		fmt.Fprintf(&b, "activeAccount: %s\n", activeID)
	}
	for _, entry := range entries {
		marker := " "
		if entry.Active {
			marker = "*"
		}
		fmt.Fprintf(&b, "%s %s %s token=%t live=%t\n", marker, entry.ID, entry.Username, entry.TokenPresent, entry.Live)
	}
	return cmdResult{
		data: map[string]any{"activeAccount": activeID, "accounts": entries},
		text: b.String(),
	}
}

func (r *runCtx) cmdAuthStatus(args []string) cmdResult {
	fs := newFlagSet("auth status")
	all := fs.Bool("all", false, "check every account")
	pos, err := parseFlags(fs, args)
	if err != nil {
		return cmdResult{err: err}
	}
	if len(pos) > 0 {
		return cmdResult{err: usageErr("auth status takes no positional arguments", "")}
	}
	st, err := r.openStore()
	if err != nil {
		return cmdResult{err: err}
	}
	accounts, err := st.ListAccounts()
	if err != nil {
		return cmdResult{err: err}
	}
	activeID, err := st.ActiveAccount()
	if err != nil {
		return cmdResult{err: err}
	}

	if *all {
		entries := make([]authStatusAccount, 0, len(accounts))
		activeExists := false
		activeHasToken := false
		for i := range accounts {
			a := &accounts[i]
			_, tokErr := st.Token(a.ID)
			tokPresent := tokErr == nil
			entry := authStatusEntry(a, activeID, tokPresent)
			entries = append(entries, entry)
			if entry.Active {
				activeExists = true
				activeHasToken = tokPresent
			}
		}
		var problem string
		switch {
		case len(accounts) == 0:
			problem = "no accounts configured"
		case activeID == "":
			problem = "no active account selected"
		case !activeExists:
			problem = "active account " + activeID + " not found"
		case !activeHasToken:
			problem = "no token for active account " + activeID
		}
		if problem != "" {
			e := apperr.New(apperr.CodeAuthRequired, problem)
			e.Hint = "run sltk auth login to add an account"
			e.Details = map[string]any{"accounts": entries}
			return cmdResult{err: e}
		}
		return authStatusResult(activeID, entries, true)
	}

	// Default: report only the selected/active account. Selection follows
	// --account > SLOBS_TIKTOK_ACCOUNT > stored active > sole account.
	if len(accounts) == 0 {
		e := apperr.New(apperr.CodeAuthRequired, "no accounts configured")
		e.Hint = "run sltk auth login to add an account"
		e.Details = map[string]any{"accounts": []authStatusAccount{}}
		return cmdResult{err: e}
	}
	svc, err := r.service()
	if err != nil {
		return cmdResult{err: err}
	}
	target, err := svc.ResolveAccount(r.g.Account)
	if err != nil {
		return cmdResult{err: err}
	}
	_, tokErr := st.Token(target.ID)
	tokPresent := tokErr == nil
	entries := []authStatusAccount{authStatusEntry(target, activeID, tokPresent)}
	if !tokPresent {
		e := apperr.New(apperr.CodeAuthRequired, "no token for account "+target.ID)
		e.Hint = "run sltk auth login to add an account"
		e.Details = map[string]any{"accounts": entries}
		return cmdResult{err: e}
	}
	return authStatusResult(activeID, entries, false)
}

func (r *runCtx) cmdAuthLogout(args []string) cmdResult {
	fs := newFlagSet("auth logout")
	all := fs.Bool("all", false, "remove all accounts")
	force := fs.Bool("force", false, "remove accounts even if live")
	pos, err := parseFlags(fs, args)
	if err != nil {
		return cmdResult{err: err}
	}
	if len(pos) > 0 {
		return cmdResult{err: usageErr("auth logout takes no positional arguments", "")}
	}
	svc, err := r.service()
	if err != nil {
		return cmdResult{err: err}
	}
	if *all {
		accounts, err := svc.Store.ListAccounts()
		if err != nil {
			return cmdResult{err: err}
		}
		ids := make([]string, 0, len(accounts))
		for i := range accounts {
			ids = append(ids, accounts[i].ID)
			if !*force && accounts[i].Live != nil {
				e := apperr.New(apperr.CodeStateConflict, "account "+accounts[i].ID+" has an active stream")
				e.Hint = "stop the stream first or pass --force"
				e.Details = map[string]any{"accountId": accounts[i].ID}
				return cmdResult{err: e}
			}
		}
		if err := r.confirm("Log out all accounts?", map[string]any{"action": "auth.logout", "all": true, "accounts": ids}); err != nil {
			return cmdResult{err: err}
		}
		removed := make([]string, 0, len(ids))
		for _, id := range ids {
			if err := svc.DeleteAccount(id, *force); err != nil {
				return cmdResult{err: err}
			}
			removed = append(removed, id)
		}
		var b strings.Builder
		for _, id := range removed {
			fmt.Fprintf(&b, "Logged out %s\n", id)
		}
		if len(removed) == 0 {
			b.WriteString("no accounts\n")
		}
		return cmdResult{data: map[string]any{"removed": removed}, text: b.String()}
	}
	acct, err := svc.ResolveAccount(r.g.Account)
	if err != nil {
		return cmdResult{err: err}
	}
	if err := r.confirm("Log out "+acct.ID+"?", map[string]any{"action": "auth.logout", "accountId": acct.ID}); err != nil {
		return cmdResult{err: err}
	}
	if err := svc.DeleteAccount(acct.ID, *force); err != nil {
		return cmdResult{err: err}
	}
	return cmdResult{
		data: map[string]any{"removed": acct.ID},
		text: "Logged out " + acct.ID + "\n",
	}
}
