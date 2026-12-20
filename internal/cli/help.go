package cli

import (
	"encoding/json"
	"fmt"
	"strings"
)

type flagDesc struct {
	Name        string `json:"name"`
	Description string `json:"description"`
	TakesValue  bool   `json:"takesValue,omitempty"`
}

type commandDesc struct {
	Name        string        `json:"name"`
	Description string        `json:"description"`
	Usage       string        `json:"usage,omitempty"`
	Flags       []flagDesc    `json:"flags,omitempty"`
	Commands    []commandDesc `json:"commands,omitempty"`
}

type envDesc struct {
	Name        string `json:"name"`
	Description string `json:"description"`
}

type helpData struct {
	Name        string            `json:"name"`
	Version     string            `json:"version"`
	Commands    []commandDesc     `json:"commands"`
	GlobalFlags []flagDesc        `json:"globalFlags"`
	ExitCodes   map[string]string `json:"exitCodes"`
	Env         []envDesc         `json:"env"`
	Examples    []string          `json:"examples"`
}

var globalFlagDescs = []flagDesc{
	{Name: "--json", Description: "Write exactly one JSON envelope document to stdout"},
	{Name: "--ndjson", Description: "Write NDJSON events plus the final JSON envelope"},
	{Name: "--account", Description: "Select an account by id, label, or username", TakesValue: true},
	{Name: "--config-dir", Description: "Override the config directory", TakesValue: true},
	{Name: "--yes", Description: "Confirm non-interactive actions (short: -y)"},
	{Name: "--dry-run", Description: "Preview stream start without starting"},
	{Name: "--timeout", Description: "Command timeout as a Go duration (for example 30s)", TakesValue: true},
	{Name: "--no-color", Description: "Accepted for compatibility; output is currently uncolored"},
	{Name: "--verbose", Description: "Write diagnostics to stderr"},
	{Name: "--quiet", Description: "Suppress warnings and chatty notices only; use --json for machine output (short: -q)"},
	{Name: "--version", Description: "Print the version (short: -v)"},
	{Name: "--help", Description: "Show help (short: -h)"},
}

var exitCodeDescs = map[string]string{
	"0":   "ok or idempotent no-op",
	"1":   "internal error",
	"2":   "usage error",
	"3":   "authentication required, invalid token, or no TikTok link",
	"4":   "eligibility denied",
	"5":   "network, upstream, or rate-limit error",
	"6":   "state conflict or already live",
	"7":   "not found",
	"8":   "confirmation required",
	"9":   "pending login (detached auth login)",
	"10":  "timeout",
	"11":  "unsupported environment",
	"130": "interrupted",
}

var envDescs = []envDesc{
	{Name: "SLOBS_TIKTOK_CONFIG_DIR", Description: "Config directory used when --config-dir is not passed"},
	{Name: "SLOBS_TIKTOK_ACCOUNT", Description: "Default account selector used when --account is not passed"},
}

var helpExamples = []string{
	"sltk version --json",
	"sltk auth login --json",
	"sltk auth login --detach --json",
	"sltk auth login --wait --login-id <id> --json",
	"sltk accounts list --json",
	"sltk categories search Minecraft --json",
	"sltk stream start --dry-run --json",
	"sltk stream start --yes --json",
	"sltk stream start --yes --key-file ./stream-key.txt --json",
	"sltk stream status --show-key --json",
	"sltk stream stop --json",
	"sltk config set category Minecraft --json",
	"sltk doctor --json",
}

