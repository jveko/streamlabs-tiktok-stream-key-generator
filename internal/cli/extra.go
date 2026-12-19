package cli

import (
	"errors"
	"fmt"
	"os"
	"runtime"
	"strings"

	"github.com/jveko/streamlabs-tiktok-stream-key-generator/internal/apperr"
	"github.com/jveko/streamlabs-tiktok-stream-key-generator/internal/buildinfo"
	"github.com/jveko/streamlabs-tiktok-stream-key-generator/internal/localtoken"
	"github.com/jveko/streamlabs-tiktok-stream-key-generator/internal/streamlabs"
)

func (r *runCtx) cmdVersion(args []string) cmdResult {
	if len(args) > 0 {
		return cmdResult{err: usageErr("version takes no arguments", "")}
	}
	data := struct {
		Version     string `json:"version"`
		GoVersion   string `json:"goVersion"`
		MyGoVersion string `json:"mygoVersion"`
		OS          string `json:"os"`
		Arch        string `json:"arch"`
	}{
		Version:     r.dep.Version,
		GoVersion:   runtime.Version(),
		MyGoVersion: buildinfo.MyGoVersion,
		OS:          runtime.GOOS,
		Arch:        runtime.GOARCH,
	}
	return cmdResult{data: data, text: "sltk " + r.dep.Version + "\n"}
}

type doctorCheck struct {
	Name   string `json:"name"`
	Status string `json:"status"`
	Detail string `json:"detail"`
}

