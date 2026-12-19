# StreamLabs TikTok Go Rewrite Implementation Plan

> **For agentic workers:** REQUIRED SUB-SKILL: Use superpowers:subagent-driven-development (recommended) or superpowers:executing-plans to implement this plan task-by-task. Steps use checkbox (`- [ ]`) syntax for tracking.

**Goal:** Rewrite the Python/PySide6 StreamLabs TikTok stream key generator as a native Go/MyGo app with a shared core, full CLI, multi-account storage, and an agent-friendly JSON contract.

**Architecture:** Pure Go core packages (streamlabs client, auth, local token scan, store, update, use cases) shared by a native MyGo GUI (`app.go`) and a CLI (`internal/cli`). `main.go` dispatches subcommands before `mygo.App.Run()`; `cmd/sltk` is a CLI-only console entrypoint. No web frontend, no new third-party modules.

**Tech Stack:** Go 1.27.5 (mise), `github.com/egoist/mygo` v1.0.0-beta.14, stdlib (`flag`, `net/http`, `crypto/rand`, `crypto/sha256`, `mime/multipart`, `encoding/json`, `os/exec`), existing `golang.org/x/sys` only for Windows file locking.

**Spec:** `docs/superpowers/specs/2026-12-20-streamlabs-tiktok-go-design.md`

## Global Constraints

- Go 1.27.5 via `mise exec -- go ...`; module `github.com/jveko/streamlabs-tiktok-stream-key-generator`; MyGo v1.0.0-beta.14. **No new third-party dependencies.**
- Core packages (`internal/*` except `internal/store` using `mygo.Secrets`) must not import `github.com/egoist/mygo` or `github.com/egoist/mygo/ui`. `internal/cli` must not import `ui`. Only `app.go` and `main.go` import MyGo UI.
- All network methods take `context.Context`, use finite timeouts, and return `*apperr.Error` with stable codes. Never wrap raw response bodies in errors; never include tokens in errors/logs/output.
- Streamlabs wire behavior preserved: base `https://streamlabs.com/api/v5`; Desktop UA; `authorization: Bearer <token>`; `GET /slobs/tiktok/info`; search `?category=` with query truncated to 25 runes and synthetic `{"full_name":"Other","game_mask_id":""}` appended; `POST /slobs/tiktok/stream/start` as multipart form fields (no filename) `title`, `device_platform=win32`, `category`, `audience_type`; `POST /slobs/tiktok/stream/{id}/end`; token exchange is `GET /api/v5/slobs/auth/data?code_verifier=&code=`.
- Config dir `slobs-tiktok` under `os.UserConfigDir()` (override `--config-dir` > `SLOBS_TIKTOK_CONFIG_DIR`); dirs 0700, files 0600, writes atomic (temp + fsync + rename). Tokens never in account JSON or argv.
- JSON CLI envelope: `{"schemaVersion":"1","command":"...","ok":bool,"data":...,"warnings":[...],"error":null|{...}}`, camelCase fields, stdout = data only, stderr = diagnostics. Exit codes: 0 ok, 1 internal, 2 usage, 3 auth/invalid token/no TikTok link, 4 eligibility denied, 5 network/upstream/rate limit, 6 state conflict/already live, 7 not found, 8 confirmation required, 9 pending login, 10 timeout, 11 unsupported, 130 interrupted.
- TDD: write failing tests first for each package, run them, then implement. Subagents do NOT run full multi-package builds or full-suite tests mid-flight and do NOT git commit; the controller integrates and commits.
- Run `gofmt` on edited files. Package test command: `mise exec -- go test ./internal/<pkg>/...`.

## Review Focus

- Token/stream-key leakage: tokens never appear in stdout/stderr/JSON/errors/account JSON; stream key appears only in `stream start` data (unless redacted/key-file) or `stream status --show-key`.
- Keyring fallback and permissions: headless Linux without Secret Service falls back to a 0600 token file with a warning; config dir 0700; no token loss.
- Multi-account isolation: concurrent streams per account, stop only affects the right account's stream id, stale active account handling, sole-account fallback.
- Auth callback safety: wrong/missing state, error param, wrong path, port conflict, timeout/cancellation, no token logged, single bind on 127.0.0.1.
- Concurrent store writes: CLI + GUI read-modify-write does not lose updates; live state persisted before key output; idempotent start/stop.
- CLI parsing edge cases: flags before/after command, `--json` errors still valid JSON, non-TTY never prompts, unknown command exits 2.

---

### Task 0: Shared errors and build info (controller, before wave 1)

**Files:** Create `internal/apperr/apperr.go`, `internal/buildinfo/buildinfo.go`.

**Interfaces:**
```go
package apperr
type Code string
const (
    CodeUsage Code = "usage"; CodeInternal Code = "internal_error"
    CodeAuthRequired Code = "auth_required"; CodeInvalidToken Code = "invalid_token"
    CodeNoTikTokLink Code = "no_tiktok_link"; CodeEligibilityDenied Code = "eligibility_denied"
    CodeNetwork Code = "network_error"; CodeUpstream Code = "upstream_error"; CodeRateLimited Code = "rate_limited"
    CodeAlreadyLive Code = "already_live"; CodeStateConflict Code = "state_conflict"
    CodeNotFound Code = "not_found"; CodeConfirmation Code = "confirmation_required"
    CodeLoginPending Code = "login_pending"; CodeTimeout Code = "timeout"; CodeUnsupported Code = "unsupported"
)
type Error struct { Code Code `json:"code"`; Message string `json:"message"`; Hint string `json:"hint,omitempty"`; Retryable bool `json:"retryable"`; Details map[string]any `json:"details,omitempty"` }
type Warning struct { Code string `json:"code"`; Message string `json:"message"` }
func New(code Code, message string) *Error
func (e *Error) Error() string
```
`internal/buildinfo`: `var Version = "0.1.0"`.

---

### Task 1: `internal/streamlabs` — Streamlabs v5 client

**Files:** Create `internal/streamlabs/client.go`, `internal/streamlabs/client_test.go`.

**Interfaces (produced):**
```go
package streamlabs
const DefaultBaseURL = "https://streamlabs.com/api/v5"
const DesktopUserAgent = "Mozilla/5.0 (Windows NT 10.0; Win64; x64) AppleWebKit/537.36 (KHTML, like Gecko) StreamlabsDesktop/1.17.0 Chrome/122.0.6261.156 Electron/29.3.1 Safari/537.36"
type Client struct { Token string; BaseURL string; HTTP *http.Client }
func New(token string) *Client
type User struct { Username string `json:"username"`; DisplayName string `json:"display_name,omitempty"`; OpenID string `json:"open_id,omitempty"`; UnionID string `json:"union_id,omitempty"`; AvatarURL string `json:"avatar_url,omitempty"` }
type ApplicationStatus struct { Status string `json:"status,omitempty"` }
type Category struct { FullName string `json:"full_name"`; GameMaskID string `json:"game_mask_id"`; Synthetic bool `json:"-"` }
type Info struct { Platform string `json:"platform,omitempty"`; Reason *int `json:"reason,omitempty"`; CanBeLive *bool `json:"can_be_live,omitempty"`; User User `json:"user"`; ApplicationStatus ApplicationStatus `json:"application_status"`; Categories []Category `json:"categories,omitempty"` }
type StartResult struct { ID string `json:"id"`; RTMP string `json:"rtmp"`; Key string `json:"key"`; BroadcastID string `json:"broadcast_id,omitempty"` }
func (c *Client) Info(ctx context.Context) (*Info, error)
func (c *Client) Search(ctx context.Context, query string) ([]Category, error)
func (c *Client) Start(ctx context.Context, title, categoryID, audienceType string) (*StartResult, error)
func (c *Client) End(ctx context.Context, streamID string) error
```