func commandTree() []commandDesc {
	authCmd := commandDesc{
		Name: "auth", Description: "Login and manage account tokens", Usage: "sltk auth <subcommand>",
		Commands: []commandDesc{
			{Name: "login", Description: "Sign in with Streamlabs (web PKCE, manual, detach/wait)", Usage: "sltk auth login [flags]", Flags: []flagDesc{
				{Name: "--no-browser", Description: "Print the login URL instead of opening a browser"},
				{Name: "--manual", Description: "Complete the login manually with an authorization code"},
				{Name: "--code", Description: "Authorization code for --manual", TakesValue: true},
				{Name: "--login-id", Description: "Pending login id to observe with --wait", TakesValue: true},
				{Name: "--wait", Description: "Wait for a detached login to finish"},
				{Name: "--detach", Description: "Start a detached login and return immediately (exit 9)"},
				{Name: "--callback-port", Description: "Loopback callback port", TakesValue: true},
				{Name: "--label", Description: "Account label", TakesValue: true},
				{Name: "--use", Description: "Make the added account active"},
			}},
			{Name: "add", Description: "Add an account from a token on stdin or a file", Usage: "sltk auth add [--token-file PATH] [--label L] [--use]", Flags: []flagDesc{
				{Name: "--token-file", Description: "File containing the token, or - for stdin", TakesValue: true},
				{Name: "--label", Description: "Account label", TakesValue: true},
				{Name: "--use", Description: "Make the added account active"},
			}},
			{Name: "import-local", Description: "Import tokens found in Streamlabs Desktop LevelDB files", Usage: "sltk auth import-local [--path P] [--use]", Flags: []flagDesc{
				{Name: "--path", Description: "Streamlabs Desktop leveldb directory or glob", TakesValue: true},
				{Name: "--use", Description: "Make the first imported account active"},
			}},
			{Name: "status", Description: "Show token status for the selected account (or all with --all)", Usage: "sltk auth status [--all]", Flags: []flagDesc{
				{Name: "--all", Description: "Check every account instead of only the selected/active account"},
			}},
			{Name: "logout", Description: "Remove an account and its token", Usage: "sltk auth logout [--all] [--yes] [--force]", Flags: []flagDesc{
				{Name: "--all", Description: "Remove all accounts"},
				{Name: "--yes", Description: "Confirm without prompting"},
				{Name: "--force", Description: "Remove accounts even if they have an active stream"},
			}},
		},
	}
	accountsCmd := commandDesc{
		Name: "accounts", Description: "List and manage accounts", Usage: "sltk accounts <subcommand>",
		Commands: []commandDesc{
			{Name: "list", Description: "List all accounts with active marker and live state"},
			{Name: "show", Description: "Show one account (never includes the token or stream key)", Usage: "sltk accounts show [selector]"},
			{Name: "use", Description: "Set the active account", Usage: "sltk accounts use <selector>"},
			{Name: "rename", Description: "Rename an account label", Usage: "sltk accounts rename <selector> <label>"},
			{Name: "remove", Description: "Remove an account", Usage: "sltk accounts remove <selector> [--yes] [--force]", Flags: []flagDesc{
				{Name: "--yes", Description: "Confirm without prompting"},
				{Name: "--force", Description: "Remove even if the account is live"},
			}},
			{Name: "check", Description: "Refresh identity and eligibility for accounts", Usage: "sltk accounts check [selector...]"},
		},
	}
	categoriesCmd := commandDesc{
		Name: "categories", Description: "Search and resolve TikTok categories", Usage: "sltk categories <subcommand>",
		Commands: []commandDesc{
			{Name: "search", Description: "Search categories", Usage: "sltk categories search <query> [--limit N]", Flags: []flagDesc{
				{Name: "--limit", Description: "Maximum number of categories to return", TakesValue: true},
			}},
			{Name: "resolve", Description: "Resolve an exact category name", Usage: "sltk categories resolve <name> [--limit N]", Flags: []flagDesc{
				{Name: "--limit", Description: "Maximum suggestions to consider", TakesValue: true},
			}},
		},
	}
	streamCmd := commandDesc{
		Name: "stream", Description: "Inspect, start, and stop TikTok streams", Usage: "sltk stream <subcommand>",
		Commands: []commandDesc{
			{Name: "status", Description: "Show stream state for the selected account", Usage: "sltk stream status [--show-key]", Flags: []flagDesc{
				{Name: "--show-key", Description: "Include the stream key in output"},
			}},
			{Name: "start", Description: "Start (or preview with --dry-run) a live stream", Usage: "sltk stream start [flags]", Flags: []flagDesc{
				{Name: "--title", Description: "Stream title", TakesValue: true},
				{Name: "--category", Description: "Category name", TakesValue: true},
				{Name: "--category-id", Description: "Category id (skips search)", TakesValue: true},
				{Name: "--mature", Description: "Enable mature content"},
				{Name: "--yes", Description: "Confirm starting the stream non-interactively"},
				{Name: "--dry-run", Description: "Resolve and preview without starting"},
				{Name: "--force", Description: "Restart even if live state is recorded"},
				{Name: "--key-file", Description: "Write the stream key to a 0600 file and omit it from output", TakesValue: true},
				{Name: "--redact", Description: "Omit the stream key from output"},
			}},
			{Name: "stop", Description: "Stop a live stream (idempotent, no confirmation)", Usage: "sltk stream stop [--id X] [--all-stale]", Flags: []flagDesc{
				{Name: "--id", Description: "Explicit stream id to stop", TakesValue: true},
				{Name: "--all-stale", Description: "Stop every account with persisted live state"},
			}},
		},
	}
	configCmd := commandDesc{
		Name: "config", Description: "Read and write per-account stream defaults", Usage: "sltk config <subcommand>",
		Commands: []commandDesc{
			{Name: "get", Description: "Get all defaults or one key", Usage: "sltk config get [title|category|categoryId|audienceType]"},
			{Name: "set", Description: "Set a default (setting category clears categoryId)", Usage: "sltk config set <key> <value>"},
			{Name: "list", Description: "Show account, config dir, and defaults"},
			{Name: "path", Description: "Print the resolved config directory"},
		},
	}
	updateCmd := commandDesc{
		Name: "update", Description: "Check for application updates", Usage: "sltk update <subcommand>",
		Commands: []commandDesc{
			{Name: "check", Description: "Compare the current version with the latest GitHub release"},
		},
	}
	top := []commandDesc{
		{Name: "version", Description: "Print version information"},
		{Name: "help", Description: "Show help text or the machine-readable command tree"},
		{Name: "schema", Description: "Print the JSON Schema for the output envelope"},
		{Name: "completion", Description: "Print a shell completion script", Usage: "sltk completion <bash|zsh|fish|powershell>"},
		{Name: "skill", Description: "Print the markdown agent guide"},
		{Name: "doctor", Description: "Check configuration, keyring, account, local data, API, and browser"},
		authCmd,
		accountsCmd,
		categoriesCmd,
		streamCmd,
		configCmd,
		updateCmd,
		{Name: "gui", Description: "Open the native GUI (exit 11 when unavailable)", Usage: "sltk gui [--account selector]"},
	}
	return top
}

