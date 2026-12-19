package cli

import (
	"fmt"
	"strings"

	"github.com/jveko/streamlabs-tiktok-stream-key-generator/internal/store"
)

type defaultsView struct {
	Title        string `json:"title"`
	Category     string `json:"category"`
	CategoryID   string `json:"categoryId"`
	AudienceType string `json:"audienceType"`
}

func defaultsToView(d store.Defaults) defaultsView {
	return defaultsView{
		Title:        d.Title,
		Category:     d.Category,
		CategoryID:   d.CategoryID,
		AudienceType: d.AudienceType,
	}
}

func defaultsText(d defaultsView) string {
	return fmt.Sprintf("title: %s\ncategory: %s\ncategoryId: %s\naudienceType: %s\n",
		d.Title, d.Category, d.CategoryID, d.AudienceType)
}

func validConfigKey(key string) bool {
	switch key {
	case "title", "category", "categoryId", "audienceType":
		return true
	default:
		return false
	}
}

func (r *runCtx) dispatchConfig(args []string) cmdResult {
	if len(args) == 0 {
		r.command = "config"
		return cmdResult{err: usageErr("config requires a subcommand", "available: get, set, list, path")}
	}
	switch args[0] {
	case "get":
		r.command = "config.get"
		return r.cmdConfigGet(args[1:])
	case "set":
		r.command = "config.set"
		return r.cmdConfigSet(args[1:])
	case "list":
		r.command = "config.list"
		return r.cmdConfigList(args[1:])
	case "path":
		r.command = "config.path"
		return r.cmdConfigPath(args[1:])
	default:
		r.command = "config." + args[0]
		return cmdResult{err: usageErr("unknown config subcommand: "+args[0], "available: get, set, list, path")}
	}
}

func (r *runCtx) cmdConfigPath(args []string) cmdResult {
	if len(args) > 0 {
		return cmdResult{err: usageErr("config path takes no arguments", "")}
	}
	dir, err := store.ConfigDir(r.g.ConfigDir)
	if err != nil {
		return cmdResult{err: err}
	}
	return cmdResult{
		data: map[string]any{"path": dir},
		text: dir + "\n",
	}
}

func (r *runCtx) cmdConfigGet(args []string) cmdResult {
	if len(args) > 1 {
		return cmdResult{err: usageErr("config get takes at most one key", "")}
	}
	svc, err := r.service()
	if err != nil {
		return cmdResult{err: err}
	}
	acct, err := svc.ResolveAccount(r.g.Account)
	if err != nil {
		return cmdResult{err: err}
	}
	view := defaultsToView(acct.Defaults)
	if len(args) == 0 {
		return cmdResult{data: view, text: defaultsText(view)}
	}
	key := args[0]
	if !validConfigKey(key) {
		return cmdResult{err: usageErr("unknown config key: "+key, "valid keys: title, category, categoryId, audienceType")}
	}
	value := configKeyValue(view, key)
	return cmdResult{
		data: map[string]any{"key": key, "value": value},
		text: value + "\n",
	}
}

func configKeyValue(v defaultsView, key string) string {
	switch key {
	case "title":
		return v.Title
	case "category":
		return v.Category
	case "categoryId":
		return v.CategoryID
	case "audienceType":
		return v.AudienceType
	default:
		return ""
	}
}

func (r *runCtx) cmdConfigSet(args []string) cmdResult {
	if len(args) < 2 {
		return cmdResult{err: usageErr("config set requires <key> <value>", "example: sltk config set category Minecraft")}
	}
	key := args[0]
	if !validConfigKey(key) {
		return cmdResult{err: usageErr("unknown config key: "+key, "valid keys: title, category, categoryId, audienceType")}
	}
	value := strings.TrimSpace(strings.Join(args[1:], " "))
	if key == "audienceType" && value != "0" && value != "1" {
		return cmdResult{err: usageErr("audienceType must be \"0\" or \"1\"", "0 = normal, 1 = mature content")}
	}
	svc, err := r.service()
	if err != nil {
		return cmdResult{err: err}
	}
	acct, err := svc.ResolveAccount(r.g.Account)
	if err != nil {
		return cmdResult{err: err}
	}
	updated, err := svc.Store.UpdateAccount(acct.ID, func(a *store.Account) error {
		switch key {
		case "title":
			a.Defaults.Title = value
		case "category":
			a.Defaults.Category = value
			a.Defaults.CategoryID = ""
		case "categoryId":
			a.Defaults.CategoryID = value
		case "audienceType":
			a.Defaults.AudienceType = value
		}
		return nil
	})
	if err != nil {
		return cmdResult{err: err}
	}
	view := defaultsToView(updated.Defaults)
	return cmdResult{data: view, text: defaultsText(view)}
}

func (r *runCtx) cmdConfigList(args []string) cmdResult {
	if len(args) > 0 {
		return cmdResult{err: usageErr("config list takes no arguments", "")}
	}
	st, err := r.openStore()
	if err != nil {
		return cmdResult{err: err}
	}
	svc, err := r.service()
	if err != nil {
		return cmdResult{err: err}
	}
	acct, err := svc.ResolveAccount(r.g.Account)
	if err != nil {
		return cmdResult{err: err}
	}
	active, err := st.ActiveAccount()
	if err != nil {
		return cmdResult{err: err}
	}
	view := defaultsToView(acct.Defaults)
	data := map[string]any{
		"accountId":     acct.ID,
		"activeAccount": active,
		"configDir":     st.Dir(),
		"defaults":      view,
	}
	text := fmt.Sprintf("accountId: %s\nactiveAccount: %s\nconfigDir: %s\n%s", acct.ID, active, st.Dir(), defaultsText(view))
	return cmdResult{data: data, text: text}
}