**Behavior:**
- BaseURL empty → DefaultBaseURL; trim trailing `/`. HTTP nil → client with 30s timeout. Empty token → `apperr.CodeAuthRequired`.
- Requests set `User-Agent: DesktopUserAgent` and `authorization: Bearer <token>`. Read response bodies limited to 1 MiB.
- Error mapping helper (shared): network errors → `CodeNetwork` (Retryable true, message without token); 401/403 → `CodeInvalidToken`; 429 → `CodeRateLimited` (Retryable true); other non-2xx → `CodeUpstream`; malformed JSON → `CodeUpstream` with safe message. Extract upstream error code/message from JSON (`error` string/map, `message`, `success:false`) and truncate to ~200 chars; `user_already_live` → `CodeAlreadyLive`; `user_has_no_live_auth`/`scope_not_authorized`/`scope_permission_missed` → `CodeEligibilityDenied`. Never put raw body or request headers in errors.
- `Info`: GET `/slobs/tiktok/info`. 200 empty body or JSON `success:false` → `CodeNoTikTokLink`. Parse `Info`. Preserve `can_be_live` presence via `*bool`.
- `Search`: empty query returns empty slice, nil error, no request. Truncate query to 25 runes; GET `/slobs/tiktok/info?category=<escaped>`. On success append `Category{FullName:"Other", GameMaskID:"", Synthetic:true}` unconditionally (even if already present? match original: append always). Missing/non-array `categories` → `CodeUpstream`.
- `Start`: POST multipart to `/slobs/tiktok/stream/start` using `multipart.Writer.CreateFormField` for `title`, `device_platform` (`win32`), `category`, `audience_type` (default `"0"` if empty). Success requires non-empty `id`, `rtmp`, `key`; otherwise map upstream error (or `CodeUpstream` "incomplete stream start response"). Return result.
- `End`: empty streamID → `CodeUsage`. POST `/slobs/tiktok/stream/<url.PathEscape(id)>/end`; 200 with `success:true` → nil; `success:false` → `CodeUpstream`.

**Tests (`client_test.go`, httptest):** Info headers/path/method and parsing (`can_be_live` true/false/absent); 401/403→invalid_token; 429→rate_limited; empty body/`success:false`→no_tiktok_link; invalid JSON→upstream. Search truncation to 25 runes, query escaping, synthetic Other appended, empty query no request. Start multipart fields/values/no filename, success result, missing key→upstream, `user_already_live`→already_live, auth/network errors. End path escaping, success true/false, errors. Context cancellation → network error or context error handled (assert error non-nil with CodeNetwork or context).

---

### Task 2: `internal/auth` — PKCE, loopback, exchange, browser

**Files:** Create `internal/auth/auth.go`, `internal/auth/browser.go`, `internal/auth/auth_test.go`.

**Interfaces (produced):**
```go
package auth
const DefaultBaseURL = "https://streamlabs.com"
const DesktopUserAgent = "Mozilla/5.0 (Windows NT 10.0; Win64; x64) AppleWebKit/537.36 (KHTML, like Gecko) StreamlabsDesktop/1.20.4 Chrome/122.0.6261.156 Electron/29.3.1 Safari/537.36"
type PKCE struct { Verifier string; Challenge string }
func NewPKCE() (PKCE, error)
func GenerateState() (string, error)
func FreePort() (int, error)
func AuthURL(baseURL string, port int, challenge, state string) string
type Config struct { HTTP *http.Client; BaseURL string; OpenBrowser func(url string) error }
type ExchangeResult struct { Token string; PlatformID string; PlatformUsername string }
type Callback struct { /* internal */ }
func StartCallback(port int, expectedState string) (*Callback, error)
func (c *Callback) Port() int
func (c *Callback) Wait(ctx context.Context) (string, error)
func (c *Callback) Close() error
func Exchange(ctx context.Context, cfg Config, code, verifier string) (*ExchangeResult, error)
type LoginOptions struct { Timeout time.Duration; CallbackPort int; NoBrowser bool; OnURL func(string) }
func Login(ctx context.Context, cfg Config, opts LoginOptions) (*ExchangeResult, error)
func OpenBrowser(url string) error
```

**Behavior:**
- PKCE: verifier = 64 random bytes hex (128 chars); challenge = unpadded base64url SHA-256 of verifier. State = 32 random bytes hex.
- `AuthURL`: `<base>/slobs/login?skip_splash=true&external=electron&tiktok&force_verify&origin=slobs&port=<port>&code_challenge=<escaped>&code_flow=true&code_challenge_method=S256&state=<escaped>` (keep bare `tiktok`/`force_verify` flags; escape values).
- `StartCallback`: bind `127.0.0.1:<port>` once (`port==0` ephemeral); error if bind fails → `apperr.CodeUnsupported` ("callback port unavailable"). Serve GET only; accept paths `/` and `/callback`; other paths return 404 without completing. Callback path: parse query with exactly one `code`; provider `error` present → 400 + signal error `CodeAuthRequired`; require `success=true` and non-empty `code`; if `state` is present it must match expected (constant-time); if absent accept (Streamlabs compatibility; document with comment); first callback completes and closes listener; subsequent requests get 400/404 without re-signaling. Response headers: `Content-Type: text/html; charset=utf-8`, `Cache-Control: no-store`, `Pragma: no-cache`, `Referrer-Policy: no-referrer`, `X-Content-Type-Options: nosniff`, `Content-Security-Policy: default-src 'none'`; minimal static HTML, never echo query/token/code. Never log requests. Server timeouts: ReadHeaderTimeout 5s, ReadTimeout 10s, WriteTimeout 10s, IdleTimeout 15s.
- `Wait`: wait for result or ctx; on deadline → `CodeTimeout`; on cancel return ctx.Err(); always shutdown/close listener and mark closed. `Close` idempotent, unblocks Wait with error.
- `Exchange`: GET `<base>/api/v5/slobs/auth/data?code_verifier=<>&code=<>` with DesktopUserAgent and headers `Accept: */*`, `Accept-Language: en-US`, `Sec-Fetch-Site: cross-site`, `Sec-Fetch-Mode: cors`, `Sec-Fetch-Dest: empty`. Limit body 1 MiB. Require HTTP 200 (401/403→invalid_token? use `CodeAuthRequired` for exchange-level failures; 429→rate_limited; other non-200→upstream; network→network_error). JSON: `{"success":bool,"data":{"oauth_token":string,"platform_id":string|number,"platform_username":string}}`; success false or missing token → `CodeAuthRequired` with generic message (no body echo). Convert platform_id (string or number) to string; tolerate missing. Never log token.
- `Login`: default Timeout 5m. Generate PKCE + state, StartCallback(opts.CallbackPort, state), defer Close. URL = AuthURL(cfg.BaseURL, cb.Port(), pkce.Challenge, state). Call opts.OnURL(url) if non-nil. If !opts.NoBrowser && cfg.OpenBrowser != nil → call it and ignore error. Apply timeout to ctx, Wait for code, Exchange. No token in errors.
- `OpenBrowser`: validate scheme http/https; darwin `open <url>`, windows `rundll32 url.dll,FileProtocolHandler <url>`, linux `xdg-open <url>` (fallback `gio open <url>`); no shell; return error if all fail.