func (r *runCtx) cmdHelp(args []string) cmdResult {
	if r.jsonMode() {
		if len(args) == 0 {
			data := helpData{
				Name:        "sltk",
				Version:     r.dep.Version,
				Commands:    commandTree(),
				GlobalFlags: globalFlagDescs,
				ExitCodes:   exitCodeDescs,
				Env:         envDescs,
				Examples:    helpExamples,
			}
			return cmdResult{data: data}
		}
		desc, ok := lookupCommandDescriptor(args)
		if !ok {
			e := usageErr("unknown help topic: "+strings.Join(args, " "), "run sltk help for the command list")
			return cmdResult{err: e}
		}
		return cmdResult{data: desc}
	}
	if len(args) > 0 {
		if text, ok := helpTextForPath(args); ok {
			return cmdResult{text: text}
		}
		e := usageErr("unknown help topic: "+strings.Join(args, " "), "run sltk help for the command list")
		return cmdResult{err: e}
	}
	return cmdResult{text: globalHelpText}
}

func lookupCommandDescriptor(path []string) (*commandDesc, bool) {
	tree := commandTree()
	var found *commandDesc
	for i, segment := range path {
		var match *commandDesc
		for j := range tree {
			if tree[j].Name == segment {
				match = &tree[j]
				break
			}
		}
		if match == nil {
			if i == 0 {
				return nil, false
			}
			break
		}
		found = match
		tree = match.Commands
	}
	if found == nil {
		return nil, false
	}
	return found, true
}

