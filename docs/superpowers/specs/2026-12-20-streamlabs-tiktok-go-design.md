# StreamLabs TikTok Stream Key Generator — Go rewrite design

Date: 2026-12-20
Status: approved

## Intent and why

Rewrite the Python/PySide6 single-window tool as a native Go app built
with MyGo (`github.com/egoist/mygo` v1.0.0-beta.14), keeping the desktop
workflow while adding a first-class CLI, multiple TikTok/Streamlabs
accounts, and a contract that AI agents and scripts can drive reliably.

The Python app only works through Qt dialogs, stores one plaintext token
in a CWD `config.json`, prints the token to stdout, keeps the live stream
id only in memory, and has no machine-readable output.

## Goals

- One Go core shared by the native MyGo GUI and a CLI in the same binary.
- CLI covers token/account acquisition (web PKCE login, Streamlabs Desktop
  LevelDB import, stdin token), account management, category search and
  resolution, stream start/status/stop, config, version, doctor, update
  check, help/schema/completion, and an agent guide.
- Multiple accounts: one credential per account, active-account
  selection, per-account stream defaults and persisted live state,
  concurrent streams across accounts, idempotent start/stop.
- Agentic contract: `--json` single-document stdout envelope with
  `schemaVersion`, camelCase fields, stable exit codes, structured errors,
  no prompts on non-TTY, `--yes`/`--dry-run`, secrets never echoed.
- Security: PKCE with S256, random state, single loopback bind on
  127.0.0.1, token never in argv/logs/output, OS keyring with warned 0600
  file fallback, 0700 config dir, 0600 atomic writes, concealed clipboard
  for keys.
- Preserve Streamlabs wire quirks until verified live: Desktop UA + Bearer
  header, `device_platform=win32`, 25-rune category query truncation,
  synthetic "Other" category, multipart form fields without filenames,
  GET token exchange.

## Non-goals

- No web frontend, no MCP server, no local HTTP API, no Windows CI
  packaging beyond a console entrypoint.
- No Windows-specific token scan paths beyond the same LevelDB directory
  resolved from `os.UserConfigDir()`.
- No automatic Streamlabs API version changes; the v5 endpoints remain
  isolated in one client package.

## Approaches considered

1. **MyGo web template (Go + TypeScript front end).** Rejected: adds a
   build toolchain; the app is a small utility and the native UI template
   is already bootstrapped.
2. **Native MyGo GUI + CLI mode before `App.Run`, shared core (chosen).**
   One binary; `main()` parses args and either runs the CLI or starts the
   MyGo app. Core packages do not import `ui`.
3. **Separate CLI and GUI binaries.** Not chosen for desktop platforms;
   a small `cmd/sltk` console entrypoint exists for Windows because
   `mygo build` forces the Windows GUI subsystem (`-H=windowsgui`).

## Architecture

```
main.go            dispatch: args -> CLI, no args -> GUI; version lookup
app.go             native MyGo GUI (only file importing mygo/ui with UI)
cmd/sltk/main.go   CLI-only console entrypoint (Windows-safe)
internal/apperr    stable error codes, Error, Warning
internal/streamlabs  Streamlabs v5 TikTok client (API wire contract)
internal/auth      PKCE, loopback callback, token exchange, browser open
internal/localtoken  Streamlabs Desktop LevelDB token scan
internal/store     config dir, accounts, state, tokens, atomic writes, locks, migration
internal/update    semver compare, GitHub latest-release check
internal/core      shared use cases: resolve/add/refresh account, start/stop stream, category resolve, local import
internal/cli       command parsing, JSON envelope, exit codes, help/schema
internal/buildinfo fallback version string
```

Core packages never import `ui`; `internal/cli` never imports `ui`.
MyGo may be imported by `internal/store` for `mygo.Secrets` (safe before
`App.Run`). CLI mode never calls `mygo.App.Run`, `mygo.App.Exit`, or
`RequestSingleInstanceLock`.

## Decisions

- CLI command name: `sltk`. Root binary no args opens the GUI. The CLI
  accepts `gui` to open the window (with `--account`); `cmd/sltk` returns
  exit 11 for `gui`.
- Config dir: `--config-dir` > `SLOBS_TIKTOK_CONFIG_DIR` >
  `os.UserConfigDir()/slobs-tiktok`; directory 0700.
- Account selection: `--account` > `SLOBS_TIKTOK_ACCOUNT` > stored
  active account > sole account; otherwise error (never silently pick
  when several exist).
- Tokens: OS keyring (`mygo.Secrets.Service("slobs-tiktok")`, key
  `account.<id>`) first; fallback to `tokens/<id>.token` 0600 with
  warning code `file_token_store`. Tokens never stored in account JSON.