**Tests:** PKCE verifier len 128 hex, deterministic S256 challenge, randomness; AuthURL contains all params incl. `code_challenge_method=S256`, `state`, bare flags; callback success with matching state; wrong state rejected; missing state accepted; error param rejected; wrong path 404 keeps waiting then valid callback succeeds; response headers checked; bind conflict error; timeout → CodeTimeout; cancel returns context.Canceled; Exchange httptest asserts method/query/headers, parses oauth_token + platform_id/username (string and numeric), failure mappings, 1MiB-ish; Login end-to-end with httptest server as BaseURL and fake OpenBrowser/OnURL performing an HTTP GET to `http://127.0.0.1:<port>/?success=true&code=abc&state=<state>` (extract port/state from AuthURL), returns ExchangeResult; NoBrowser does not call OpenBrowser; timeout test. OpenBrowser invalid scheme error.

---

### Task 3: `internal/localtoken` — Streamlabs Desktop LevelDB scan

**Files:** Create `internal/localtoken/scan.go`, `internal/localtoken/scan_test.go`.

**Interfaces (produced):**
```go
package localtoken
type Stats struct { FilesScanned int; FilesMatched int; FilesSkipped int }
func DefaultDir() (string, error)            // os.UserConfigDir()/slobs-client/Local Storage/leveldb
func DefaultPatterns() ([]string, error)     // *.log, *.ldb in DefaultDir
func PatternsForPath(p string) ([]string, error) // "" => DefaultPatterns; dir => join *.log,*.ldb; glob meta => {p}; other non-dir => join as dir
func Scan(patterns []string) ([]string, Stats, error)
```

**Behavior:** Expand each pattern with `filepath.Glob` (bad pattern → `apperr.CodeUsage`); dedupe files; `os.Lstat` each: skip symlinks and non-regular files (`FilesSkipped++`), skip files > 64 MiB (`FilesSkipped++`); sort by ModTime desc, path asc; read file (error → skip, `FilesSkipped++`), increment `FilesScanned`; remove NUL bytes; regex `(?i)"apiToken":"([0-9a-f]+)"`; take matches in reverse order (last write first), dedupe globally case-insensitively keeping first; increment `FilesMatched` if a file had matches; return tokens newest-file-first.

**Tests:** temp dir fixtures with NUL-separated UTF-16-like content, multiple tokens, `.log` + `.ldb`, mtime ordering, dedupe, symlink skipped (if supported), PatternsForPath variants, bad glob error, missing dir returns empty + nil error.

---

### Task 4: `internal/store` — accounts, state, tokens, locking, migration

**Files:** Create `internal/store/store.go` (+ `lock_unix.go`, `lock_windows.go`, `store_test.go`); may split account/state helpers.

**Interfaces (produced):**
```go
package store
const DirName = "slobs-tiktok"
const KeyringService = "slobs-tiktok"
type Option func(*Store)
func WithoutKeyring() Option
func ConfigDir(flagValue string) (string, error) // flag > SLOBS_TIKTOK_CONFIG_DIR > os.UserConfigDir()/slobs-tiktok
func Open(dir string, opts ...Option) (*Store, error) // mkdir dir/accounts/tokens/run 0700; chmod dir 0700
func (s *Store) Dir() string

type Identity struct { PlatformID string `json:"platformId,omitempty"`; Username string `json:"username,omitempty"`; DisplayName string `json:"displayName,omitempty"`; OpenID string `json:"openId,omitempty"`; Source string `json:"source,omitempty"`; VerifiedAt string `json:"verifiedAt,omitempty"` }
type Eligibility struct { CanBeLive *bool `json:"canBeLive,omitempty"`; ApplicationStatus string `json:"applicationStatus,omitempty"`; Reason *int `json:"reason,omitempty"`; CheckedAt string `json:"checkedAt,omitempty"` }
type Defaults struct { Title string `json:"title,omitempty"`; Category string `json:"category,omitempty"`; CategoryID string `json:"categoryId,omitempty"`; AudienceType string `json:"audienceType,omitempty"` }
type LiveState struct { StreamID string `json:"streamId"`; RTMP string `json:"rtmp"`; Key string `json:"key,omitempty"`; Title string `json:"title,omitempty"`; Category string `json:"category,omitempty"`; CategoryID string `json:"categoryId,omitempty"`; AudienceType string `json:"audienceType,omitempty"`; StartedAt string `json:"startedAt"` }
type Account struct { SchemaVersion int `json:"schemaVersion"`; ID string `json:"id"`; Label string `json:"label,omitempty"`; Identity Identity `json:"identity,omitempty"`; Eligibility Eligibility `json:"eligibility,omitempty"`; Defaults Defaults `json:"defaults,omitempty"`; Live *LiveState `json:"live,omitempty"`; CreatedAt string `json:"createdAt,omitempty"`; UpdatedAt string `json:"updatedAt,omitempty"` }
type State struct { SchemaVersion int `json:"schemaVersion"`; ActiveAccount string `json:"activeAccount,omitempty"` }
type PendingLogin struct { LoginID string `json:"loginId"`; Verifier string `json:"verifier"`; State string `json:"state"`; CallbackPort int `json:"callbackPort"`; URL string `json:"url"`; ExpiresAt string `json:"expiresAt"`; Status string `json:"status"`; AccountID string `json:"accountId,omitempty"`; ErrorCode string `json:"errorCode,omitempty"`; ErrorMessage string `json:"errorMessage,omitempty"`; Label string `json:"label,omitempty"`; Use bool `json:"use,omitempty"` }

func MakeAccountID(platformID, username, openID, token string) string
func (s *Store) ListAccounts() ([]Account, error) // sorted by ID
func (s *Store) GetAccount(id string) (*Account, error) // not found => apperr.CodeNotFound
func (s *Store) SaveAccount(a *Account) error // sets schemaVersion 1, timestamps; 0600 atomic
func (s *Store) UpdateAccount(id string, mutate func(*Account) error) (*Account, error)
func (s *Store) DeleteAccount(id string) error // file + token; clears active if matching
func (s *Store) ActiveAccount() (string, error) // "" if none
func (s *Store) SetActiveAccount(id string) error // "" clears; non-empty must exist
func (s *Store) Token(id string) (string, error) // keyring then file; missing => apperr.CodeAuthRequired
func (s *Store) SetToken(id, token string) (backend string, err error) // "keyring" or "file"
func (s *Store) DeleteToken(id string) error
func (s *Store) MigrateLegacy(cwd string) (migrated bool, accountID string, err error)
func (s *Store) SavePendingLogin(p *PendingLogin) error
func (s *Store) GetPendingLogin(loginID string) (*PendingLogin, error)
```