func (r *runCtx) cmdSchema(args []string) cmdResult {
	if len(args) > 0 {
		return cmdResult{err: usageErr("schema takes no arguments", "")}
	}
	schema := envelopeSchema()
	if r.jsonMode() {
		return cmdResult{data: schema}
	}
	b, err := json.MarshalIndent(schema, "", "  ")
	if err != nil {
		return cmdResult{err: err}
	}
	return cmdResult{text: string(b) + "\n"}
}

func (r *runCtx) cmdCompletion(args []string) cmdResult {
	if len(args) != 1 {
		return cmdResult{err: usageErr("completion requires exactly one shell argument", "supported: bash, zsh, fish, powershell")}
	}
	shell := strings.ToLower(args[0])
	var script string
	switch shell {
	case "bash", "zsh", "fish", "powershell":
		script = completionScript(shell)
	default:
		return cmdResult{err: usageErr("unsupported shell: "+args[0], "supported: bash, zsh, fish, powershell")}
	}
	return cmdResult{
		data: map[string]any{"shell": shell, "script": script},
		text: script,
	}
}

func (r *runCtx) cmdSkill(args []string) cmdResult {
	if len(args) > 0 {
		return cmdResult{err: usageErr("skill takes no arguments", "")}
	}
	return cmdResult{
		data: map[string]any{"markdown": skillGuide},
		text: skillGuide,
	}
}

var completionCommands = []string{
	"version", "help", "schema", "completion", "skill", "doctor", "gui",
	"auth login", "auth add", "auth import-local", "auth status", "auth logout",
	"accounts list", "accounts show", "accounts use", "accounts rename", "accounts remove", "accounts check",
	"categories search", "categories resolve",
	"stream status", "stream start", "stream stop",
	"config get", "config set", "config list", "config path",
	"update check",
}

func completionScript(shell string) string {
	cmds := strings.Join(completionCommands, " ")
	switch shell {
	case "bash":
		return fmt.Sprintf(`# bash completion for sltk
_sltk_completions() {
  local cur="${COMP_WORDS[COMP_CWORD]}"
  COMPREPLY=( $(compgen -W "sltk %s" -- "$cur") )
}
complete -F _sltk_completions sltk
`, cmds)
	case "zsh":
		return fmt.Sprintf(`#compdef sltk
# zsh completion for sltk
_sltk() {
  local -a commands
  commands=(%s)
  _describe 'sltk command' commands
}
compdef _sltk sltk
`, quoteWords(completionCommands))
	case "fish":
		var b strings.Builder
		b.WriteString("# fish completion for sltk\n")
		b.WriteString("# commands: " + strings.Join(completionCommands, ", ") + "\n")
		for _, c := range completionCommands {
			parts := strings.Split(c, " ")
			if len(parts) == 1 {
				fmt.Fprintf(&b, "complete -c sltk -n '__fish_use_subcommand' -a '%s'\n", parts[0])
			} else {
				fmt.Fprintf(&b, "complete -c sltk -n '__fish_seen_subcommand_from %s' -a '%s'\n", parts[0], parts[1])
			}
		}
		return b.String()
	case "powershell":
		return fmt.Sprintf(`# powershell completion for sltk
Register-ArgumentCompleter -Native -CommandName sltk -ScriptBlock {
  param($wordToComplete, $commandAst, $cursorPosition)
  '%s'.Split(' ') | Where-Object { $_ -like "$wordToComplete*" } | ForEach-Object {
    [System.Management.Automation.CompletionResult]::new($_, $_, 'ParameterValue', $_)
  }
}
`, cmds)
	default:
		return ""
	}
}

