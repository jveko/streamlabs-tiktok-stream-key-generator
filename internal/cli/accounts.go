package cli

import (
	"fmt"
	"strings"

	"github.com/jveko/streamlabs-tiktok-stream-key-generator/internal/apperr"
	"github.com/jveko/streamlabs-tiktok-stream-key-generator/internal/core"
	"github.com/jveko/streamlabs-tiktok-stream-key-generator/internal/store"
)

type accountListEntry struct {
	ID                string `json:"id"`
	Label             string `json:"label"`
	Username          string `json:"username"`
	Active            bool   `json:"active"`
	CanBeLive         *bool  `json:"canBeLive"`
	ApplicationStatus string `json:"applicationStatus"`
	Live              bool   `json:"live"`
}

type accountShow struct {
	store.Account
	Active   bool `json:"active"`
	HasToken bool `json:"hasToken"`
}

type accountCheckResult struct {
	AccountID         string        `json:"accountId"`
	Username          string        `json:"username"`
	OK                bool          `json:"ok"`
	CanBeLive         *bool         `json:"canBeLive"`
	ApplicationStatus string        `json:"applicationStatus"`
	Error             *apperr.Error `json:"error,omitempty"`
}

func (r *runCtx) dispatchAccounts(args []string) cmdResult {
	if len(args) == 0 {
		r.command = "accounts"
		return cmdResult{err: usageErr("accounts requires a subcommand", "available: list, show, use, rename, remove, check")}
	}
	switch args[0] {
	case "list":
		r.command = "accounts.list"
		return r.cmdAccountsList(args[1:])
	case "show":
		r.command = "accounts.show"
		return r.cmdAccountsShow(args[1:])
	case "use":
		r.command = "accounts.use"
		return r.cmdAccountsUse(args[1:])
	case "rename":
		r.command = "accounts.rename"
		return r.cmdAccountsRename(args[1:])
	case "remove":
		r.command = "accounts.remove"
		return r.cmdAccountsRemove(args[1:])
	case "check":
		r.command = "accounts.check"
		return r.cmdAccountsCheck(args[1:])
	default:
		r.command = "accounts." + args[0]
		return cmdResult{err: usageErr("unknown accounts subcommand: "+args[0], "available: list, show, use, rename, remove, check")}
	}
}