**Behavior:**
- Account IDs: sanitize lowercase `[a-z0-9._-]`, collapse invalid runs to `-`, trim `-.` from both ends, max 80 chars; priority platformID → `tt-…`, else openID → `oid-…`, else username (lowercase, strip leading `@`) → `u-…`, else `h-<sha256(token) hex[:16]>`; empty sanitized falls through to next/hash. IDs validated on every file operation (no path traversal).
- Token backend: keyring via `mygo.Secrets.Service(KeyringService)` key `account.<id>` (bytes UTF-8). `SetToken`: if keyring enabled and Set succeeds → delete stale file, return "keyring"; if keyring fails (ErrUnsupported or any error) → atomic write `tokens/<id>.token` 0600, return "file". `Token`: try keyring when enabled; on success return; else read file; else `apperr.CodeAuthRequired` message "no token for account <id>". `DeleteToken`: best-effort keyring delete + remove file (ignore not-exist). WithoutKeyring skips keyring entirely. Allow injecting a fake keyring backend unexported for tests.
- Atomic write: temp file in same dir, chmod 0600 before write, write, Sync, Close, Rename; cleanup temp on error. `SaveAccount`/`UpdateAccount`/`DeleteAccount`/`SetActiveAccount`/`SavePendingLogin` acquire one exclusive advisory lock on `<dir>/.lock`; `UpdateAccount` must not deadlock by calling locked `SaveAccount`. Reads use atomic rename safety (no lock).
- Lock: `lock_unix.go` (`//go:build !windows`) `syscall.Flock` LOCK_EX on `.lock` opened 0600; `lock_windows.go` (`//go:build windows`) uses `golang.org/x/sys/windows` `LockFileEx` on a file handle. Unlock+close always. Ensure `GOOS=windows go build ./internal/store` compiles if feasible.
- `MakeAccountID` deterministic; tests cover all branches and injection attempts (`../`, `/`, spaces, uppercase).
- `MigrateLegacy(cwd)`: if any account exists → (false,"",nil). Check `cwd/config.json`, then `<dir>/config.json`; parse `{title, game, audience_type, token}`. On first file with non-empty token: `id = MakeAccountID("","","",token)`, account with Identity{Source:"legacy"}, Defaults{Title: title, Category: game, AudienceType: audience_type or "0"}, timestamps; `SetToken`; `SaveAccount` (under lock; ensure no deadlock); if active empty set active; rename legacy file to `config.json.imported` (ignore rename errors); return (true,id,nil). If no legacy token found → (false,"",nil).
- Pending login: loginID must match `^[A-Za-z0-9_-]{1,64}$`; else `apperr.CodeNotFound`/usage; file `run/login-<id>.json` 0600 atomic; default Status "pending" if empty; Get missing → `apperr.CodeNotFound`.
- Timestamps RFC3339 UTC strings via `time.Now().UTC().Format(time.RFC3339)`; `SaveAccount`/`UpdateAccount` set `SchemaVersion=1`, `CreatedAt` if empty, `UpdatedAt` now.

**Tests:** WithoutKeyring temp dir; ConfigDir precedence with t.Setenv; Open creates 0700 dirs; account CRUD + sorted list + UpdateAccount increments/persists + not-found error codes; permissions 0600 on account/token files; token fallback file contains token, SetToken returns "file"; fake keyring success returns "keyring" and removes file; keyring failure falls back; DeleteAccount clears active and removes token; SetActiveAccount validation/clear; MakeAccountID table; concurrent UpdateAccount goroutines preserve all appends (lock test); MigrateLegacy success/rename/no-op when accounts exist/empty token; pending login save/get/validation/0600.

---

### Task 5: `internal/update` — version compare and GitHub release check

**Files:** Create `internal/update/update.go`, `internal/update/update_test.go`.

**Interfaces (produced):**
```go
package update
type Release struct { Current string `json:"current"`; Latest string `json:"latest"`; UpdateAvailable bool `json:"updateAvailable"`; URL string `json:"url,omitempty"`; Notes string `json:"notes,omitempty"` }
type Checker struct { Repo string; HTTP *http.Client; BaseURL string }
func DefaultChecker() *Checker // Repo "jveko/streamlabs-tiktok-stream-key-generator"
func (c *Checker) Check(ctx context.Context, current string) (*Release, error)
func CheckLatest(ctx context.Context, current string) (*Release, error)
func Compare(a, b string) int
```

**Behavior:** `Compare` semver-ish: strip `v`, ignore build metadata after `+`, numeric dot fields (missing = 0), prerelease after `-` sorts lower than release; prerelease identifiers compare numeric when both numeric, else lexical; invalid versions fall back to lexical comparison with numeric-aware? Keep deterministic and tested. `Check`: BaseURL default `https://api.github.com`; GET `/repos/<repo>/releases/latest` with `Accept: application/vnd.github+json`, `User-Agent: sltk/<current>`, 10s timeout if HTTP nil; decode `tag_name`, `html_url`, `body`; Latest = strip leading `v`; UpdateAvailable = Compare(latest, current) > 0; errors: network → CodeNetwork retryable; 429 or 403 with rate limit → CodeRateLimited retryable; 404 → CodeUpstream "no release found"; other non-200 → CodeUpstream; empty tag → CodeUpstream.

**Tests:** Compare table (`v0.1.0` vs `0.1.0`; 0.9.0 < 0.10.0; 1.0.0-alpha.1 < 1.0.0-alpha.2 < 1.0.0-beta < 1.0.0; 0.1.0 < 0.1.1; invalid). httptest Check headers/path/update-available true/false/equal, errors 404/500/403/429/network.

---

### Task 6: `internal/core` — shared use cases

**Files:** Create `internal/core/core.go`, `internal/core/core_test.go` (may split by concern).

**Interfaces (produced):**
```go
package core
type API interface {
    Info(ctx context.Context) (*streamlabs.Info, error)
    Search(ctx context.Context, query string) ([]streamlabs.Category, error)
    Start(ctx context.Context, title, categoryID, audienceType string) (*streamlabs.StartResult, error)
    End(ctx context.Context, streamID string) error
}
type Service struct {
    Store *store.Store
    NewAPI func(token string) API // nil/zero => streamlabs.New
    Now func() time.Time          // nil => time.Now
    ScanTokens func(patterns []string) ([]string, localtoken.Stats, error) // nil => localtoken.Scan
}
func New(st *store.Store) *Service
type AddOptions struct { Label string; Source string; PlatformID string; PlatformUsername string; MakeActive bool }
type AddedAccount struct { Account store.Account `json:"account"`; Created bool `json:"created"`; TokenBackend string `json:"tokenBackend"`; Warnings []apperr.Warning `json:"warnings"` }
func (s *Service) ResolveAccount(selector string) (*store.Account, error)
func (s *Service) AddAccount(ctx context.Context, token string, opts AddOptions) (*AddedAccount, error)
func (s *Service) RefreshAccount(ctx context.Context, id string) (*store.Account, error)
func (s *Service) SearchCategories(ctx context.Context, accountID, query string) ([]streamlabs.Category, error)
func (s *Service) ResolveCategory(ctx context.Context, accountID, query string) (*streamlabs.Category, error)
type StartRequest struct { Title, Category, CategoryID string; Mature bool; MatureSet bool; Force bool }
type StartPlan struct { AccountID string `json:"accountId"`; Username string `json:"username"`; Title string `json:"title"`; CategoryName string `json:"categoryName"`; CategoryID string `json:"categoryId"`; AudienceType string `json:"audienceType"`; Mature bool `json:"mature"`; ApplicationStatus string `json:"applicationStatus,omitempty"`; AlreadyLive bool `json:"alreadyLive"` }
func (s *Service) PreviewStart(ctx context.Context, accountID string, req StartRequest) (*StartPlan, error)
type StartOutcome struct { Account store.Account; Plan StartPlan; AlreadyLive bool; Warnings []apperr.Warning }
func (s *Service) StartStream(ctx context.Context, accountID string, req StartRequest) (*StartOutcome, error)
type StopOutcome struct { AccountID string `json:"accountId"`; StreamID string `json:"streamId"`; Changed bool `json:"changed"`; AlreadyStopped bool `json:"alreadyStopped"` }
func (s *Service) StopStream(ctx context.Context, accountID, streamID string) (*StopOutcome, error)
func (s *Service) StopAllStale(ctx context.Context) ([]StopOutcome, error)
type ImportOptions struct { Patterns []string; Use bool }
type ImportFailure struct { Code apperr.Code `json:"code"`; Message string `json:"message"`; Hint string `json:"hint,omitempty"` }
type ImportResult struct { FilesScanned int `json:"filesScanned"`; Candidates int `json:"candidates"`; Added []AddedAccount `json:"added"`; Invalid []ImportFailure `json:"invalid"` }
func (s *Service) ImportLocal(ctx context.Context, opts ImportOptions) (*ImportResult, error)
func (s *Service) DeleteAccount(id string, force bool) error
```

