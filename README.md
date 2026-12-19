# StreamLabs TikTok Stream Key Generator (Go)

A native Go desktop app and CLI for generating TikTok LIVE stream keys through
the Streamlabs API. Written with [MyGo](https://github.com/egoist/mygo) (native
UI, no web frontend), with multiple accounts and an agent-friendly command-line
contract.

Based on the original Python/PySide6 [StreamLabsTikTokStreamKeyGenerator](../StreamLabsTikTokStreamKeyGenerator/).
Streamlabs TikTok LIVE access is required.

## Features

- **Native GUI**: accounts sidebar, masked token entry, Load from PC (Streamlabs
  Desktop LevelDB), Login from Web (PKCE loopback), account eligibility,
  searchable category suggestions, mature toggle, Go Live / End Live, stream
  URL/key with copy, Save Config, Help, Open Live Monitor, update check.
- **CLI (`sltk`)**: every use case is scriptable, with `--json` output, stable
  exit codes, and non-interactive operation.
- **Multiple accounts**: one credential per account, per-account stream
  defaults, active account selection, persisted live state, concurrent streams
  across accounts, recovery with `stream stop --all-stale` / `--id`.
- **Agentic contract**: single-document JSON envelope on stdout, structured
  errors, `--yes` / `--dry-run`, `help --json`, `schema`, `skill`, NDJSON login
  events, detached login with `--wait --login-id`.
- **Security**: tokens in the OS keyring when available (warned `0600` file
  fallback), config dir `0700`, atomic `0600` writes, PKCE S256 + state,
  loopback bound on `127.0.0.1` only, tokens never printed/logged, stream-key
  clipboard writes marked concealed.

## Requirements

- Go 1.27.5 (pinned via `mise.toml`, use `mise exec -- ...`)
- Streamlabs account with TikTok LIVE access (and optionally Streamlabs Desktop
  logged in with TikTok for local token import)

## Run and build

```sh
# Development: GUI with live reload
mise exec -- go tool mygo dev

# Build the packaged desktop app
mise exec -- go tool mygo build

# Build the console CLI (required on Windows because mygo build links the
# Windows GUI subsystem, which has no console stdout/stderr)
mise exec -- go build -o sltk ./cmd/sltk

# Run the CLI without building
mise exec -- go run ./cmd/sltk version --json
```

On macOS/Linux the desktop binary also acts as the CLI: `sltk <command>`, or
no arguments to open the window. On Windows use the console `sltk` binary for
CLI commands and the MyGo-built app for the GUI.

## CLI quick start

```sh
sltk help                     # human help
sltk help --json              # full command tree, flags, exit codes, examples
sltk skill                    # agent guide (markdown)

sltk auth import-local --use  # import tokens from Streamlabs Desktop (PC)
sltk auth login --no-browser  # web PKCE login; prints URL to stderr
sltk auth add --token-file -  # add a token from stdin
sltk accounts list --json
sltk accounts use main
sltk accounts check --json    # refresh identity + eligibility

sltk categories search "software development" --json
sltk categories resolve "Software Development" --json

sltk stream start --title "Friday build" --category "Software Development" --dry-run --json
sltk stream start --title "Friday build" --category "Software Development" --yes --json
sltk stream status --json
sltk stream stop --json
sltk stream stop --all-stale --json

sltk config get
sltk config set title "Friday build"
sltk config set category "Software Development"
sltk config set audienceType 0
sltk config path
sltk doctor --json
sltk update check --json
```

Global flags are accepted before or after the command: `--json`, `--ndjson`,
`--account <selector>`, `--config-dir <dir>`, `--yes`/`-y`, `--dry-run`,
`--timeout <duration>`, `--no-color`, `--verbose`, `--quiet`/`-q`,
`--version`/`-v`, `--help`/`-h`.

Account selection order: `--account` (ID, label, or username) >
`SLOBS_TIKTOK_ACCOUNT` > stored active account > sole account. When several
accounts exist and none is selected, the command fails with a state-conflict
error instead of guessing.

### JSON envelope

With `--json`, stdout carries exactly one document (success or failure):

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

Errors are `{"code","message","hint","retryable","details"}` with `ok:false`
and `data:null`; `warnings` is always an array. Diagnostics and login URLs go
to stderr. `--ndjson` emits event lines (e.g. `login.url`) followed by the
final envelope. Tokens never appear in output or errors. A stream key appears
only in `stream start` data (unless `--key-file PATH` or `--redact`) or with
`stream status --show-key`.

### Exit codes

| Code | Meaning |
|---|---|
| 0 | success (including idempotent no-ops) |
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
| 11 | unsupported environment (e.g. GUI not in this build, callback port unavailable) |
| 130 | interrupted |

### Detached web login

```sh
sltk auth login --detach --no-browser --json   # prints pending data, exit 9
sltk auth login --wait --login-id <id> --json  # poll until succeeded/failed
```

`auth login --manual --code <code>` exchanges a manually supplied code.
Non-TTY invocations never open a browser or prompt; `--no-browser` prints the
login URL to stderr.

## Data and security

Config directory (0700): `--config-dir` > `SLOBS_TIKTOK_CONFIG_DIR` >
`os.UserConfigDir()/slobs-tiktok` (macOS `~/Library/Application Support/slobs-tiktok`,
Linux `~/.config/slobs-tiktok`, Windows `%AppData%\slobs-tiktok`).

- `accounts/<id>.json` (0600): identity, eligibility, stream defaults, and
  persisted live state (stream id, RTMP URL, key, timestamps).
- `tokens/<id>.token` (0600): only present when the OS keyring is unavailable.
  Keyring service `slobs-tiktok`, key `account.<id>`.
- `state.json`: active account.
- `run/login-<id>.json` (0600): pending detached logins.

A legacy Python `config.json` in the working directory or config directory is
migrated once into an account and renamed `config.json.imported`.

Security notes:

- PKCE S256, random `state` (validated when Streamlabs echoes it), loopback
  callback on `127.0.0.1` with single bind, `Cache-Control: no-store` headers,
  bounded timeouts, no token logging, no raw response bodies in errors.
- `stream start` requires `--yes` non-interactively and supports `--dry-run`.
  Stream keys are written to a `0600` file with `--key-file` and omitted from
  stdout.
- Keyring-first tokens with a warned 0600 file fallback on headless Linux or
  systems without a Secret Service.

## Known live-verification items

The Streamlabs v5 `/slobs/tiktok/*` and `/slobs/auth/data` endpoints are
private/undocumented; the client preserves the Python app's wire behavior:

- Token exchange uses GET `/api/v5/slobs/auth/data?code_verifier=&code=`.
- `state` and `code_challenge_method=S256` are sent; Streamlabs may ignore
  `state` (the callback accepts a missing state, rejects a mismatched one).
- Local LevelDB scanning reads `.log` and `.ldb` files raw; compressed SSTables
  may hide tokens. Verify on a real Streamlabs Desktop profile.
- `device_platform=win32`, the 25-rune category query truncation, and the
  synthetic `Other` category are preserved for compatibility.

## Development checks

```sh
gofmt -l .
mise exec -- go vet ./...
mise exec -- go tool mygo vet .
mise exec -- go test ./...
CGO_ENABLED=0 mise exec -- go test ./...
GOOS=windows mise exec -- go build ./cmd/sltk
```