func quoteWords(words []string) string {
	quoted := make([]string, len(words))
	for i, w := range words {
		quoted[i] = "'" + strings.ReplaceAll(w, "'", "") + "'"
	}
	return strings.Join(quoted, " ")
}

func envelopeSchema() map[string]any {
	warningSchema := map[string]any{
		"type":                 "object",
		"additionalProperties": false,
		"required":             []string{"code", "message"},
		"properties": map[string]any{
			"code":    map[string]any{"type": "string"},
			"message": map[string]any{"type": "string"},
		},
	}
	errorSchema := map[string]any{
		"type":                 "object",
		"additionalProperties": false,
		"required":             []string{"code", "message", "retryable"},
		"properties": map[string]any{
			"code":      map[string]any{"type": "string"},
			"message":   map[string]any{"type": "string"},
			"hint":      map[string]any{"type": "string"},
			"retryable": map[string]any{"type": "boolean"},
			"details":   map[string]any{"type": "object"},
		},
	}
	return map[string]any{
		"$schema":              "https://json-schema.org/draft/2020-12/schema",
		"$id":                  "https://github.com/jveko/streamlabs-tiktok-stream-key-generator/schemas/sltk-envelope.json",
		"title":                "sltk CLI envelope",
		"type":                 "object",
		"additionalProperties": false,
		"required": []string{
			"schemaVersion", "command", "ok", "data", "warnings", "error",
		},
		"properties": map[string]any{
			"schemaVersion": map[string]any{"const": "1", "type": "string"},
			"command":       map[string]any{"type": "string"},
			"ok":            map[string]any{"type": "boolean"},
			"data":          map[string]any{},
			"warnings": map[string]any{
				"type":  "array",
				"items": warningSchema,
			},
			"error": map[string]any{
				"oneOf": []any{
					map[string]any{"type": "null"},
					errorSchema,
				},
			},
		},
		"$defs": map[string]any{
			"warning": warningSchema,
			"error":   errorSchema,
		},
		"allOf": []any{
			map[string]any{
				"if": map[string]any{
					"properties": map[string]any{"ok": map[string]any{"const": true}},
					"required":   []string{"ok"},
				},
				"then": map[string]any{
					"properties": map[string]any{"error": map[string]any{"type": "null"}},
				},
			},
			map[string]any{
				"if": map[string]any{
					"properties": map[string]any{"ok": map[string]any{"const": false}},
					"required":   []string{"ok"},
				},
				"then": map[string]any{
					"properties": map[string]any{
						"data":  map[string]any{"type": "null"},
						"error": errorSchema,
					},
				},
			},
		},
	}
}

