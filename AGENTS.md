# AGENTS.md

Guidance for AI agents working in this repository or driving the `sltk` app.

## Project

Native Go/MyGo rewrite of the StreamLabs TikTok Stream Key Generator. Single
module `github.com/jveko/streamlabs-tiktok-stream-key-generator`, Go 1.27.5 via
`mise`, MyGo v1.0.0-beta.14.

Public docs (`README.md`) must use plain `go` commands and keep `mise` out of
user-facing instructions. `mise.toml` is our local workflow only.

Layout:

- `main.go`, `app.go`, `gui_view.go`, `gui_theme.go` — root entrypoint, GUI
  model/handlers, Operations Console layout, and theme tokens (only these plus
  `main.go` import `github.com/egoist/mygo/ui` and `style`).
- `cmd/sltk/main.go` — CLI-only console entrypoint (needed on Windows because
  `mygo build` links the GUI subsystem).
- `internal/apperr` — stable error codes and structured errors.
- `internal/streamlabs` — Streamlabs v5 TikTok client.
- `internal/auth` — PKCE, loopback callback, token exchange, browser open.
- `internal/localtoken` — Streamlabs Desktop LevelDB token scan.
- `internal/store` — config dir, accounts, state, keyring+file tokens, locks,
  migration, pending logins.
- `internal/core` — shared use cases used by CLI and GUI.
- `internal/cli` — CLI parsing, JSON envelope, exit codes, help/schema.
- `internal/update` — semantic version compare and GitHub release check.
- `internal/buildinfo` — fallback version and MyGo version constants.

Design and plan: `docs/superpowers/specs/2026-12-20-streamlabs-tiktok-go-design.md`
and `docs/superpowers/plans/2026-12-20-streamlabs-tiktok-go-implementation.md`.
GUI redesign: `docs/superpowers/specs/2026-12-20-gui-redesign-design.md`,
`docs/superpowers/plans/2026-12-20-gui-redesign-implementation.md`, and
`docs/superpowers/notes/2026-12-20-mygo-ui-api-cookbook.md`.

## Install and verify (`sltk`)

```sh
go install github.com/jveko/streamlabs-tiktok-stream-key-generator/cmd/sltk@latest
sltk version --json
sltk help --json
sltk skill
```

The canonical CLI contract is README §For AI Agents, `sltk help --json`, and
`sltk skill` (generated from `internal/cli/help.go`). Do not copy flag/exit-code
tables here; changing commands, flags, or exit codes requires updating
`internal/cli/help.go` in the same change.

## Running and checks

Local maintainer workflow uses `mise exec --`; CI and public README use plain
`go` commands.

```sh
mise exec -- go tool mygo dev        # GUI with live reload
mise exec -- go run ./cmd/sltk ...   # CLI
mise exec -- go test ./...           # all tests (offline, no network/keyring)
gofmt -l .
mise exec -- actionlint .github/workflows/*.yml   # also runs via pre-push hook
mise exec -- go vet ./...
mise exec -- go tool mygo vet .      # MyGo UI rules + go vet
CGO_ENABLED=0 mise exec -- go test ./...
GOOS=windows mise exec -- go build ./cmd/sltk
```

Enable the tracked workflow lint hook once per clone:
`git config core.hooksPath .githooks` (runs `actionlint` on every push).

Do not add third-party dependencies without need; stdlib only. Subagents do
not commit; the controller integrates and commits. Core packages must not
import `ui`; `internal/cli` must not import `ui` or the root package.

## Driving the app (`sltk`)

Run the CLI-only binary with `mise exec -- go run ./cmd/sltk` or build it:
`mise exec -- go build -o sltk ./cmd/sltk`.

- Always pass `--json` (or `--ndjson`) for machine-readable output: one JSON
  document on stdout `{"schemaVersion":"1","command":...,"ok":...,"data":...,
  "warnings":[],"error":...}`; diagnostics and URLs go to stderr.
- Exit codes: 0 ok/no-op, 1 internal, 2 usage, 3 auth/invalid token/no TikTok
  link, 4 eligibility denied, 5 network/upstream/rate limit, 6 state conflict/
  already live, 7 not found, 8 confirmation required, 9 pending login,
  10 timeout, 11 unsupported, 130 interrupted.
- Non-TTY never prompts. `stream start` needs `--yes` (or `--dry-run`);
  `auth logout` / `accounts remove` need `--yes`.
- Use `sltk help --json` for the command tree/schema; `sltk skill` prints this
  guide's CLI reference; `sltk schema` prints the envelope JSON Schema.
- Account selection: `--account <id|label|username>` > `SLOBS_TIKTOK_ACCOUNT` >
  stored active account > sole account. Multiple accounts without a selection
  fail with a state-conflict error and candidate list.
- Config dir: `--config-dir` > `SLOBS_TIKTOK_CONFIG_DIR` >
  `os.UserConfigDir()/slobs-tiktok`. Prefer `--config-dir` in tests/scripts so
  you never touch a real user's config.
- Login: `auth login --no-browser --json` (blocks until timeout, prints URL to
  stderr); `auth login --detach --json` returns pending data with exit 9, then
  `auth login --wait --login-id <id> --json`; `auth login --manual --code
  <code>`; `auth add --token-file -` reads a token from stdin.
  `auth import-local [--path DIR] [--use]` scans Streamlabs Desktop `.log`/
  `.ldb` files, validates each token, and dedupes accounts.
- Stream: `stream start --title T --category C|--category-id ID [--mature]
  [--yes|--dry-run] [--force] [--key-file PATH] [--redact] [--json]`.
  Repeated start returns `alreadyLive:true` unless `--force`. `stream status
  --show-key` reveals the recorded key; otherwise it is omitted. `stream stop`
  is idempotent, needs no `--yes`, accepts `--id` and `--all-stale`.
- Tokens never appear in output/errors; stream keys only in `stream start`
  data (unless `--key-file`/`--redact`) or `stream status --show-key`.
  Never log or echo tokens/keys.

## Testing rules

Tests must be deterministic and offline: fake API via `core.API`, temp store
via `store.Open(dir, store.WithoutKeyring())`, httptest servers, fake
`cli.Deps` hooks (`Login`, `Exchange`, `Scan`, `UpdateCheck`, `StartDetached`,
`OpenBrowser`). Never touch the real keyring or Streamlabs network in tests.
GUI tests use `ui.NewTester` and must leave `Untracked()`, `StaticEffects()`,
`OwnedWrites()`, and `StoreWrites()` empty.

## MyGo native UI rules (summary)

Read the pinned skill: `mise exec -- go tool mygo skills get maintenance` and
`docs/ui/*` in the MyGo module (`mise exec -- go list -m -f '{{.Dir}}'
github.com/egoist/mygo`). Views run once; state is in `ui.Signal`; structure is
`ui.Show`/`ui.For`/`ui.Dynamic`; slow work runs off the main thread and posts
results with `c.Post`/`Window.Update`; never set signals from goroutines or in
bindings; verify with `ui.NewTester` and `go tool mygo vet .`.
