<div align="center">

# StreamLabs TikTok Stream Key Generator

**Generate TikTok LIVE stream keys through Streamlabs — native Go desktop app, scriptable CLI, multiple accounts, agent-friendly.**

![Go](https://img.shields.io/badge/Go-1.27.5-00ADD8?logo=go&logoColor=white)
![MyGo](https://img.shields.io/badge/MyGo-1.0.0--beta.14-6E56CF)
![License](https://img.shields.io/badge/License-GPL--3.0-blue)
![Platform](https://img.shields.io/badge/Platform-macOS%20%7C%20Linux%20%7C%20Windows-lightgrey)

[Overview](#overview) · [Requirements](#requirements) · [Install](#installation) · [Quick Start](#quick-start) · [For AI Agents](#for-ai-agents) · [CLI](#cli-reference) · [Security](#configuration-data--security) · [Credits](#credits--attribution) · [License](#license)

</div>

> **Unofficial third-party tool.** Not affiliated with or endorsed by Streamlabs or TikTok. Streamlabs TikTok LIVE access is required.
>
> **Credit where it is due:** this is a Go rewrite of the original
> [StreamLabsTikTokStreamKeyGenerator](https://github.com/Loukious/StreamLabsTikTokStreamKeyGenerator)
> by **[Loukious](https://github.com/Loukious)**. The Streamlabs v5 API flow,
> token discovery approach, and compatibility quirks come from that project.
> See [Credits & Attribution](#credits--attribution).
>
> **Using an AI agent?** Jump to [For AI Agents](#for-ai-agents) — install `sltk`, run `sltk skill`, and use a temporary config directory for testing.

---

## Overview

StreamLabs TikTok Stream Key Generator connects to your Streamlabs account,
creates a TikTok LIVE room, and returns the RTMP URL and stream key for OBS or
any other streaming application.

The original Python/PySide6 application was GUI-only, single-account, and
stored one plaintext token in a local `config.json`. This Go rewrite keeps the
desktop workflow and adds automation and account management:

- **Native desktop GUI** built with [MyGo](https://github.com/egoist/mygo) — pure
  Go UI, no webview or frontend toolchain. Operations-console workspace with
  first-run onboarding, keyboard-accessible accounts sidebar, browser/desktop/
  token sign-in flows, eligibility chips, category search, preflight LIVE
  review, LIVE band with elapsed timer and masked stream key, confirmation
  dialogs, Help, Live Monitor, and update check.
- **Full CLI (`sltk`)** covering every use case, with `--json` output, stable
  exit codes, non-interactive operation, and shell completions.
- **Multiple accounts** — one credential per TikTok/Streamlabs account,
  per-account stream defaults, active account selection, persisted live state,
  concurrent streams across accounts, and crash recovery.
- **Agentic contract** — single JSON document on stdout, structured errors,
  `--yes` / `--dry-run`, `help --json`, `schema`, `skill`, NDJSON login events,
  and detached login with `--wait --login-id`.
- **Security hardening** — OS keyring with warned `0600` file fallback, `0700`
  config directory, atomic `0600` writes, PKCE S256, loopback callback bound to
  `127.0.0.1` with Host validation, tokens never printed or logged, and
  redaction of secrets from errors.
- **Legacy migration** — an existing Python `config.json` is imported once and
  renamed `config.json.imported`.

## Screenshot

![Native MyGo desktop GUI](docs/assets/gui.png)

## Requirements

| Requirement | Notes |
|---|---|
| Streamlabs account with TikTok LIVE access | Request access through [TikTok LIVE access](https://tiktok.com/falcon/live_g/live_access_pc_apply/result/index.html?id=GL6399433079641606942&lang=en-US). Less than 1k followers can still apply. |
| TikTok account | Linked to your Streamlabs account. |
| Streamlabs Desktop (optional) | Needed only for **Import from Streamlabs Desktop** / `auth import-local`. Log in with TikTok in Streamlabs Desktop first. |
| Go 1.27.5 or newer (source builds & CLI) | `go.mod` pins Go 1.27.5 and declares the MyGo CLI as a Go `tool`, so `go tool mygo ...` works without installing MyGo globally. Not needed for prebuilt desktop packages. |
| Desktop OS | macOS, Linux, or Windows. The native GUI needs GTK 4.14 and Vulkan on Linux (check with `go tool mygo doctor`); no WebKit is required. |

## Installation

Prebuilt desktop packages and CLI archives are attached to [GitHub Releases](https://github.com/jveko/streamlabs-tiktok-stream-key-generator/releases) when a release is tagged. Until the first tagged release is published, build the desktop app from source or install the CLI with `go install`.

### Desktop app (prebuilt releases)

Download the asset for your platform from [Releases](https://github.com/jveko/streamlabs-tiktok-stream-key-generator/releases):

| Platform | Asset | Install |
|---|---|---|
| macOS | `sltk-desktop-<version>.dmg` | Open the disk image and drag the app to Applications. |
| Windows | `sltk-desktop-setup-<version>-amd64.exe` | Run the installer. |
| Debian / Ubuntu | `sltk-desktop_<version>_amd64.deb` | `sudo apt install ./<file>.deb` |
| Fedora / RHEL | `sltk-desktop-<version>-1.x86_64.rpm` | `sudo dnf install ./<file>.rpm` |
| Any Linux | `sltk-desktop-<version>-linux-amd64.tar.gz` | Extract, then `sh install.sh` (installs under `~/.local`). |

Linux packages need GTK 4.14 and a Vulkan driver; MyGo falls back to CPU rendering on systems without a GPU. Release builds from this repository are currently unsigned: on macOS use **System Settings → Privacy & Security → Open Anyway** on first launch, and on Windows choose **More info → Run anyway** only for files downloaded from this repository's Releases page. Verify downloads against `SHA256SUMS` on the release page.

### CLI (`sltk`)

With Go 1.27.5 or newer:

```sh
go install github.com/jveko/streamlabs-tiktok-stream-key-generator/cmd/sltk@latest
```

Pin a release for reproducible installs once tagged (`@v0.1.0`). `go install` writes to `$(go env GOBIN)` or `$(go env GOPATH)/bin`; add that directory to `PATH` if needed (`%USERPROFILE%\go\bin` on Windows). Prebuilt CLI archives are also attached to releases as `sltk-<version>-<os>-<arch>.tar.gz` (macOS/Linux) or `.zip` (Windows), containing `sltk` plus `LICENSE`, `NOTICE`, and `MyGo-LICENSE.txt`; verify them against `SHA256SUMS`.

On Windows, use the console `sltk.exe` from the CLI archive or the `./cmd/sltk` build, not the GUI executable — the GUI executable is linked for the Windows GUI subsystem and produces no stdout/stderr.

### Build from source

Install Go 1.27.5 or newer. On Linux, install GTK 4.14 and Vulkan runtime libraries (`go tool mygo doctor` verifies them).

```sh
git clone https://github.com/jveko/streamlabs-tiktok-stream-key-generator.git
cd streamlabs-tiktok-stream-key-generator

go tool mygo build            # desktop app + packages in build/<os>-<arch>/
go build -o sltk ./cmd/sltk   # console CLI (required on Windows)
./sltk version --json
```

Use `go tool mygo dev` for development with live reload. `mygo build` emits platform packages under `build/<os>-<arch>/` (on Linux: binary, `.deb`, `.rpm`, and `.tar.gz`). Release builds do not include the MyGo development inspector or automation plugin.

On macOS and Linux the desktop binary also behaves as the CLI: pass a subcommand or run with no arguments to open the GUI. On Windows, `mygo build` produces a GUI-subsystem executable, so use the separate console binary built from `./cmd/sltk` for CLI commands (`gui` exits 11 there).

### Verify the installation

```sh
sltk version --json
sltk doctor --json
```

### Update and uninstall

Install the newer release or package to update. `sltk update check --json` only reports whether a newer GitHub release exists; it does not self-update.

- **macOS:** move the app to the Trash.
- **Linux tarball install:** `sh install.sh --uninstall` keeps configuration; package manager installs uninstall with the package manager.
- **Windows:** uninstall from Settings → Apps.
- Remove the user config directory (see [Configuration, Data & Security](#configuration-data--security)) separately if you want to delete accounts and settings.

### First run

```sh
sltk auth import-local --use     # if Streamlabs Desktop is logged in with TikTok
sltk auth login --no-browser     # otherwise: prints a StreamLabs login URL to stderr
sltk accounts check --json       # validate token, username, eligibility
```

Or launch the GUI (`go tool mygo dev`, or the built app) and follow
the **Connect your first account** onboarding card. Once an account exists, use
**Add Account** in the sidebar to add more.

## Quick Start

### GUI workflow

1. **Connect your first account** — the onboarding card offers three ranked
   methods:
   - **Sign in with browser** (recommended) — PKCE browser sign-in; while
     waiting, the login URL is shown with **Copy Login Link**, **Open Login
     Link**, and **Cancel Login**.
   - **Import from Streamlabs Desktop** — scans the Streamlabs Desktop login
     saved on this computer.
   - **Advanced: paste a token** — reveals **Access Token** and **Account
     Label** fields plus **Add Token**.
   Later accounts are added from **Add Account** in the sidebar dialog.
2. **Manage accounts** — the sidebar lists accounts with LIVE/Active/
   eligibility chips and is keyboard-operable. The account band shows
   `@username`, eligibility (`Eligible` / `Not eligible` / `Not checked`), and
   actions **Refresh**, **Make Active**, and **Remove** (confirmed in a dialog;
   live accounts must be stopped first).
3. **Set stream details** — enter the stream title, search/select a category,
   toggle mature content, click **Save Defaults**.
4. **Go Live** — opens a **Review your LIVE** preflight dialog; confirming with
   **Go Live Now** creates the room and shows the LIVE band with elapsed timer,
   **Open Live Monitor**, and the stream URL plus a masked stream key
   (**Show**/**Hide**, **Copy URL**, **Copy Key** with concealed clipboard).
5. **End Live** — confirms with **Keep Streaming** as the safe default, then
   ends the room and clears the credentials. Multiple accounts can each have
   their own live session; switch accounts in the sidebar.

### CLI examples

```sh
# Discoverability
sltk help
sltk help --json
sltk skill
sltk schema
sltk doctor --json

# Accounts and tokens
sltk auth import-local --use
sltk auth login --no-browser
sltk auth add --token-file - --label main --use
sltk auth status
sltk auth status --all
sltk accounts list --json
sltk accounts use main
sltk accounts show main --json
sltk accounts check --json
sltk accounts rename main "TikTok Main"

# Categories (read-only)
sltk categories search "software development" --json
sltk categories resolve "Software Development" --json

# Stream lifecycle
sltk stream start --title "Friday build" --category "Software Development" --dry-run --json
sltk stream start --title "Friday build" --category "Software Development" --yes --json
sltk stream status --json
sltk stream stop --json
sltk stream stop --all-stale --json

# Per-account stream defaults
sltk config get
sltk config set title "Friday build"
sltk config set category "Software Development"
sltk config set audienceType 0
sltk config path

# Maintenance
sltk update check --json
```

## CLI Reference

### Global flags

Accepted before or after the command:

`--json`, `--ndjson`, `--account <selector>`, `--config-dir <dir>`,
`--yes`/`-y`, `--dry-run`, `--timeout <duration>`, `--no-color`,
`--verbose`, `--quiet`/`-q`, `--version`/`-v`, `--help`/`-h`.

- `--no-color` is accepted for compatibility; output is currently uncolored.
- `--quiet` suppresses warnings and chatty notices only. Use `--json` for
  machine-readable output.

### Environment variables

| Variable | Purpose |
|---|---|
| `SLOBS_TIKTOK_CONFIG_DIR` | Override the config directory (`--config-dir` takes precedence). |
| `SLOBS_TIKTOK_ACCOUNT` | Default account selector (ID, label, or username; `--account` takes precedence). |

### Account selection

Resolution order:

1. `--account <id|label|username>`
2. `SLOBS_TIKTOK_ACCOUNT`
3. Stored active account (`sltk accounts use`)
4. Sole configured account

When several accounts exist and none is selected, commands fail with
`state_conflict` (exit 6) and list candidate account IDs instead of guessing.

### Commands

| Command | Purpose / important flags |
|---|---|
| `sltk gui` | Open the native window (`--account`); exit 11 if this build has no GUI. |
| `version`, `help`, `schema`, `completion <shell>`, `skill`, `doctor` | Version, help (human/`--json`), envelope JSON Schema, shell completion, agent guide, environment checks. |
| `auth login` | PKCE web login; `--no-browser`, `--manual --code`, `--login-id`, `--wait`, `--detach`, `--callback-port`, `--label`, `--use`. |
| `auth add [--token-file PATH]` | Read token from stdin (default) or file, validate, store account; `--label`, `--use`. |
| `auth import-local [--path PATH]` | Scan Streamlabs Desktop `.log`/`.ldb` files, validate each token, dedupe accounts; `--use`. |
| `auth status [--all]` | Local token/account check without network; exit 3 when unusable. Without `--all` reports the selected account; `--all` reports every account. |
| `auth logout [--all] [--yes] [--force]` | Remove token/account; `--all` pre-validates every target before deleting; live accounts require `--force` or stopping first. |
| `accounts list\|show\|use\|rename\|remove\|check` | Manage accounts; `remove` needs `--yes` and `--force` if live; `check` refreshes identity/eligibility. |
| `categories search <query>` / `resolve <name>` | Search categories or resolve an exact name (not-found errors include suggestions). `--limit N`. |
| `stream status [--show-key]` | Show selected account's live state; key only with `--show-key`. |
| `stream start` | `--title`, `--category`, `--category-id`, `--mature`, `--yes`, `--dry-run`, `--force`, `--key-file PATH`, `--redact`. |
| `stream stop` | `--id STREAM_ID`, `--all-stale`; idempotent, needs no `--yes`. |
| `config get [key]` / `set <key> <value>` / `list` / `path` | Per-account defaults: `title`, `category`, `categoryId`, `audienceType` (`0`/`1`). Setting `category` clears `categoryId`. |
| `update check` | Check GitHub releases against the current version. |

### JSON contract

With `--json`, stdout carries **exactly one** JSON document (success or
failure); diagnostics, prompts, and login URLs go to stderr:

```json
{
  "schemaVersion": "1",
  "command": "stream.start",
  "ok": true,
  "data": {},
  "warnings": [],
  "error": null
}
```

Errors use `{"code","message","hint","retryable","details"}` with `ok:false`
and `data:null`. `warnings` is always an array. `--ndjson` emits event lines
(e.g. `{"schemaVersion":"1","event":"login.url","url":"..."}`) followed by the
final envelope.

Tokens never appear in stdout, stderr, JSON, or errors. A stream key appears
only in `stream start` data (unless `--key-file PATH` or `--redact` is used) or
with `stream status --show-key`.

### Exit codes

| Code | Meaning |
|---|---|
| 0 | success, including idempotent no-ops |
| 1 | internal / unexpected |
| 2 | usage: unknown command or flag |
| 3 | auth required, invalid token, or no TikTok link |
| 4 | eligibility denied (`can_be_live=false`) |
| 5 | network, upstream API, or rate limit |
| 6 | state conflict / already live / lock |
| 7 | not found (account, category exact match) |
| 8 | confirmation required (`--yes` missing) |
| 9 | pending login (detached auth) |
| 10 | timeout |
| 11 | unsupported environment (GUI unavailable, callback port unavailable) |
| 130 | interrupted |

### Login flows

- **TTY foreground:** opens the browser and prints the URL; waits up to
  `--timeout` (default 5m). Non-TTY and `--json` never open a browser.
- **`--no-browser`:** prints the URL and waits for the loopback callback.
- **`--manual --code <code>`:** exchanges a manually supplied authorization
  code for the current PKCE verifier.
- **Detached:**

  ```sh
  sltk auth login --detach --no-browser --json   # pending data, exit 9
  sltk auth login --wait --login-id <id> --json  # poll until succeeded/failed
  ```

### Safety semantics

- Non-TTY invocations never prompt.
- `stream start` requires `--yes` non-interactively; `--dry-run` previews the
  resolved account/title/category/audience without creating a room.
- Repeating `stream start` returns `alreadyLive: true` and the recorded
  credentials unless `--force` is passed.
- `stream stop` is idempotent and needs no confirmation; an upstream 404 or
  `stream_not_found` is treated as already stopped and clears local state.
- `--key-file PATH` writes the stream key to a `0600` file and omits it from
  output.

## Configuration, Data & Security

### Config directory

Precedence: `--config-dir` > `SLOBS_TIKTOK_CONFIG_DIR` >
`os.UserConfigDir()/slobs-tiktok`:

| OS | Default path |
|---|---|
| macOS | `~/Library/Application Support/slobs-tiktok` |
| Linux | `$XDG_CONFIG_HOME/slobs-tiktok` (usually `~/.config/slobs-tiktok`) |
| Windows | `%AppData%\slobs-tiktok` |

The directory is created with mode `0700`.

### Files

| Path | Mode | Contents |
|---|---|---|
| `accounts/<id>.json` | `0600` | Identity, eligibility, stream defaults, persisted live state (stream ID, RTMP URL, key, timestamps). |
| `tokens/<id>.token` | `0600` | Fallback token file, used only when the OS keyring is unavailable. |
| `state.json` | `0600` | Active account ID. |
| `run/login-<id>.json` | `0600` | Pending detached login state. |
| `config.json.imported` | — | Renamed legacy Python config after one-time migration. |

Tokens are stored in the OS keyring when possible (`mygo.Secrets`, service
`slobs-tiktok`, key `account.<id>`). On headless Linux or systems without a
Secret Service, the store falls back to the `0600` token file and emits a
`file_token_store` warning. Account IDs are derived from the platform/open ID,
username, or a SHA-256 token prefix and sanitized before use as file names.

### Security model

- **OAuth / PKCE:** 128-char verifier, S256 challenge, random `state` (checked
  when echoed; Streamlabs may omit it — see Limitations), single bind on
  `127.0.0.1`, filtered callback Host header, `Cache-Control: no-store`
  responses, bounded timeouts, and no raw response bodies in errors.
- **Secrets:** tokens never appear in argv, stdout, logs, JSON, or account
  files; stream-key clipboard writes are marked concealed; upstream error
  messages are redacted case-insensitively.
- **Filesystem:** `0700` directories, atomic temp-file + fsync + rename writes,
  `0600` files (including tightening pre-existing files on open), advisory
  file locks for concurrent CLI/GUI mutations.
- **Store robustness:** corrupt account files are skipped instead of breaking
  listing; deletes remove the token before the account metadata.
- **API base:** production API and auth hosts are fixed HTTPS endpoints; there
  is no environment override.

### Legacy migration

On first store use, if no accounts exist, a legacy `config.json` in the
current working directory (or config dir) with a token and fields
`title`, `game`, `audience_type`, `token` is imported as one account and
renamed `config.json.imported`. Migration failures are reported as a warning
without blocking the command.

## For AI Agents

Install and verify the CLI without sudo or touching a real user's config:

```sh
go install github.com/jveko/streamlabs-tiktok-stream-key-generator/cmd/sltk@latest

sltk version --json                      # verify binary identity
sltk help --json                         # command tree, flags, exit codes, env
sltk skill                               # complete markdown agent guide
export SLOBS_TIKTOK_CONFIG_DIR="$(mktemp -d)"  # or pass --config-dir <dir>
sltk doctor --json
sltk auth status --json                  # exit 3 = no usable account
sltk stream start --dry-run --json       # preview without going live
```

- **Machine contract:** stdout carries exactly one JSON envelope (`schemaVersion`, `command`, `ok`, `data`, `warnings`, `error`); diagnostics, prompts, and login URLs go to stderr. Use `--json` or `--ndjson`; errors remain valid JSON with `ok:false`. `sltk schema` prints the envelope JSON Schema; `sltk help --json` exposes the full command tree.
- **No prompts:** non-TTY runs never prompt. Mutations require `--yes`; use `--dry-run` to preview. Stream stop is idempotent; exit codes are stable (`0` success, `2` usage, `3` auth, `4` eligibility, `5` network, `6` conflict, `7` not found, `8` confirmation, `9` pending login, `10` timeout, `11` unsupported, `130` interrupted).
- **Secrets:** never pass tokens or stream keys in argv, logs, or output. Use `sltk auth add --token-file -` (token on stdin), `--key-file PATH` (0600 file), or `--redact`. Never read or modify the config/token files directly.
- **Headless auth:** `sltk auth login --no-browser --json` prints the login URL to stderr; for remote or browser-elsewhere flows use `sltk auth login --detach --json` (exit 9), then `sltk auth login --wait --login-id <id> --json`. `sltk auth login --manual --code <code> --json` completes a manual PKCE exchange.
- **Isolation & permissions:** no root or sudo; writes go only to the `0700` config directory/keyring. Prefer `--config-dir` or `SLOBS_TIKTOK_CONFIG_DIR` for throwaway runs. On Windows use the console `sltk.exe`, not the GUI executable.
- **GUI vs CLI:** `sltk gui` requires a desktop session (GTK 4.14 + Vulkan on Linux) and exits `11` when headless; the CLI is the agent path.
- **Offline-safe:** `version`, `help`, `schema`, `skill`, `config`, and `accounts list` require no network; `doctor` may probe the API/browser.
- `AGENTS.md` covers repository contribution conventions and MyGo UI rules. Go verifies `go install` module downloads against the checksum database; pin `@vX.Y.Z` for reproducibility once releases are tagged.

### Native UI automation (development/e2e)

The repository includes `automation_e2e.go` (build tag `e2e`) linking MyGo's
automation plugin. It is excluded from release builds:

```sh
go build -tags e2e -o /tmp/sltk-gui .
MYGO_AUTOMATION=/tmp/sltk.sock /tmp/sltk-gui &
go run github.com/egoist/mygo/plugins/automation/cmd/mygo-automation open --socket /tmp/sltk.sock
go run github.com/egoist/mygo/plugins/automation/cmd/mygo-automation snapshot -i
```

## Architecture

```
main.go                 CLI/GUI dispatch; no args opens the GUI
app.go                  GUI model, handlers, and state signals
gui_view.go             Operations Console native layout and dialogs
gui_theme.go            Theme installer and measured semantic color tokens
cmd/sltk/main.go        CLI-only console entrypoint (Windows-safe)
internal/
  apperr/               Stable error codes, structured errors, warnings
  streamlabs/           Streamlabs v5 TikTok API client (wire contract)
  auth/                 PKCE, loopback callback, code exchange, browser open
  localtoken/           Streamlabs Desktop LevelDB token scan
  store/                Config dir, accounts, state, tokens, locking, migration
  update/               Semver compare + GitHub latest-release check
  core/                 Shared use cases for CLI and GUI
  cli/                  Argument parsing, commands, JSON envelope, help/schema
  buildinfo/            Fallback version and MyGo version constants
docs/
  assets/gui.png        README screenshot
  superpowers/          Approved design and implementation plan
```

Core packages are pure Go and do not import MyGo UI; only `app.go`,
`gui_view.go`, `gui_theme.go`, and `main.go` use the `ui` package. CLI and GUI
call the same `internal/core` service layer. No third-party dependencies beyond
MyGo and its existing transitive modules are required.

## Development & Testing

```sh
gofmt -l .
actionlint .github/workflows/*.yml
go vet ./...
go tool mygo vet .          # Go vet + native UI rules
go test -count=1 ./...
go test -race -count=1 . ./internal/auth/... ./internal/store/... ./internal/core/... ./internal/cli/...
CGO_ENABLED=0 go test -count=1 ./...
GOOS=windows go build ./cmd/sltk
go build ./...
go tool mygo build
```

The repository ships a pre-push hook that runs `actionlint` on every workflow
file. Enable it once per clone with:

```sh
git config core.hooksPath .githooks
```

Tests are deterministic and offline: Streamlabs API calls are injected via
`core.API` / `cli.Deps`, the store runs with `store.WithoutKeyring()` in temp
directories, auth uses `httptest` and real loopback callbacks, and the GUI is
exercised with `ui.NewTester`.

## Known Limitations & Live Verification

The Streamlabs v5 `/slobs/tiktok/*` and `/slobs/auth/data` endpoints are
private/undocumented. The wire behavior of the original Python app is
preserved until verified against live responses:

- **Token exchange** uses `GET /api/v5/slobs/auth/data?code_verifier=&code=`.
  Platform ID/username fields are captured when present.
- **State echo:** `state` and `code_challenge_method=S256` are sent in the auth
  URL. Streamlabs Desktop's own login flow does not send `state`, and its
  callback reads only `success`/`code`; therefore the callback accepts a
  missing `state` (mismatched state is rejected) while PKCE S256 remains the
  code-injection defense. Verify against the live service when possible.
- **Local token scan** reads `.log` and `.ldb` files raw, handling ASCII and
  UTF-16LE records without NUL-splicing. Compressed LevelDB SSTables may hide
  tokens; verify on a real Streamlabs Desktop profile. Linux uses the same
  `slobs-client/Local Storage/leveldb` layout under the user config dir.
- **Token lifetime / refresh** is not documented for these endpoints; validity
  is checked lazily via account info and 401/403 handling. Accounts are never
  auto-deleted on an auth failure.
- **Preserved compatibility quirks:** Desktop user agent, `device_platform=win32`,
  25-rune category query truncation, synthetic `Other` category, multipart form
  fields without filenames, and exact category-name matching.
- **Live state is local:** another machine cannot see a room recorded here; use
  `sltk stream stop --id <streamId>` for recovery. Upstream 404/`stream_not_found`
  is treated as already stopped.
- **Windows GUI vs CLI:** `mygo build` links the Windows GUI subsystem, so CLI
  output requires the console binary from `./cmd/sltk`.
- **No visual automation in release builds:** the MyGo automation plugin is
  compiled only with `-tags e2e` for development/testing.

## Troubleshooting

| Symptom | Fix |
|---|---|
| `no accounts configured` (exit 3) | Add an account: `sltk auth login`, `sltk auth import-local --use`, or paste/add a token. |
| `eligibility_denied` (exit 4) | Confirm the account has Streamlabs TikTok LIVE access; check Account Info / `accounts check`. |
| `warning: file_token_store` | The OS keyring/Secret Service is unavailable; the token is stored in a `0600` file under the config directory. |
| `state_conflict` (exit 6) | Multiple accounts exist without a selection, or a live account is being removed. Use `--account` / `accounts use`, or stop the stream first (`--force` to override). |
| `category not found` (exit 7) | Use one of the returned suggestions or pass `--category-id`. |
| Stream already live / stale state | `sltk stream status --json`, then `sltk stream stop` or `sltk stream stop --all-stale`. |
| GUI will not start on Linux | Check `go tool mygo doctor` (GTK4 + Vulkan required); run with `GALLIUM_DRIVER=llvmpipe` or a working Vulkan driver if needed. |
| Windows CLI prints nothing | Use the `./cmd/sltk` console binary, not the MyGo-built GUI executable. |

## Contributing

Issues and pull requests are welcome. Keep changes focused and verified with
the checks above. Tests must stay offline (no real network, keyring, or
Streamlabs credentials); never commit tokens, stream keys, or config files.
See `AGENTS.md` for the repository architecture, CLI/JSON contract, and MyGo
native UI rules.

## Credits & Attribution

This project would not exist without the original work:

- **[Loukious](https://github.com/Loukious)** — author of the original
  **[StreamLabsTikTokStreamKeyGenerator](https://github.com/Loukious/StreamLabsTikTokStreamKeyGenerator)**
  (Python / PySide6, GPL-3.0). Credit for reverse-engineering the Streamlabs
  v5 TikTok API flow, the Streamlabs Desktop token retrieval approach, and the
  original app goes to Loukious.
  - Original project: <https://github.com/Loukious/StreamLabsTikTokStreamKeyGenerator>
  - TikTok API announcements: <https://t.me/LoukiousTikTokAPI>
  - Related OBS plugin: [obs-multi-rtmp](https://github.com/Loukious/obs-multi-rtmp)
  - Support the original author: <https://buymeacoffee.com/loukious>
- **Go rewrite, CLI, multi-account store, security hardening, and agent
  interface:** jveko and contributors (2026-12-20). Derived from the original
  Python project; see [NOTICE](NOTICE).
- **Native UI framework:** [MyGo](https://github.com/egoist/mygo) by egoist.
- **Streamlabs / TikTok:** services and trademarks of their respective owners.
  This project is unofficial and not affiliated with or endorsed by either.

## License

Released under the **GNU General Public License v3.0**, the same license as
the original project. See [LICENSE](LICENSE) and [NOTICE](NOTICE).