const skillGuide = `---
name: sltk
description: Generate Streamlabs TikTok LIVE stream keys and manage multiple accounts from the CLI.
---

# sltk agent guide

sltk is a non-interactive-friendly CLI and GUI for generating StreamLabs
TikTok stream keys and managing multiple accounts.

## Before you start

- Verify the binary: sltk version --json.
- Inspect the contract: sltk help --json, sltk schema, and this guide.
- Isolate state: pass --config-dir <dir> or set SLOBS_TIKTOK_CONFIG_DIR; never touch a real user's config or token files.
- The CLI is headless. sltk gui requires a desktop session and exits 11 without one.
- Never put tokens or stream keys in argv, logs, or output. Pass tokens via sltk auth add --token-file -; use --key-file or --redact for stream keys.

## Machine-readable contract

Pass --json (or --ndjson) for exactly one JSON document on stdout:

{
  "schemaVersion": "1",
  "command": "stream.start",
  "ok": true,
  "data": {},
  "warnings": [],
  "error": null
}

- Errors have {"code","message","hint","retryable","details"} and ok=false, data=null.
- warnings is always [] (never null).
- Diagnostics, prompts, and login URLs go to stderr.
- --ndjson emits event lines (for example {"schemaVersion":"1","event":"login.url","url":"..."}) followed by the final envelope.
- Tokens never appear in output or errors. A stream key only appears in
  stream start data (unless --key-file or --redact) or stream status --show-key.
- --no-color is accepted for compatibility; output is currently uncolored.
- --quiet suppresses warnings and chatty notices only; use --json for machine output.

## Exit codes

0 ok/idempotent no-op, 1 internal, 2 usage, 3 auth required/invalid token/no TikTok link,
4 eligibility denied, 5 network/upstream/rate limit, 6 state conflict/already live,
7 not found, 8 confirmation required, 9 pending login, 10 timeout, 11 unsupported, 130 interrupted.

## Non-interactive behavior

- Non-TTY never prompts. stream start needs --yes or --dry-run; logout/remove need --yes.
- Use --dry-run to preview a stream start (resolves title, category, audience) without starting.
- Pass --yes to start a live stream. Repeated stream start is idempotent (alreadyLive=true) unless --force.
- Use --key-file PATH to write the stream key to a 0600 file and keep it out of stdout, or --redact.
- Account selection: --account selector (id, label, or username), then SLOBS_TIKTOK_ACCOUNT, then stored active account, then a sole account.
- Config dir precedence: --config-dir, SLOBS_TIKTOK_CONFIG_DIR, then the user config dir/slobs-tiktok.

## Auth login detach/wait

- sltk auth login --detach --json saves a pending login, spawns a helper, prints
  pending data, and exits 9 (ok=true).
- sltk auth login --wait --login-id <id> --json polls until the helper marks it
  succeeded or failed, then outputs the account or the mapped error.
- sltk auth login --manual --code <code> --json completes a manual PKCE exchange.
- sltk auth add --token-file - reads a token from stdin without echoing it.

## Commands

version, help, schema, completion <bash|zsh|fish|powershell>, skill, doctor,
auth login|add|import-local|status|logout, accounts list|show|use|rename|remove|check,
categories search|resolve, stream status|start|stop, config get|set|list|path,
update check, gui.
`

const globalHelpText = `sltk — StreamLabs TikTok stream key generator

Usage:
  sltk <command> [flags]

Commands:
  version                 Print version information
  help                    Show help or the JSON command tree (--json)
  schema                  Print the JSON Schema for the output envelope
  completion <shell>      Print completion for bash, zsh, fish, or powershell
  skill                   Print the markdown agent guide
  doctor                  Check config, keyring, account, local data, API, browser
  auth login              Sign in with StreamLabs (web PKCE, --manual, --detach/--wait)
  auth add                Add an account token from stdin or --token-file
  auth import-local       Import tokens from StreamLabs Desktop LevelDB files
  auth status             Show account/token status (no network)
  auth logout             Remove an account and token
  accounts list           List accounts
  accounts show           Show one account
  accounts use            Set the active account
  accounts rename         Rename an account label
  accounts remove         Remove an account
  accounts check          Refresh account identity and eligibility
  categories search       Search TikTok categories
  categories resolve      Resolve an exact category name
  stream status           Show live stream state
  stream start            Start a live stream (or preview with --dry-run)
  stream stop             Stop a live stream
  config get              Get per-account stream defaults
  config set              Set a per-account stream default
  config list             Show account, config dir, and defaults
  config path             Print the config directory
  update check            Check for a newer release
  gui                     Open the native GUI

Global flags (accepted before or after the command):
  --json, --ndjson, --account <selector>, --config-dir <dir>, --yes/-y,
  --dry-run, --timeout <duration>, --no-color, --verbose, --quiet/-q,
  --version/-v, --help/-h
  --no-color is accepted for compatibility; output is currently uncolored.
  --quiet suppresses warnings and chatty notices only; use --json for machine output.

Environment:
  SLOBS_TIKTOK_CONFIG_DIR   Config directory override
  SLOBS_TIKTOK_ACCOUNT      Default account selector

Exit codes: 0 ok, 1 internal, 2 usage, 3 auth, 4 eligibility, 5 network,
6 conflict, 7 not found, 8 confirmation, 9 pending login, 10 timeout,
11 unsupported, 130 interrupted.
`