func (r *runCtx) cmdAccountsList(args []string) cmdResult {
	if len(args) > 0 {
		return cmdResult{err: usageErr("accounts list takes no positional arguments", "")}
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
	entries := make([]accountListEntry, 0, len(accounts))
	var b strings.Builder
	for i := range accounts {
		a := &accounts[i]
		entry := accountListEntry{
			ID:                a.ID,
			Label:             a.Label,
			Username:          a.Identity.Username,
			Active:            activeID != "" && a.ID == activeID,
			CanBeLive:         a.Eligibility.CanBeLive,
			ApplicationStatus: a.Eligibility.ApplicationStatus,
			Live:              a.Live != nil,
		}
		entries = append(entries, entry)
		marker := " "
		if entry.Active {
			marker = "*"
		}
		line := marker + " " + a.ID
		if a.Identity.Username != "" {
			line += " " + a.Identity.Username
		}
		if a.Label != "" {
			line += " (" + a.Label + ")"
		}
		if entry.Live {
			line += " live"
		}
		b.WriteString(line + "\n")
	}
	if len(entries) == 0 {
		b.WriteString("no accounts\n")
	}
	return cmdResult{
		data: map[string]any{"activeAccount": activeID, "accounts": entries},
		text: b.String(),
	}
}

func (r *runCtx) buildAccountShow(acct *store.Account) (accountShow, error) {
	st, err := r.openStore()
	if err != nil {
		return accountShow{}, err
	}
	copied := *acct
	if copied.Live != nil {
		live := *copied.Live
		live.Key = ""
		copied.Live = &live
	}
	activeID, err := st.ActiveAccount()
	if err != nil {
		return accountShow{}, err
	}
	_, tokErr := st.Token(acct.ID)
	return accountShow{
		Account:  copied,
		Active:   activeID != "" && activeID == acct.ID,
		HasToken: tokErr == nil,
	}, nil
}

func accountShowText(a accountShow) string {
	var b strings.Builder
	fmt.Fprintf(&b, "id: %s\n", a.ID)
	if a.Label != "" {
		fmt.Fprintf(&b, "label: %s\n", a.Label)
	}
	if a.Identity.Username != "" {
		fmt.Fprintf(&b, "username: %s\n", a.Identity.Username)
	}
	fmt.Fprintf(&b, "active: %t\n", a.Active)
	fmt.Fprintf(&b, "hasToken: %t\n", a.HasToken)
	if a.Eligibility.CanBeLive != nil {
		fmt.Fprintf(&b, "canBeLive: %t\n", *a.Eligibility.CanBeLive)
	}
	if a.Eligibility.ApplicationStatus != "" {
		fmt.Fprintf(&b, "applicationStatus: %s\n", a.Eligibility.ApplicationStatus)
	}
	if a.Live != nil {
		fmt.Fprintf(&b, "live: true\n")
		fmt.Fprintf(&b, "streamId: %s\n", a.Live.StreamID)
		fmt.Fprintf(&b, "rtmp: %s\n", a.Live.RTMP)
	} else {
		fmt.Fprintf(&b, "live: false\n")
	}
	return b.String()
}

func (r *runCtx) cmdAccountsShow(args []string) cmdResult {
	if len(args) > 1 {
		return cmdResult{err: usageErr("accounts show takes at most one selector", "")}
	}
	selector := ""
	if len(args) == 1 {
		selector = args[0]
	} else {
		selector = r.g.Account
	}
	svc, err := r.service()
	if err != nil {
		return cmdResult{err: err}
	}
	acct, err := svc.ResolveAccount(selector)
	if err != nil {
		return cmdResult{err: err}
	}
	show, err := r.buildAccountShow(acct)
	if err != nil {
		return cmdResult{err: err}
	}
	return cmdResult{data: show, text: accountShowText(show)}
}

func (r *runCtx) cmdAccountsUse(args []string) cmdResult {
	if len(args) != 1 || strings.TrimSpace(args[0]) == "" {
		return cmdResult{err: usageErr("accounts use requires a selector", "selector may be an id, label, or username")}
	}
	svc, err := r.service()
	if err != nil {
		return cmdResult{err: err}
	}
	acct, err := svc.ResolveAccount(args[0])
	if err != nil {
		return cmdResult{err: err}
	}
	if err := svc.Store.SetActiveAccount(acct.ID); err != nil {
		return cmdResult{err: err}
	}
	return cmdResult{
		data: map[string]any{"activeAccount": acct.ID},
		text: "active account: " + acct.ID + "\n",
	}
}

func (r *runCtx) cmdAccountsRename(args []string) cmdResult {
	if len(args) < 2 {
		return cmdResult{err: usageErr("accounts rename requires <selector> <label>", "")}
	}
	selector := args[0]
	label := strings.TrimSpace(strings.Join(args[1:], " "))
	if label == "" {
		return cmdResult{err: usageErr("label is required", "")}
	}
	svc, err := r.service()
	if err != nil {
		return cmdResult{err: err}
	}
	acct, err := svc.ResolveAccount(selector)
	if err != nil {
		return cmdResult{err: err}
	}
	updated, err := svc.Store.UpdateAccount(acct.ID, func(a *store.Account) error {
		a.Label = label
		return nil
	})
	if err != nil {
		return cmdResult{err: err}
	}
	show, err := r.buildAccountShow(updated)
	if err != nil {
		return cmdResult{err: err}
	}
	return cmdResult{data: show, text: accountShowText(show)}
}

func (r *runCtx) cmdAccountsRemove(args []string) cmdResult {
	fs := newFlagSet("accounts remove")
	force := fs.Bool("force", false, "remove even if live")
	pos, err := parseFlags(fs, args)
	if err != nil {
		return cmdResult{err: err}
	}
	if len(pos) != 1 || strings.TrimSpace(pos[0]) == "" {
		return cmdResult{err: usageErr("accounts remove requires a selector", "")}
	}
	svc, err := r.service()
	if err != nil {
		return cmdResult{err: err}
	}
	acct, err := svc.ResolveAccount(pos[0])
	if err != nil {
		return cmdResult{err: err}
	}
	if err := r.confirm("Remove account "+acct.ID+"?", map[string]any{"action": "accounts.remove", "accountId": acct.ID}); err != nil {
		return cmdResult{err: err}
	}
	if err := svc.DeleteAccount(acct.ID, *force); err != nil {
		return cmdResult{err: err}
	}
	return cmdResult{
		data: map[string]any{"removed": acct.ID},
		text: "Removed " + acct.ID + "\n",
	}
}

func (r *runCtx) cmdAccountsCheck(args []string) cmdResult {
	fs := newFlagSet("accounts check")
	pos, err := parseFlags(fs, args)
	if err != nil {
		return cmdResult{err: err}
	}
	svc, err := r.service()
	if err != nil {
		return cmdResult{err: err}
	}

	ordered := make([]accountCheckResult, 0, max(1, len(pos)))
	if len(pos) == 0 {
		acct, err := svc.ResolveAccount(r.g.Account)
		if err != nil {
			return cmdResult{err: err}
		}
		ordered = append(ordered, r.checkOneAccount(svc, acct))
	} else {
		for _, sel := range pos {
			acct, err := svc.ResolveAccount(sel)
			if err != nil {
				ae, _ := mapError(err)
				ordered = append(ordered, accountCheckResult{AccountID: sel, Error: ae})
				continue
			}
			ordered = append(ordered, r.checkOneAccount(svc, acct))
		}
	}

	var b strings.Builder
	var authErr, netErr, firstErr *apperr.Error
	for _, res := range ordered {
		if res.OK {
			can := "unknown"
			if res.CanBeLive != nil {
				can = fmt.Sprintf("%t", *res.CanBeLive)
			}
			fmt.Fprintf(&b, "ok %s %s canBeLive=%s\n", res.AccountID, res.Username, can)
			continue
		}
		fmt.Fprintf(&b, "fail %s: %s\n", res.AccountID, errorMessage(res.Error))
		if res.Error == nil {
			continue
		}
		switch res.Error.Code {
		case apperr.CodeInvalidToken, apperr.CodeAuthRequired, apperr.CodeNoTikTokLink:
			if authErr == nil {
				authErr = res.Error
			}
		case apperr.CodeNetwork, apperr.CodeUpstream, apperr.CodeRateLimited:
			if netErr == nil {
				netErr = res.Error
			}
		}
		if firstErr == nil {
			firstErr = res.Error
		}
	}
	pick := authErr
	if pick == nil {
		pick = netErr
	}
	if pick == nil {
		pick = firstErr
	}
	if pick != nil {
		copied := *pick
		copied.Details = map[string]any{"results": ordered}
		return cmdResult{err: &copied}
	}
	return cmdResult{
		data: map[string]any{"results": ordered},
		text: b.String(),
	}
}

func (r *runCtx) checkOneAccount(svc *core.Service, acct *store.Account) accountCheckResult {
	updated, err := svc.RefreshAccount(r.ctx, acct.ID)
	if err != nil {
		ae, _ := mapError(err)
		return accountCheckResult{
			AccountID: acct.ID,
			Username:  acct.Identity.Username,
			Error:     ae,
		}
	}
	return accountCheckResult{
		AccountID:         updated.ID,
		Username:          updated.Identity.Username,
		OK:                true,
		CanBeLive:         updated.Eligibility.CanBeLive,
		ApplicationStatus: updated.Eligibility.ApplicationStatus,
	}
}

func errorMessage(err error) string {
	if err == nil {
		return "error"
	}
	ae, _ := mapError(err)
	return ae.Message
}