**Behavior:**
- `ResolveAccount`: selector trimmed; if empty use env `SLOBS_TIKTOK_ACCOUNT`; if still empty: state active id (if it exists return; if stale treat as no active); if active empty: 0 accounts → `CodeAuthRequired` hint to login; 1 account → return it; >1 → `CodeStateConflict` hint `--account` / `accounts use`, Details{"candidates":[ids]}. With selector: match ID exact, else label EqualFold, else Identity.Username EqualFold; none → `CodeNotFound`.
- `AddAccount`: trim token; empty → `CodeAuthRequired`. Call API.Info; propagate error. `username` = first non-empty of info.User.Username, opts.PlatformUsername. Derive id via `store.MakeAccountID(opts.PlatformID, username, info.User.OpenID, token)`. If GetAccount(id) not found and username non-empty, find existing account with EqualFold username → reuse its ID. Build or update: on create CreatedAt=now, defaults zero; preserve existing Defaults/Live/CreatedAt/Label when empty; update Label if opts.Label non-empty; Identity fields (PlatformID preserve if opts.PlatformID empty; Username/DisplayName/OpenID; Source set opts.Source or "token" on create, set if non-empty on update; VerifiedAt=now); Eligibility from info (copy CanBeLive pointer, ApplicationStatus, Reason, CheckedAt=now); UpdatedAt=now. `SetToken` → warning `file_token_store` if backend=="file". Save account. If info.CanBeLive != nil && !*info.CanBeLive add warning `not_eligible`. If opts.MakeActive or ActiveAccount()=="" → SetActiveAccount(id). Warnings non-nil slice. Never include token.
- `RefreshAccount`: GetAccount; Token; API.Info; UpdateAccount set username/displayName/openID + eligibility + UpdatedAt; return updated. Missing token errors propagate.
- `SearchCategories(accountID, query)`: GetAccount, Token, API.Search(query). Empty query returns empty slice (API handles).
- `ResolveCategory(accountID, query)`: trim query; empty → `CodeUsage`; search via API.Search; exact `FullName == query` (case-sensitive); if none → `CodeNotFound` message `category not found: <query>`, hint "choose a suggestion or pass --category-id", Details{"suggestions": names up to 8}.
- Start resolution: title = first non-empty req.Title / account.Defaults.Title, must be non-empty else `CodeUsage` hint pass --title or config set title. Category: if req.CategoryID non-empty → use it, name = first non-empty req.Category / (defaults.Category if req.CategoryID==defaults.CategoryID); else query = first non-empty req.Category / account.Defaults.Category; if query empty and defaults.CategoryID non-empty → use defaults.CategoryID+defaults.Category; else if query non-empty → ResolveCategory; else `CodeUsage` "category is required". Reject resolved empty categoryID unless name == "Other" (or user-supplied CategoryID non-empty). AudienceType: if req.MatureSet "1"/"0" else defaults.AudienceType or "0"; Mature = audienceType=="1".
- Eligibility check: call API.Info; map error; if info.CanBeLive != nil && !*info.CanBeLive → `CodeEligibilityDenied` Details{"canBeLive":false,"applicationStatus":info.ApplicationStatus.Status}; on success, update stored identity username + eligibility (checkedAt now). Plan fields from resolved values + info application status + AlreadyLive = account.Live != nil.
- `PreviewStart`: GetAccount, Token, resolve + Info check, update eligibility in store (UpdateAccount), return plan. No Start call.
- `StartStream`: GetAccount; if account.Live != nil && !req.Force → return StartOutcome{Account:*account, Plan: planFromLive(account), AlreadyLive:true, Warnings: []} without network. Else resolve plan (as above, including Info eligibility check; keep info for single update), call API.Start(plan.Title, plan.CategoryID, plan.AudienceType); on success UpdateAccount set Identity.Username + Eligibility + Live=&store.LiveState{StreamID,RTMP,Key,Title:plan.Title,Category:plan.CategoryName,CategoryID:plan.CategoryID,AudienceType:plan.AudienceType,StartedAt:now}; Live persisted with key. If UpdateAccount fails after Start → `CodeInternal` error with Details{"streamId","rtmpUrl","streamKey"} so caller can recover. Return outcome.
- `StopStream(accountID, streamID)`: GetAccount; Token; target = streamID or account.Live.StreamID; if target empty → AlreadyStopped true Changed false; call API.End(target); on error propagate; if account.Live != nil && account.Live.StreamID == target → UpdateAccount set Live=nil; return Changed true, StreamID target. `StopAllStale`: ListAccounts; for accounts with Live != nil call StopStream(account.ID, ""); collect outcomes; return outcomes + first error if any.
- `ImportLocal`: patterns = opts.Patterns or localtoken.DefaultPatterns() (map error via apperr if not already); call ScanTokens; error propagate; for each token call AddAccount(ctx, token, AddOptions{Source:"desktop_scan"}); success → append; failure → extract *apperr.Error (or internal) into ImportFailure; after loop if opts.Use && len(Added)>0 → SetActiveAccount(Added[0].Account.ID). Return ImportResult with FilesScanned=stats.FilesScanned, Candidates=len(tokens), non-nil Added/Invalid slices. Never include token text.
- `DeleteAccount(id, force)`: GetAccount; if Live != nil && !force → `CodeStateConflict` hint "stop the stream first or pass --force"; else Store.DeleteAccount(id).

**Tests (fake API via function; temp store WithoutKeyring):** ResolveAccount (selector precedence ID/label/username, env, active, stale active, sole, ambiguous, none, unmatched); AddAccount create/update-by-id/update-by-username, token never in JSON of AddedAccount, file backend warning, not_eligible warning, auto-active/first; RefreshAccount updates fields/eligibility and keeps defaults; Search/ResolveCategory exact, Other, not found suggestions, empty query; PreviewStart defaults/category/audience/maturity/eligibility denied/title missing/category missing; StartStream persists live before outcome, idempotent reuse without network, force restarts, API error propagate, save-after-start error details; StopStream clears live, idempotent no-live, explicit id, error leaves state; StopAllStale; ImportLocal with fake scan (multiple tokens, invalid token collected, use sets active, no tokens), DeleteAccount live guard/force.

---

### Task 7: `internal/cli` + `cmd/sltk`

**Files:** Create `internal/cli/cli.go`, `internal/cli/deps.go` (or merged), `internal/cli/help.go`, `internal/cli/auth.go`, `internal/cli/accounts.go`, `internal/cli/stream.go`, `internal/cli/config.go`, `internal/cli/extra.go`, tests `internal/cli/*_test.go`; create `cmd/sltk/main.go`.