var helpTexts = map[string]string{
	"version": `Usage: sltk version [--json]

Print version information as "sltk <version>" or JSON with version,
goVersion, mygoVersion, os, and arch.
`,
	"help": `Usage: sltk help [command...] [--json]

Without arguments prints global help. With --json prints the command tree,
global flags, exit codes, environment variables, and examples.
`,
	"schema": `Usage: sltk schema [--json]

Prints a JSON Schema (draft 2020-12) describing the CLI envelope. With
--json the schema is placed in the envelope data field.
`,
	"completion": `Usage: sltk completion <bash|zsh|fish|powershell>

Prints a static shell completion script for sltk.
`,
	"skill": `Usage: sltk skill [--json]

Prints the markdown agent guide covering commands, the JSON envelope, exit
codes, non-interactive behavior, and detached login.
`,
	"doctor": `Usage: sltk doctor [--json]

Checks config directory writability, keyring probe, active account/token,
Streamlabs Desktop local data, API connectivity, and browser availability.
Exits 0 when no check fails, otherwise 1.
`,
	"gui": `Usage: sltk gui [--account <selector>]

Opens the native GUI. Console-only builds (cmd/sltk) return exit 11
unsupported.
`,
	"auth": `Usage: sltk auth <subcommand>

Subcommands:
  login         Sign in (web PKCE, --manual, --detach/--wait)
  add           Add an account from a token
  import-local  Import tokens from StreamLabs Desktop
  status        Show account/token status
  logout        Remove an account and token

Use "sltk auth <subcommand> --help" for command details.
`,
	"auth login": `Usage: sltk auth login [flags]

Flags:
  --no-browser         Print the login URL instead of opening a browser
  --manual             Complete login manually with an authorization code
  --code <code>        Authorization code for --manual
  --login-id <id>      Pending login id (requires --wait)
  --wait               Wait for a detached login to complete
  --detach             Save a pending login and spawn a helper (exit 9)
  --callback-port <n>  Fixed loopback callback port
  --label <label>      Account label
  --use                Make the added account active

Non-TTY and --json never open a browser. On success the account is added
and output never includes the token.
`,
	"auth add": `Usage: sltk auth add [--token-file PATH] [--label LABEL] [--use]

Reads a token from stdin (default) or a file up to 64 KiB, validates it
with StreamLabs, and stores the account. The token is never echoed.
`,
	"auth import-local": `Usage: sltk auth import-local [--path PATH] [--use]

Scans StreamLabs Desktop LevelDB files (or PATH) for apiToken values and
adds every valid account. --use makes the first imported account active.
`,
	"auth status": `Usage: sltk auth status [--all]

Checks token presence without network calls. Without --all it reports only
the selected/active account (--account selector, then SLOBS_TIKTOK_ACCOUNT,
stored active account, then a sole account; multiple accounts without a
selection return state_conflict). With --all it reports every account and
still requires a valid active account with a token. Exits 3 with
auth_required when no token is available.
`,
	"auth logout": `Usage: sltk auth logout [--all] [--yes] [--force]

Removes the selected account (global --account or active) and its token.
--all removes every account. Non-TTY requires --yes. Live accounts are
refused unless stopped; --force removes them anyway. --all validates every
target before deleting anything.
`,
	"accounts": `Usage: sltk accounts <subcommand>

Subcommands:
  list    List accounts
  show    Show one account
  use     Set the active account
  rename  Rename an account label
  remove  Remove an account
  check   Refresh identity and eligibility
`,
	"accounts list": `Usage: sltk accounts list [--json]

Lists accounts sorted by id with active marker, eligibility, application
status, and live state.
`,
	"accounts show": `Usage: sltk accounts show [selector]

Shows an account (id, label, username, active, hasToken, eligibility,
defaults, live state). The token and live stream key are never included.
`,
	"accounts use": `Usage: sltk accounts use <selector>

Sets the active account by id, label, or username.
`,
	"accounts rename": `Usage: sltk accounts rename <selector> <label>

Renames an account label. Multi-word labels may be passed as one quoted
argument or several words.
`,
	"accounts remove": `Usage: sltk accounts remove <selector> [--yes] [--force]

Removes an account. Non-TTY requires --yes. A live account requires
--force or stopping the stream first (exit 6 otherwise).
`,
	"accounts check": `Usage: sltk accounts check [selector...]

Refreshes each target (default: active account) via StreamLabs Info.
Eligibility false is still a successful check. Auth failures exit 3,
network failures exit 5, and error details contain the results array.
`,
	"categories": `Usage: sltk categories <subcommand>

Subcommands:
  search <query>  Search categories (--limit N)
  resolve <name>  Resolve an exact category name
`,
	"categories search": `Usage: sltk categories search <query> [--limit N]

Searches TikTok categories using the selected account's token. Output
categories use camelCase fields fullName, gameMaskId, and synthetic.
`,
	"categories resolve": `Usage: sltk categories resolve <name> [--limit N]

Resolves an exact category name. Not found errors include suggestion
names in details.suggestions.
`,
	"stream": `Usage: sltk stream <subcommand>

Subcommands:
  status  Show current live state
  start   Start a live stream (or --dry-run preview)
  stop    Stop a live stream
`,
	"stream status": `Usage: sltk stream status [--show-key]

Shows the selected account's live state. The stream key is only included
with --show-key. stream is null when not live.
`,
	"stream start": `Usage: sltk stream start [flags]

Flags:
  --title <title>          Stream title (default: account config)
  --category <name>        Category name to resolve
  --category-id <id>       Category id (skips search)
  --mature                 Enable mature content (audience type 1)
  --yes                    Confirm starting non-interactively
  --dry-run                Preview without starting (no --yes required)
  --force                  Start again even if live state is recorded
  --key-file <path>        Write the key to a 0600 file and omit it from output
  --redact                 Omit the stream key from output

Non-TTY requires --yes unless --dry-run. Repeated start returns
alreadyLive=true unless --force. --quiet prints only the key (or key file).
`,
	"stream stop": `Usage: sltk stream stop [--id STREAM_ID] [--all-stale]

Stops the selected account's persisted live stream (or an explicit id).
Idempotent and needs no confirmation. --all-stale stops every account with
persisted live state. Live state is cleared only after the API succeeds.
`,
	"config": `Usage: sltk config <subcommand>

Subcommands:
  get [key]        Get all defaults or one key
  set <key> <val>  Set a default
  list             Show account, active account, config dir, defaults
  path             Print the config directory
`,
	"config get": `Usage: sltk config get [key]

Keys: title, category, categoryId, audienceType. Without a key returns
the selected account's defaults object; with a key returns {key,value}.
`,
	"config set": `Usage: sltk config set <key> <value>

Sets a stream default for the selected account. Setting category clears
categoryId. audienceType must be "0" or "1".
`,
	"config list": `Usage: sltk config list [--json]

Shows accountId, activeAccount, configDir, and the selected account's
defaults.
`,
	"config path": `Usage: sltk config path [--json]

Prints the resolved config directory (--config-dir > SLOBS_TIKTOK_CONFIG_DIR
> user config dir/slobs-tiktok).
`,
	"update": `Usage: sltk update <subcommand>

Subcommands:
  check  Check GitHub for the latest release
`,
	"update check": `Usage: sltk update check [--json]

Compares the current version with the latest GitHub release and prints
whether an update is available.
`,
}

func helpTextForPath(path []string) (string, bool) {
	key := strings.TrimSpace(strings.Join(path, " "))
	text, ok := helpTexts[key]
	return text, ok
}