- Per-account JSON file `accounts/<id>.json`; small `state.json` holds
  `activeAccount`. Live state persisted in the account file before the
  key is printed. Pending logins live in `run/login-<id>.json`.
- `stream start` requires `--yes` when non-TTY; `--dry-run` makes no
  start call; recorded live state makes a repeated start return
  `alreadyLive: true` unless `--force`. `stream stop` is idempotent and
  needs no `--yes`.
- CLI `config get/set/list/path` operates on the selected account's
  stream defaults (`title`, `category`, `categoryId`, `audienceType`);
  setting `category` clears `categoryId`; `audienceType` is `"0"`/`"1"`.
- Update check defaults to repo `jveko/streamlabs-tiktok-stream-key-generator`
  and is injectable for tests.
- Migration: first run with no accounts imports a legacy CWD/config-dir
  `config.json` into one account and renames it `config.json.imported`.

## CLI surface

| Command | Flags |
|---|---|
| `gui` | `--account` |
| `version`, `doctor`, `help`, `schema`, `completion <shell>`, `skill` | `--json` |
| `auth login` | `--no-browser`, `--manual`, `--code`, `--login-id`, `--wait`, `--detach`, `--callback-port`, `--label`, `--use` |
| `auth add` | `--token-file -`, `--label`, `--use` |
| `auth import-local` | `--path`, `--use` |
| `auth status`, `auth logout` | `--all`, `--yes` |
| `accounts list\|show\|use\|rename\|remove\|check` | `remove --yes --force` |
| `categories search <query>` / `categories resolve <name>` | `--limit` |
| `stream status` | `--show-key` |
| `stream start` | `--title`, `--category`, `--category-id`, `--mature`, `--yes`, `--dry-run`, `--force`, `--key-file`, `--redact` |
| `stream stop` | `--id`, `--all-stale` |
| `config get [key]` / `config set <key> <value>` / `config list` / `config path` | |
| `update check` | |

Global flags accepted before or after the command: `--json`, `--ndjson`,
`--account`, `--config-dir`, `--yes`, `--dry-run`, `--timeout`,
`--no-color`, `--verbose`, `--quiet`, `--help`, `--version`.

## Agentic contract

`--json` writes exactly one JSON document to stdout; diagnostics and
prompts go to stderr. `--ndjson` writes event lines plus the final
envelope. Envelope:

```json
{"schemaVersion":"1","command":"stream.start","ok":true,"data":{},
 "warnings":[{"code":"...","message":"..."}],"error":null}
```

Errors: `{"code","message","hint","retryable","details"}`. Exit codes:
`0` ok/idempotent no-op, `1` internal, `2` usage, `3` auth
required/invalid/no TikTok link, `4` eligibility denied, `5`
network/upstream/rate limit, `6` state conflict/already live, `7` not
found, `8` confirmation required, `9` pending login, `10` timeout, `11`
unsupported environment, `130` interrupted.

Auth login: TTY foreground opens the browser and prints the URL;
non-TTY/`--json` never opens a browser; `--no-browser` prints URL.
`--manual --code` exchanges directly. `--detach` writes a pending login,
spawns a detached helper, prints pending data, exits 9; `auth login
--wait --login-id <id>` polls the pending login to completion.

## Multi-account model

Account JSON:

```json
{"schemaVersion":1,"id":"tt-123","label":"Main",
 "identity":{"platformId":"123","username":"handle","displayName":"","openId":"","source":"web_login","verifiedAt":"..."},
 "eligibility":{"canBeLive":true,"applicationStatus":"approved","reason":1,"checkedAt":"..."},
 "defaults":{"title":"","category":"","categoryId":"","audienceType":"0"},
 "live":{"streamId":"...","rtmp":"...","key":"...","title":"...","category":"...","categoryId":"...","audienceType":"0","startedAt":"..."},
 "createdAt":"...","updatedAt":"..."}
```

Account ID: platform ID (`tt-`), else open ID (`oid-`), else lowercased
username (`u-`), else SHA-256 token prefix (`h-`); IDs are sanitized to
`[a-z0-9._-]`. Adding an account with a matching existing ID or username
updates that account. Eligibility: absent `can_be_live` does not deny;
explicit `false` denies with exit 4. Starting a stream persists live
state; stopping clears it only after the API reports success.

## Known deviations and live checks

- `state` is sent in the auth URL; if Streamlabs echoes it, mismatch is
  rejected; if absent, the callback is accepted because Streamlabs may not
  echo unknown params. PKCE S256 remains the code-injection defense.
- Token exchange keeps GET to `/api/v5/slobs/auth/data` (as the Python app
  does) until verified live that POST works.
- Live verification still needed: whether Streamlabs honors `state` and
  `code_challenge_method=S256`, whether `.ldb` files are readable raw,
  whether platform_id is returned by auth data (captured when present).