**Interfaces (produced):**
```go
package cli
type Deps struct {
    Version string
    Stdin io.Reader; Stdout io.Writer; Stderr io.Writer
    IsTTY bool
    Now func() time.Time
    OpenStore func(dir string) (*store.Store, error)
    NewAPI func(token string) core.API
    Login func(ctx context.Context, cfg auth.Config, opts auth.LoginOptions) (*auth.ExchangeResult, error)
    Exchange func(ctx context.Context, cfg auth.Config, code, verifier string) (*auth.ExchangeResult, error)
    OpenBrowser func(url string) error
    Scan func(patterns []string) ([]string, localtoken.Stats, error)
    UpdateCheck func(ctx context.Context, current string) (*update.Release, error)
    StartDetached func(loginID, configDir string) error
    RunGUI func(account string) error // nil => exit 11 for gui
    AuthBaseURL string
    KeyringProbe func() error // nil => skip keyring probe in doctor
    PollInterval time.Duration // default 200ms
}
func DefaultDeps(version string) *Deps
func Run(args []string, dep *Deps) int
```
`cmd/sltk/main.go`: `func main(){ os.Exit(cli.Run(os.Args[1:], cli.DefaultDeps(buildinfo.Version))) }` (no GUI; gui prints error exit 11). `Deps` nil fields get real defaults via a `withDefaults` method; tests set explicit fakes + `OpenStore` using `store.Open(dir, store.WithoutKeyring())`.

**Global parsing:** Recognized before or after command (skip after `--`): `--json`, `--ndjson` (implies JSON events + final envelope lines), `--account [v]`, `--config-dir [v]`, `--yes`/`-y`, `--dry-run`, `--timeout [duration]`, `--no-color`, `--verbose`, `--quiet`/`-q`, `--version`/`-v`, `--help`/`-h`. Support `--flag=value`. Help: `--help` with no command → global help; with command → command flagset help to stdout exit 0. Unknown command → error usage exit 2 with nearest-match hint. No command → print help exit 0 (root main intercepts no args to GUI). `version` command and `--version` global. Config dir resolved via `store.ConfigDir(global.configDir)`; store opened via dep.OpenStore; call `st.MigrateLegacy(cwd)` best-effort on first use (ignore? log warning on error only in verbose; do not fail command? If migration returns err, emit warning). Core service `core.New(st)` with `NewAPI`, `ScanTokens` wired from deps, `Now`.

**Output helpers:** `envelope{SchemaVersion "1", Command string, OK bool, Data any, Warnings []apperr.Warning, Error *apperr.Error}`; warnings always `[]` not null. Write JSON via `json.Marshal` + newline to stdout (SetEscapeHTML false via Encoder). On error: stdout envelope with ok=false, data=null, error; exit code mapped (context.Canceled→130; apperr code mapping per Global Constraints; unknown→CodeInternal exit 1). Text mode: human lines to stdout, errors `error: <message>` + optional `hint:` to stderr; exit code same. `--quiet` suppresses info lines; `--verbose` logs diagnostics to stderr. `--ndjson`: login emits `{"schemaVersion":"1","event":"login.url",...}` etc + final envelope; other commands emit final envelope line.

**Commands (exact behavior):**
- `version` (and `--version`): text `sltk <version>`; JSON `{version, goVersion, mygoVersion, os, arch}` using `mygo.Version`? Avoid importing mygo in cli? `runtime` + version; mygo version can be passed via `buildinfo.MyGoVersion` constant "1.0.0-beta.14" to keep cli mygo-free. Add to buildinfo.
- `help [--json]`: text usage; JSON command tree descriptors + globalFlags + exitCodes map + env vars (`SLOBS_TIKTOK_CONFIG_DIR`, `SLOBS_TIKTOK_ACCOUNT`) + examples. Include every command listed. `schema`: JSON Schema object describing envelope (draft 2020-12) with success/error variants. `completion <bash|zsh|fish|powershell>` static script mentioning commands; invalid shell usage exit 2. `skill`: markdown agent guide (commands, JSON envelope, exit codes, non-interactive notes, login detach/wait).
- `doctor [--json]`: checks list `{name,status:"ok"|"warn"|"fail",detail}`: config_dir (write probe), keyring (dep.KeyringProbe; nil→warn "not checked"), active_account/token, local_streamlabs (DefaultDir exists), api (if active token: core.RefreshAccount? Use API.Info via dep.NewAPI(token) to avoid changing state; ok/detail username/eligibility), browser (dep.OpenBrowser != nil). Exit 0 if no fail else 1. JSON data `{checks}`; text lines.
- `auth login`: flags `--no-browser`, `--manual`, `--code`, `--login-id`, `--wait`, `--detach`, `--callback-port`, `--label`, `--use`.
  - mutual exclusions: `--manual`+`--detach`/`--login-id` usage; `--detach`+`--login-id` usage; `--login-id` requires `--wait` or works with? Require `--login-id` with `--wait`.
  - foreground: `useBrowser := !noBrowser && dep.IsTTY && !global.json`; cfg := auth.Config{BaseURL: dep.AuthBaseURL, OpenBrowser: dep.OpenBrowser}; opts := auth.LoginOptions{Timeout: timeout or 5m, CallbackPort: flag, NoBrowser: !useBrowser, OnURL: func(u){ print URL to stderr; if ndjson emit event login.url }}. Call dep.Login(ctx,cfg,opts); on success `svc.AddAccount(ctx,res.Token,AddOptions{Label,Source:"web_login",PlatformID:res.PlatformID,PlatformUsername:res.PlatformUsername,MakeActive:use})`; output AddedAccount. In text mode print account username/label and active status; no token.
  - manual: require `--code` or TTY prompt from stdin; generate PKCE/state via auth; port := auth.FreePort(); url := auth.AuthURL(base, port, challenge, state); print URL stderr; if code empty prompt; call dep.Exchange(ctx, cfg, code, pkce.Verifier); add account as above.
  - `--detach`: generate loginID (crypto rand 8 bytes hex), PKCE/state, port FreePort, URL, expiresAt = now+timeout (default 5m); SavePendingLogin{Status:"pending",Label,Use,CallbackPort:port,Verifier,State,URL}; call dep.StartDetached(loginID, st.Dir()); output ok data {status:"pending",loginId,url,callbackPort,expiresAt,hint:...}; exit 9 (envelope ok true, no error? Use data pending — document). Print URL to stderr too.
  - `--wait --login-id <id>`: load pending; if missing → not_found exit 7; loop with ticker/poll interval until Status != "pending" or ExpiresAt passed (timeout → CodeTimeout exit 10; respect ctx cancel); on succeeded load account (AccountID), output AddedAccount-like success (query account); on failed → error with code/message from pending (map code string to apperr.Code); if pending expired → CodeTimeout.
  - hidden subcommand `__auth-helper <loginID>`: reads pending + config dir from `--config-dir` (global); starts auth.StartCallback(port, state); if error or after timeout → update pending failed; wait using ctx timeout until ExpiresAt; Exchange(code, verifier); add account (Label/Use) via core; update pending succeeded + AccountID or failed + ErrorCode/ErrorMessage; exit 0/1; no stdout requirement. `--detach` default StartDetached runs `os.Executable()` with args `__auth-helper <loginID> --config-dir <dir>` detached (stdin nil, stdout/stderr nil; Unix Setsid) and returns. Tests inject StartDetached; helper can be tested by calling internal function with injectable wait/exchange? At minimum test pending file transitions via helper logic with fake Exchange and a generated callback? If too complex, cover pending save/load/poll + `--detach` spawn/exit 9; note untested helper path in report.