func (r *runCtx) cmdDoctor(args []string) cmdResult {
	if len(args) > 0 {
		return cmdResult{err: usageErr("doctor takes no arguments", "")}
	}
	st, err := r.openStore()
	if err != nil {
		return cmdResult{err: err}
	}
	checks := make([]doctorCheck, 0, 7)

	// config_dir write probe
	status, detail := "ok", st.Dir()
	f, err := os.CreateTemp(st.Dir(), ".doctor-*")
	if err != nil {
		status, detail = "fail", "config directory is not writable"
	} else {
		name := f.Name()
		_, werr := f.WriteString("ok")
		cerr := f.Close()
		_ = os.Remove(name)
		if werr != nil || cerr != nil {
			status, detail = "fail", "config directory write probe failed"
		}
	}
	checks = append(checks, doctorCheck{Name: "config_dir", Status: status, Detail: detail})

	// keyring
	if r.dep.KeyringProbe == nil {
		checks = append(checks, doctorCheck{Name: "keyring", Status: "warn", Detail: "not checked"})
	} else if err := r.dep.KeyringProbe(); err != nil {
		checks = append(checks, doctorCheck{Name: "keyring", Status: "warn", Detail: err.Error()})
	} else {
		checks = append(checks, doctorCheck{Name: "keyring", Status: "ok", Detail: "available"})
	}

	// accounts + active account
	accounts, listErr := st.ListAccounts()
	activeID, activeErr := st.ActiveAccount()
	activeAccountID := ""
	if listErr != nil || activeErr != nil {
		checks = append(checks, doctorCheck{Name: "active_account", Status: "fail", Detail: "cannot read account state"})
	} else if len(accounts) == 0 {
		checks = append(checks, doctorCheck{Name: "active_account", Status: "warn", Detail: "no accounts configured"})
	} else if activeID == "" {
		checks = append(checks, doctorCheck{Name: "active_account", Status: "warn", Detail: "no active account selected"})
		if len(accounts) == 1 {
			activeAccountID = accounts[0].ID
		}
	} else {
		found := false
		for i := range accounts {
			if accounts[i].ID == activeID {
				found = true
				break
			}
		}
		if found {
			activeAccountID = activeID
			checks = append(checks, doctorCheck{Name: "active_account", Status: "ok", Detail: activeID})
		} else {
			checks = append(checks, doctorCheck{Name: "active_account", Status: "warn", Detail: "active account " + activeID + " not found"})
		}
	}

	// token for active account
	token := ""
	targetID := activeAccountID
	if listErr == nil && targetID == "" && len(accounts) == 1 {
		targetID = accounts[0].ID
	}
	switch {
	case listErr != nil:
		checks = append(checks, doctorCheck{Name: "token", Status: "fail", Detail: "cannot read accounts"})
	case targetID == "":
		checks = append(checks, doctorCheck{Name: "token", Status: "warn", Detail: "no account selected"})
	default:
		tok, terr := st.Token(targetID)
		if terr != nil {
			checks = append(checks, doctorCheck{Name: "token", Status: "fail", Detail: terr.Error()})
		} else {
			token = tok
			checks = append(checks, doctorCheck{Name: "token", Status: "ok", Detail: "token present for " + targetID})
		}
	}

	// local Streamlabs Desktop data
	dir, err := localtoken.DefaultDir()
	if err != nil {
		checks = append(checks, doctorCheck{Name: "local_streamlabs", Status: "warn", Detail: "cannot determine local data directory"})
	} else if info, statErr := os.Stat(dir); statErr == nil && info.IsDir() {
		checks = append(checks, doctorCheck{Name: "local_streamlabs", Status: "ok", Detail: dir})
	} else if os.IsNotExist(statErr) {
		checks = append(checks, doctorCheck{Name: "local_streamlabs", Status: "warn", Detail: "Streamlabs Desktop data not found"})
	} else {
		checks = append(checks, doctorCheck{Name: "local_streamlabs", Status: "warn", Detail: "Streamlabs Desktop data not accessible"})
	}

	// api reachability with active token
	if token == "" {
		checks = append(checks, doctorCheck{Name: "api", Status: "warn", Detail: "no token available"})
	} else {
		info, ierr := r.dep.NewAPI(token).Info(r.ctx)
		if ierr != nil {
			msg := "api request failed"
			var ae *apperr.Error
			if errors.As(ierr, &ae) && ae != nil {
				msg = string(ae.Code) + ": " + ae.Message
			}
			checks = append(checks, doctorCheck{Name: "api", Status: "fail", Detail: msg})
		} else if info == nil {
			checks = append(checks, doctorCheck{Name: "api", Status: "fail", Detail: "empty api response"})
		} else {
			parts := make([]string, 0, 3)
			if info.User.Username != "" {
				parts = append(parts, info.User.Username)
			}
			if info.ApplicationStatus.Status != "" {
				parts = append(parts, info.ApplicationStatus.Status)
			}
			if info.CanBeLive != nil {
				parts = append(parts, fmt.Sprintf("canBeLive=%t", *info.CanBeLive))
			}
			detail := strings.Join(parts, ", ")
			if detail == "" {
				detail = "reachable"
			}
			checks = append(checks, doctorCheck{Name: "api", Status: "ok", Detail: detail})
		}
	}

	// browser launcher
	if r.dep.OpenBrowser != nil {
		checks = append(checks, doctorCheck{Name: "browser", Status: "ok", Detail: "browser launcher available"})
	} else {
		checks = append(checks, doctorCheck{Name: "browser", Status: "warn", Detail: "browser launcher not available"})
	}

	var b strings.Builder
	failed := false
	for _, c := range checks {
		fmt.Fprintf(&b, "[%s] %s: %s\n", c.Status, c.Name, c.Detail)
		if c.Status == "fail" {
			failed = true
		}
	}
	res := cmdResult{
		data: map[string]any{"checks": checks},
		text: b.String(),
	}
	if failed {
		res.hasExit = true
		res.exit = 1
	}
	return res
}

func (r *runCtx) cmdUpdateCheck(args []string) cmdResult {
	if len(args) > 0 {
		return cmdResult{err: usageErr("update check takes no arguments", "")}
	}
	rel, err := r.dep.UpdateCheck(r.ctx, r.dep.Version)
	if err != nil {
		return cmdResult{err: err}
	}
	if rel == nil {
		return cmdResult{err: apperr.New(apperr.CodeUpstream, "update check returned no release")}
	}
	var text string
	if rel.UpdateAvailable {
		if rel.URL != "" {
			text = fmt.Sprintf("update available: %s -> %s (%s)\n", rel.Current, rel.Latest, rel.URL)
		} else {
			text = fmt.Sprintf("update available: %s -> %s\n", rel.Current, rel.Latest)
		}
	} else {
		current := rel.Current
		if current == "" {
			current = r.dep.Version
		}
		text = fmt.Sprintf("up to date (%s)\n", current)
	}
	return cmdResult{data: rel, text: text}
}

func (r *runCtx) cmdGUI(args []string) cmdResult {
	if len(args) > 0 {
		return cmdResult{err: usageErr("gui takes no positional arguments", "")}
	}
	if r.dep.RunGUI == nil {
		return cmdResult{err: apperr.New(apperr.CodeUnsupported, "gui is not available in this build")}
	}
	if err := r.dep.RunGUI(r.g.Account, r.g.ConfigDir); err != nil {
		return cmdResult{err: err}
	}
	res := cmdResult{data: map[string]any{"started": true, "account": r.g.Account}}
	if !r.g.Quiet {
		res.text = "gui started\n"
	}
	return res
}