- `auth add [--token-file PATH] [--label] [--use]`: path default "-" reads stdin; trim; empty → CodeUsage exit 2; file read limit 64KiB; call AddAccount Source "token"; output AddedAccount. Never echo token.
- `auth import-local [--path P] [--use]`: patterns = localtoken.PatternsForPath(P) (err usage); call `svc.ImportLocal(ctx, ImportOptions{Patterns, Use})`; if FilesScanned==0 add warning `no_local_data`; output ImportResult. Exit: if len(Added)==0 && len(Invalid)>0 → map first Invalid.Code to exit; else 0.
- `auth status [--all]`: no network. Resolve active; list accounts; for each check token present via Token(id) (ignore value). If no accounts or active missing/token missing → error envelope CodeAuthRequired with Details{"accounts":[...]}, exit 3; else ok data {activeAccount, accounts:[{id,label,username,active,tokenPresent,live}]}.
- `auth logout [--yes]`: resolves selected account (global account or active); require --yes non-TTY; TTY prompt y/N; call svc.DeleteAccount(id, false) (if live → conflict) ; output {removed:id}; text "Logged out <id>".
- `accounts list`: data {activeAccount, accounts:[{id,label,username,active,canBeLive,applicationStatus,live}]}; text one per line with `*` active marker.
- `accounts show [id]`: resolve selector (arg or global); copy account with Live.Key="" if live; include hasToken bool; token never shown; data account-like with active/hasToken; text summary.
- `accounts use <id|username|label>`: resolve selector non-empty; SetActiveAccount(account.ID); output {activeAccount:id}.
- `accounts rename <id|selector> <label>`: resolve, UpdateAccount set Label; output account summary.
- `accounts remove <selector> [--yes] [--force]`: confirmation like logout; svc.DeleteAccount(id, force); output {removed:id}.
- `accounts check [selector...]`: targets = args or active; for each resolve id, RefreshAccount; collect results {accountId,username,ok,canBeLive,applicationStatus,error?}; if any auth errors return error envelope? Better always ok data {results}? Agent contract: partial results useful. Define: data {results}; exit 3 if any invalid_token/auth_required/no_tiktok_link, else 5 if any network/upstream, else 0 (eligibility false is still ok with canBeLive:false); on non-zero exit, return error envelope? That loses results unless Details. Use envelope ok=false with error Details{"results":[...]}. Simpler: always envelope ok true data results and exit non-zero? Contradicts spec. Let's choose: if all succeed (network/auth) → ok true data {results} exit 0; if any failures → ok false error {code, message, details:{"results":results}} exit mapped to highest-priority error. Tests check.
- `categories search <query> [--limit N]`: resolve selected account; query required else usage; svc.SearchCategories; apply limit if >0; output categories mapped camelCase `{fullName,gameMaskId,synthetic}` (note JSON tag for GameMaskID output should be `gameMaskId`; use view struct); data {query,categories}; text names.
- `categories resolve <name>`: runtime args join or single arg? Accept one arg (names with spaces quoted); don't join multiple? Use strings.Join(args," ") maybe; define single+ok. Call svc.ResolveCategory; map category; 404 message etc.
- `stream status [--show-key]`: resolve account; output data {accountId,username,live,stream: null|{streamId,rtmpUrl,title,category,categoryId,audienceType,startedAt,streamKey?},canBeLive,applicationStatus}; live true iff account.Live!=nil; include streamKey only if --show-key. Text prints fields.
- `stream start`: flags `--title`, `--category`, `--category-id`, `--mature`, `--yes`, `--dry-run`, `--force`, `--key-file`, `--redact`; detect whether `--mature` was explicitly set via FlagSet.Visit. Resolve account (global account or active). Build StartRequest{MatureSet: explicit}. If `--dry-run`: call svc.PreviewStart; output dryRun data {dryRun:true, accountId, username, title, category:{id,name}, audienceType, mature, alreadyLive, endpoint:"/api/v5/slobs/tiktok/stream/start"}; exit 0; no --yes needed. Otherwise if !yes && !dep.IsTTY → error CodeConfirmation "confirmation required: pass --yes to start a live stream" Details preview fields → exit 8. If !yes && IsTTY → print preview + `Start live? [y/N]` stderr, read line stdin; not y/yes → CodeConfirmation exit 8. Call svc.StartStream; key handling: if --key-file != "" write key 0600 atomically (create parent? no; write via os.WriteFile with temp+rename 0600; error → CodeInternal/usage) and omit Key from output, add StreamKeyFile; else if --redact omit Key. Output data `{accountId,username,live:true,alreadyLive,streamId,rtmpUrl,streamKey?,streamKeyFile?,title,category:{id,name},audienceType,mature,startedAt}`. Text output includes RTMP URL and Key (unless key-file/redact), `--quiet` prints only key (if not redacted) else key file path.
- `stream stop [--id X] [--all-stale]`: if --all-stale: svc.StopAllStale; output data {results}; if error after partial results output ok false? Define: if error return envelope error with Details{"results":[...]}; exit mapped; else ok data {results}. Else resolve account; svc.StopStream(account.ID, id); output data StopOutcome; text "stream stopped"/"already stopped". No --yes.
- `config` subcommands: path/list/get/set as earlier. `config get [key]`: selected account defaults; no key → defaults object; key → {key,value}; invalid key usage. `config set <key> <value>`: selected account; validate key; update via Store.UpdateAccount: title; category (set Category=value, CategoryID=""); categoryId; audienceType (only "0"/"1"); output updated defaults. `config list`: data {accountId,activeAccount,configDir,defaults}. `config path`: text dir; JSON {path}.
- `update check`: call dep.UpdateCheck(ctx, dep.Version); output Release JSON; text `update available: <current> -> <latest> (<url>)` or `up to date (<version>)`.
- `gui`: if dep.RunGUI == nil → error CodeUnsupported "gui is not available in this build" exit 11; else call dep.RunGUI(global.account) and return 0 or mapped error.
- `accounts` etc missing args → usage exit 2 with clear messages.

**Tests (cli package, inject fakes, temp store WithoutKeyring):** global flags before/after command; `--json` envelope shape on success and error (ok false, valid JSON, exit codes); unknown command exit 2; version/help --json/schema/completion/skill; auth add stdin token (fake Info) account saved token not on stdout/stderr; auth login fake flow (adds account, --use, URL on stderr in json); manual login fake exchange; detach pending file + exit 9 + fake StartDetached; wait polling pending succeeded/failed/timeout; auth status/ logout; accounts list/show/use/rename/remove/check; categories search/resolve/notfound suggestions/limit; stream start no --yes non-TTY exit 8; dry-run preview no start call; start with --yes persists live and outputs key; key-file 0600 omits key; redact omits key; quiet; second start alreadyLive; stop idempotent/no-live; stop --all-stale; stream status show-key; config get/set/list/path & category clears categoryId; update check; doctor; gui nil exit 11; non-TTY never prompts (all tests IsTTY false).

---

### Task 8: GUI `app.go` — native MyGo multi-account UI

**Files:** Replace root `app.go` (new), replace root `main_test.go` content for GUI tests or create `app_test.go`. Only edit `app.go` and `app_test.go`; controller owns `main.go`/`main_test.go`.

**Interfaces (produced, package main):**
```go
type guiOptions struct {
    InitialAccount string
    Version string
    Login func(ctx context.Context, cfg auth.Config, opts auth.LoginOptions) (*auth.ExchangeResult, error)
    OpenBrowser func(string) error
    CheckUpdate func(ctx context.Context, current string) (*update.Release, error)
    Now func() time.Time
}
type app struct { /* signals + *core.Service + options */ }
func newApp(svc *core.Service, opts guiOptions) *app
func (a *app) view()
```
`newApp` defaults Login=auth.Login, OpenBrowser=auth.OpenBrowser, CheckUpdate=update.CheckLatest, Now=time.Now; loads accounts from `svc.Store`, selects InitialAccount or active/sole/first; populates selected account signals. Must work without a window (ui.NewTester).

**UI requirements (native ui widgets only; read MyGo docs/ui and `.agents/skills/mygo-skills` maintenance guide first):**
- Window title "StreamLabs TikTok Stream Key Generator". Layout: two columns (or responsive rows) with left panel accounts + add account + account info, right panel stream details + stream control + output.
- Accounts list: each account row shows label/username, active marker, live/eligibility status; clicking selects; use `ui.For` keyed by account ID. Selection loads defaults/title/category/mature/live/stream URL/key/eligibility into signals. Show "No accounts yet — add one below." when empty.
- Add account panel: masked token input (find MyGo password input API; fallback `ui.TextInput` masked if available — do not reveal stored token), label input, button "Add Token" (validates via core.AddAccount in goroutine, posts result), "Load from PC" (core.ImportLocal via svc.ScanTokens; adds accounts), "Login from Web" (auth.Login in goroutine, OnURL not printed, then core.AddAccount Source "web_login"). Disable buttons while busy; show inline notice/error (never modal-only). Clear token draft after success; token never displayed in status/notices.
- Account info section: username, application status, can go live (from stored eligibility; unknown shown as unknown), "Refresh" button (core.RefreshAccount in goroutine), "Set as Default" (store.SetActiveAccount), "Remove" (two-click confirm or dialog; refuses live accounts with inline error; core.DeleteAccount(id,false)). All network work off main thread; signals updated only on main thread via c.Post/ui.Watch/Effect per MyGo rules; use `ui.NewAsync` if appropriate; cancel stale searches.
- Stream details: "Stream Title" TextInput bound to signal; "Game Category" TextInput plus "Search" button (or debounced effect) calling core.SearchCategories in goroutine with generation guard; suggestions list clickable to set category + categoryID; "Enable mature content" checkbox; "Save Config" writes title/category/categoryID/audienceType to account defaults via Store.UpdateAccount (also auto-save on change? at minimum button + maybe effects; keep simple: button + persist on switch? Spec: Save Config button persists; switching accounts preserves unsaved drafts per account? Simpler: signals reload from store per account; Save Config needed to keep defaults; note this in UI; tests assert Save Config persists).
- Stream control: "Go Live" (enabled only when selected account has token, canGoLive true, not busy, not live) calls core.StartStream with current title/categoryID/mature (resolve ID via search when category text changed? StartStream resolves name if CategoryID empty; pass Category=category text, CategoryID=categoryID signal, Title, MatureSet true since checkbox is explicit); disable while busy; on success update stream URL/key, live true, refresh account list; inline error on failure. "End Live" (enabled when live) calls core.StopStream; on success clear URL/key, live false. Show "Stream URL" and "Stream Key" read-only fields (key masked? Original shows readable; copy buttons: "Copy URL" and "Copy Key"; Copy Key uses concealed clipboard via MyGo clipboard options or c method; copy URL normal). Also "Open Live Monitor" opens `https://livecenter.tiktok.com/live_monitor?lang=en-US` with c.OpenURL; "Help" shows help text inline or dialog; "Check for Updates" calls opts.CheckUpdate and shows update notice/link (no startup popup, no donation nag).
- Add stable `.Key("...")` on interactive elements where useful for automation/tests. Inline errors/notices as text signals.
- Tests (`app_test.go`): temp store WithoutKeyring + fake API + fake scanner/login/update. Use `ui.NewTester(a.view, 1100, 760)` (and `tt.Frame()` loops with short deadline waits for async goroutines; no sleeps longer than needed). Cover: initial empty state; add account via token input (fake Info returns username/can_be_live) shows account, info, enables Go Live; Load from PC adds multiple accounts; account switching loads defaults; category search + suggestion click sets category; Go Live shows URL/key and persists live; End Live clears; second account concurrent state isolation (switch accounts shows respective live/not live); copy key uses concealed clipboard? (assert clipboard contains key); Save Config persists defaults; remove account (two-click confirm) removes; error path shows inline error; `tt.Untracked()` empty and `tt.StaticEffects()` empty; run `mise exec -- go tool mygo vet .` (note: vet also checks main.go; controller may update main.go before test run).

---

### Task 9: Root wiring, docs, final verification (controller)

**Files:** `main.go`, `main_test.go`, `internal/buildinfo/buildinfo.go` (already), `README.md`, `AGENTS.md`, `cmd/sltk/main.go` reviewed; `.gitignore` final.

- `main.go`: `func main(){ os.Exit(runMain(os.Args[1:])) }`; if no args → prepend `"gui"`; `runMain` builds `deps := cli.DefaultDeps(appVersion())`; sets `deps.RunGUI = runGUI`; returns `cli.Run(args, deps)`. `appVersion()`: `mygo.App.Version()` if non-empty else `buildinfo.Version`. `runGUI(account string) error`: `dir, err := store.ConfigDir("")`; `st, err := store.Open(dir)`; `st.MigrateLegacy(cwd)` best-effort; `svc := core.New(st)`; `a := newApp(svc, guiOptions{InitialAccount: account, Version: appVersion()})`; `mygo.App.WhenReady(func(){ mygo.NewWindow(mygo.WindowOptions{Title:"StreamLabs TikTok Stream Key Generator", Width:1100, Height:760, MinWidth:900, MinHeight:640, StateKey:"main", Content: ui.View(a.view)}) })`; `return mygo.App.Run()`. Never call RequestSingleInstanceLock in CLI. `gui` error mapping: `RunGUI` returns error; `cli.Run` maps to exit code.
- `main_test.go`: test runMain? Avoid launching real GUI; test appVersion fallback and CLI dispatch with args e.g. `version --json` using `runMain`? runMain uses real stdout; instead structure `runMain(args, deps)`? Controller will add small testable helper; test `handleArgs` or rely on cli tests. Ensure `go test ./...` passes.
- Docs: README rewrite for Go app (features, build via `mise exec -- go tool mygo dev` / `mygo build`, CLI usage examples, JSON/exit codes summary, multi-account, security notes, verification limits); `AGENTS.md` agent guide (commands, JSON contract, exit codes, login detach/wait, no-token-leak rules, key files).
- Final verification: `gofmt -l .`, `mise exec -- go vet ./...`, `mise exec -- go tool mygo vet .`, `mise exec -- go test ./...`, `CGO_ENABLED=0 go test ./...`, `mise exec -- go build ./...`, `GOOS=windows go build ./...` (for cmd/sltk/core; note UI may require platform libs; test at least core+cli), `mise exec -- go tool mygo build` if environment supports, plus real CLI smoke runs with temp `--config-dir` (`version --json`, `help --json`, `accounts list --json`, `auth status --json` exit 3, `config path`, unknown command exit 2). Capture actual output. Dispatch fresh reviewer subagent(s) on the final integrated code (per requesting-code-review), fix Critical/Important, record rulings/minors.

---

## Self-review

- Spec coverage: CLI surface, multi-account model, agentic JSON/exit codes, security requirements, MyGo constraints, parity fixes, docs/build all mapped to Tasks 1–9.
- Type consistency: shared types/names match across Task interfaces (`apperr`, `store.Account/LiveState/PendingLogin`, `core.Service` methods, `auth` types, `cli.Deps`).
- Review focus: each risk mapped to a test task (token leakage/logs, keyring fallback/perms, multi-account isolation, callback safety, concurrency, CLI parsing).