type categoryView struct {
	FullName   string `json:"fullName"`
	GameMaskID string `json:"gameMaskId"`
	Synthetic  bool   `json:"synthetic"`
}

type categoryResolveData struct {
	FullName   string       `json:"fullName"`
	GameMaskID string       `json:"gameMaskId"`
	Synthetic  bool         `json:"synthetic"`
	Category   categoryView `json:"category"`
}

func categoryToView(c streamlabs.Category) categoryView {
	return categoryView{FullName: c.FullName, GameMaskID: c.GameMaskID, Synthetic: c.Synthetic}
}

func (r *runCtx) dispatchCategories(args []string) cmdResult {
	if len(args) == 0 {
		r.command = "categories"
		return cmdResult{err: usageErr("categories requires a subcommand", "available: search, resolve")}
	}
	switch args[0] {
	case "search":
		r.command = "categories.search"
		return r.cmdCategoriesSearch(args[1:])
	case "resolve":
		r.command = "categories.resolve"
		return r.cmdCategoriesResolve(args[1:])
	default:
		r.command = "categories." + args[0]
		return cmdResult{err: usageErr("unknown categories subcommand: "+args[0], "available: search, resolve")}
	}
}

func (r *runCtx) cmdCategoriesSearch(args []string) cmdResult {
	fs := newFlagSet("categories search")
	limit := fs.Int("limit", 0, "maximum categories")
	pos, err := parseFlags(fs, args)
	if err != nil {
		return cmdResult{err: err}
	}
	query := strings.TrimSpace(strings.Join(pos, " "))
	if query == "" {
		return cmdResult{err: usageErr("category query is required", "example: sltk categories search Minecraft")}
	}
	if *limit < 0 {
		return cmdResult{err: usageErr("--limit must be non-negative", "")}
	}
	svc, err := r.service()
	if err != nil {
		return cmdResult{err: err}
	}
	acct, err := svc.ResolveAccount(r.g.Account)
	if err != nil {
		return cmdResult{err: err}
	}
	cats, err := svc.SearchCategories(r.ctx, acct.ID, query)
	if err != nil {
		return cmdResult{err: err}
	}
	if *limit > 0 && len(cats) > *limit {
		cats = cats[:*limit]
	}
	views := make([]categoryView, 0, len(cats))
	var b strings.Builder
	for _, c := range cats {
		views = append(views, categoryToView(c))
		fmt.Fprintln(&b, c.FullName)
	}
	if len(views) == 0 {
		b.WriteString("no categories found\n")
	}
	return cmdResult{
		data: map[string]any{"query": query, "categories": views},
		text: b.String(),
	}
}

func (r *runCtx) cmdCategoriesResolve(args []string) cmdResult {
	fs := newFlagSet("categories resolve")
	limit := fs.Int("limit", 0, "maximum suggestions")
	pos, err := parseFlags(fs, args)
	if err != nil {
		return cmdResult{err: err}
	}
	if *limit < 0 {
		return cmdResult{err: usageErr("--limit must be non-negative", "")}
	}
	query := strings.TrimSpace(strings.Join(pos, " "))
	if query == "" {
		return cmdResult{err: usageErr("category name is required", "")}
	}
	svc, err := r.service()
	if err != nil {
		return cmdResult{err: err}
	}
	acct, err := svc.ResolveAccount(r.g.Account)
	if err != nil {
		return cmdResult{err: err}
	}
	cat, err := svc.ResolveCategory(r.ctx, acct.ID, query)
	if err != nil {
		if *limit > 0 {
			var ae *apperr.Error
			if errors.As(err, &ae) && ae != nil && ae.Details != nil {
				if suggestions, ok := ae.Details["suggestions"].([]string); ok && len(suggestions) > *limit {
					copied := *ae
					copied.Details = map[string]any{"suggestions": suggestions[:*limit]}
					err = &copied
				}
			}
		}
		return cmdResult{err: err}
	}
	view := categoryToView(*cat)
	data := categoryResolveData{
		FullName:   view.FullName,
		GameMaskID: view.GameMaskID,
		Synthetic:  view.Synthetic,
		Category:   view,
	}
	text := fmt.Sprintf("fullName: %s\nid: %s\n", view.FullName, view.GameMaskID)
	return cmdResult{data: data, text: text}
}
