// Package store persists accounts, stream defaults, live state, tokens,
// active-account selection, pending logins, and legacy config migration.
package store

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
	"time"

	"github.com/egoist/mygo"
	"github.com/jveko/streamlabs-tiktok-stream-key-generator/internal/apperr"
)

const (
	// DirName is the config directory name under the user's config dir.
	DirName = "slobs-tiktok"
	// KeyringService is the keyring service used to store account tokens.
	KeyringService = "slobs-tiktok"
)

// Option configures a Store.
type Option func(*Store)

// WithoutKeyring disables the OS keyring so tokens are stored only in 0600
// files under the store directory.
func WithoutKeyring() Option {
	return func(s *Store) { s.keyring = nil }
}

// secretBackend abstracts the OS keyring for testing.
type secretBackend interface {
	Get(key string) ([]byte, error)
	Set(key string, value []byte) error
	Delete(key string) error
}

type mygoKeyring struct {
	svc mygo.SecretsModule
}

func (k mygoKeyring) Get(key string) ([]byte, error) { return k.svc.Get(key) }
func (k mygoKeyring) Set(key string, value []byte) error {
	return k.svc.Set(key, value)
}
func (k mygoKeyring) Delete(key string) error { return k.svc.Delete(key) }

func withKeyringBackend(b secretBackend) Option {
	return func(s *Store) { s.keyring = b }
}

// Store is the on-disk config store.
type Store struct {
	dir     string
	keyring secretBackend
}

// Identity is the TikTok identity linked to an account.
type Identity struct {
	PlatformID  string `json:"platformId,omitempty"`
	Username    string `json:"username,omitempty"`
	DisplayName string `json:"displayName,omitempty"`
	OpenID      string `json:"openId,omitempty"`
	Source      string `json:"source,omitempty"`
	VerifiedAt  string `json:"verifiedAt,omitempty"`
}

// Eligibility is the cached Streamlabs TikTok live eligibility.
type Eligibility struct {
	CanBeLive         *bool  `json:"canBeLive,omitempty"`
	ApplicationStatus string `json:"applicationStatus,omitempty"`
	Reason            *int   `json:"reason,omitempty"`
	CheckedAt         string `json:"checkedAt,omitempty"`
}

// Defaults are per-account stream defaults.
type Defaults struct {
	Title        string `json:"title,omitempty"`
	Category     string `json:"category,omitempty"`
	CategoryID   string `json:"categoryId,omitempty"`
	AudienceType string `json:"audienceType,omitempty"`
}

// LiveState is the persisted state of an active stream.
type LiveState struct {
	StreamID     string `json:"streamId"`
	RTMP         string `json:"rtmp"`
	Key          string `json:"key,omitempty"`
	Title        string `json:"title,omitempty"`
	Category     string `json:"category,omitempty"`
	CategoryID   string `json:"categoryId,omitempty"`
	AudienceType string `json:"audienceType,omitempty"`
	StartedAt    string `json:"startedAt"`
}

// Account is the persistent record for one TikTok/Streamlabs account.
type Account struct {
	SchemaVersion int         `json:"schemaVersion"`
	ID            string      `json:"id"`
	Label         string      `json:"label,omitempty"`
	Identity      Identity    `json:"identity,omitempty"`
	Eligibility   Eligibility `json:"eligibility,omitempty"`
	Defaults      Defaults    `json:"defaults,omitempty"`
	Live          *LiveState  `json:"live,omitempty"`
	CreatedAt     string      `json:"createdAt,omitempty"`
	UpdatedAt     string      `json:"updatedAt,omitempty"`
}

// State is the store-wide small state file.
type State struct {
	SchemaVersion int    `json:"schemaVersion"`
	ActiveAccount string `json:"activeAccount,omitempty"`
}

// PendingLogin is a detached login attempt stored for later completion.
type PendingLogin struct {
	LoginID      string `json:"loginId"`
	Verifier     string `json:"verifier"`
	State        string `json:"state"`
	CallbackPort int    `json:"callbackPort"`
	URL          string `json:"url"`
	ExpiresAt    string `json:"expiresAt"`
	Status       string `json:"status"`
	AccountID    string `json:"accountId,omitempty"`
	ErrorCode    string `json:"errorCode,omitempty"`
	ErrorMessage string `json:"errorMessage,omitempty"`
	Label        string `json:"label,omitempty"`
	Use          bool   `json:"use,omitempty"`
}

var (
	accountIDRe = regexp.MustCompile(`^[a-z0-9][a-z0-9._-]{0,79}$`)
	loginIDRe   = regexp.MustCompile(`^[A-Za-z0-9_-]{1,64}$`)
)

// ConfigDir resolves the config directory: flag > SLOBS_TIKTOK_CONFIG_DIR >
// os.UserConfigDir()/slobs-tiktok.
func ConfigDir(flagValue string) (string, error) {
	if flagValue != "" {
		return flagValue, nil
	}
	if env := os.Getenv("SLOBS_TIKTOK_CONFIG_DIR"); env != "" {
		return env, nil
	}
	base, err := os.UserConfigDir()
	if err != nil {
		return "", storeErr("cannot determine user config directory", err)
	}
	return filepath.Join(base, DirName), nil
}

// Open creates (or opens) the config dir and its private subdirectories.
func Open(dir string, opts ...Option) (*Store, error) {
	if dir == "" {
		var err error
		dir, err = ConfigDir("")
		if err != nil {
			return nil, err
		}
	}
	dir = filepath.Clean(dir)
	s := &Store{
		dir:     dir,
		keyring: mygoKeyring{svc: mygo.Secrets.Service(KeyringService)},
	}
	for _, opt := range opts {
		if opt != nil {
			opt(s)
		}
	}
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return nil, storeErr("cannot create config directory", err)
	}
	if err := os.Chmod(dir, 0o700); err != nil {
		return nil, storeErr("cannot secure config directory", err)
	}
	for _, sub := range []string{"accounts", "tokens", "run"} {
		p := filepath.Join(dir, sub)
		if err := os.MkdirAll(p, 0o700); err != nil {
			return nil, storeErr("cannot create store directory", err)
		}
		if err := os.Chmod(p, 0o700); err != nil {
			return nil, storeErr("cannot secure store directory", err)
		}
	}
	tightenFilePerms(filepath.Join(dir, "accounts"), ".json")
	tightenFilePerms(filepath.Join(dir, "tokens"), ".token")
	return s, nil
}

// tightenFilePerms best-effort restricts existing files with suffix to 0600.
func tightenFilePerms(dir, suffix string) {
	entries, err := os.ReadDir(dir)
	if err != nil {
		return
	}
	for _, e := range entries {
		if e.IsDir() || !strings.HasSuffix(e.Name(), suffix) {
			continue
		}
		_ = os.Chmod(filepath.Join(dir, e.Name()), 0o600)
	}
}

// Dir returns the store's root directory.
func (s *Store) Dir() string { return s.dir }

func (s *Store) accountsDir() string { return filepath.Join(s.dir, "accounts") }
func (s *Store) accountPath(id string) string {
	return filepath.Join(s.accountsDir(), id+".json")
}
func (s *Store) tokenPath(id string) string {
	return filepath.Join(s.dir, "tokens", id+".token")
}
func (s *Store) statePath() string { return filepath.Join(s.dir, "state.json") }
func (s *Store) pendingPath(loginID string) string {
	return filepath.Join(s.dir, "run", "login-"+loginID+".json")
}

func checkAccountID(id string) error {
	if !accountIDRe.MatchString(id) {
		return apperr.New(apperr.CodeUsage, "invalid account id")
	}
	return nil
}

func nowRFC3339() string { return time.Now().UTC().Format(time.RFC3339) }

func storeErr(msg string, err error) *apperr.Error {
	if err != nil {
		return apperr.New(apperr.CodeInternal, fmt.Sprintf("%s: %v", msg, err))
	}
	return apperr.New(apperr.CodeInternal, msg)
}

// MakeAccountID derives a stable, filesystem-safe account ID. Priority:
// platform ID, then open ID, then lowercased username, then token hash.
func MakeAccountID(platformID, username, openID, token string) string {
	if p := sanitizeIDPart(platformID, 77); p != "" {
		return "tt-" + p
	}
	if o := sanitizeIDPart(openID, 76); o != "" {
		return "oid-" + o
	}
	if u := sanitizeIDPart(strings.TrimPrefix(username, "@"), 78); u != "" {
		return "u-" + u
	}
	sum := sha256.Sum256([]byte(token))
	return "h-" + hex.EncodeToString(sum[:])[:16]
}

// sanitizeIDPart lowercases s, keeps [a-z0-9._-], collapses runs of other
// characters to '-', trims '-.' from both ends, and caps the result at maxLen.
func sanitizeIDPart(s string, maxLen int) string {
	s = strings.ToLower(s)
	var b strings.Builder
	b.Grow(len(s))
	lastDash := false
	for _, r := range s {
		allowed := (r >= 'a' && r <= 'z') || (r >= '0' && r <= '9') || r == '.' || r == '_' || r == '-'
		if allowed {
			b.WriteRune(r)
			lastDash = r == '-'
			continue
		}
		if !lastDash {
			b.WriteByte('-')
			lastDash = true
		}
	}
	out := strings.Trim(b.String(), "-.")
	if maxLen > 0 && len(out) > maxLen {
		out = strings.Trim(out[:maxLen], "-.")
	}
	return out
}

func (s *Store) withLock(fn func() error) error {
	lock, err := acquireLock(filepath.Join(s.dir, ".lock"))
	if err != nil {
		return storeErr("cannot lock config store", err)
	}
	defer func() { _ = lock.release() }()
	return fn()
}

func atomicWriteFile(path string, data []byte) error {
	dir := filepath.Dir(path)
	f, err := os.CreateTemp(dir, ".tmp-*")
	if err != nil {
		return err
	}
	tmp := f.Name()
	cleanup := func() {
		_ = f.Close()
		_ = os.Remove(tmp)
	}
	if err := f.Chmod(0o600); err != nil {
		cleanup()
		return err
	}
	if _, err := f.Write(data); err != nil {
		cleanup()
		return err
	}
	if err := f.Sync(); err != nil {
		cleanup()
		return err
	}
	if err := f.Close(); err != nil {
		_ = os.Remove(tmp)
		return err
	}
	if err := os.Rename(tmp, path); err != nil {
		_ = os.Remove(tmp)
		return err
	}
	if d, err := os.Open(dir); err == nil {
		_ = d.Sync()
		_ = d.Close()
	}
	return nil
}

func marshalJSON(v any) ([]byte, error) {
	data, err := json.MarshalIndent(v, "", "  ")
	if err != nil {
		return nil, err
	}
	return append(data, '\n'), nil
}

// ListAccounts returns all readable accounts sorted by ID. Unreadable or
// corrupt account files are skipped so one bad file cannot hide the rest. The
// file name (without .json) is authoritative for the account ID.
func (s *Store) ListAccounts() ([]Account, error) {
	var accounts []Account
	err := s.withLock(func() error {
		var err error
		accounts, err = s.listAccountsLocked()
		return err
	})
	if err != nil {
		return nil, err
	}
	return accounts, nil
}

func (s *Store) listAccountsLocked() ([]Account, error) {
	entries, err := os.ReadDir(s.accountsDir())
	if err != nil {
		return nil, storeErr("cannot list accounts", err)
	}
	accounts := make([]Account, 0, len(entries))
	for _, e := range entries {
		if e.IsDir() || !strings.HasSuffix(e.Name(), ".json") {
			continue
		}
		path := filepath.Join(s.accountsDir(), e.Name())
		data, err := readFile(path)
		if err != nil {
			continue
		}
		_ = os.Chmod(path, 0o600)
		var a Account
		if err := json.Unmarshal(data, &a); err != nil {
			continue
		}
		a.ID = strings.TrimSuffix(e.Name(), ".json")
		accounts = append(accounts, a)
	}
	sort.Slice(accounts, func(i, j int) bool { return accounts[i].ID < accounts[j].ID })
	return accounts, nil
}

// GetAccount loads one account by ID.
func (s *Store) GetAccount(id string) (*Account, error) {
	if err := checkAccountID(id); err != nil {
		return nil, err
	}
	var account *Account
	err := s.withLock(func() error {
		var err error
		account, err = s.getAccountLocked(id)
		return err
	})
	if err != nil {
		return nil, err
	}
	return account, nil
}

func (s *Store) getAccountLocked(id string) (*Account, error) {
	data, err := readFile(s.accountPath(id))
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return nil, apperr.New(apperr.CodeNotFound, "account "+id+" not found")
		}
		return nil, storeErr("cannot read account", err)
	}
	var a Account
	if err := json.Unmarshal(data, &a); err != nil {
		return nil, storeErr("cannot parse account", err)
	}
	_ = os.Chmod(s.accountPath(id), 0o600)
	a.ID = id
	return &a, nil
}

// SaveAccount writes an account, setting schemaVersion and timestamps.
func (s *Store) SaveAccount(a *Account) error {
	if a == nil {
		return apperr.New(apperr.CodeUsage, "account is required")
	}
	if err := checkAccountID(a.ID); err != nil {
		return err
	}
	return s.withLock(func() error { return s.saveAccountLocked(a) })
}

func (s *Store) saveAccountLocked(a *Account) error {
	if err := checkAccountID(a.ID); err != nil {
		return err
	}
	now := nowRFC3339()
	a.SchemaVersion = 1
	if a.CreatedAt == "" {
		a.CreatedAt = now
	}
	a.UpdatedAt = now
	data, err := marshalJSON(a)
	if err != nil {
		return storeErr("cannot encode account", err)
	}
	if err := atomicWriteFile(s.accountPath(a.ID), data); err != nil {
		return storeErr("cannot write account", err)
	}
	return nil
}

// UpdateAccount atomically reads, mutates, and writes an account under the
// store lock.
func (s *Store) UpdateAccount(id string, mutate func(*Account) error) (*Account, error) {
	if err := checkAccountID(id); err != nil {
		return nil, err
	}
	if mutate == nil {
		return nil, apperr.New(apperr.CodeUsage, "mutate function is required")
	}
	var updated *Account
	err := s.withLock(func() error {
		a, err := s.getAccountLocked(id)
		if err != nil {
			return err
		}
		if err := mutate(a); err != nil {
			return err
		}
		a.ID = id
		if err := s.saveAccountLocked(a); err != nil {
			return err
		}
		updated = a
		return nil
	})
	if err != nil {
		return nil, err
	}
	return updated, nil
}

// DeleteAccount removes an account's token first, then the account file,
// clearing the active account if it pointed at this ID. A failed token
// deletion leaves the account intact so no plaintext token is orphaned.
func (s *Store) DeleteAccount(id string) error {
	if err := checkAccountID(id); err != nil {
		return err
	}
	return s.withLock(func() error {
		if err := s.deleteToken(id); err != nil {
			return err
		}
		if err := os.Remove(s.accountPath(id)); err != nil && !errors.Is(err, os.ErrNotExist) {
			return storeErr("cannot delete account", err)
		}
		st, err := s.readStateLocked()
		if err != nil {
			return err
		}
		if st.ActiveAccount == id {
			return s.writeStateLocked(State{SchemaVersion: 1})
		}
		return nil
	})
}

func (s *Store) readStateLocked() (State, error) {
	data, err := readFile(s.statePath())
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return State{}, nil
		}
		return State{}, storeErr("cannot read state", err)
	}
	var st State
	if err := json.Unmarshal(data, &st); err != nil {
		return State{}, storeErr("cannot parse state", err)
	}
	return st, nil
}

func (s *Store) writeStateLocked(st State) error {
	st.SchemaVersion = 1
	data, err := marshalJSON(st)
	if err != nil {
		return storeErr("cannot encode state", err)
	}
	if err := atomicWriteFile(s.statePath(), data); err != nil {
		return storeErr("cannot write state", err)
	}
	return nil
}

// ActiveAccount returns the stored active account ID, or "" if none.
func (s *Store) ActiveAccount() (string, error) {
	var active string
	err := s.withLock(func() error {
		st, err := s.readStateLocked()
		if err != nil {
			return err
		}
		active = st.ActiveAccount
		return nil
	})
	if err != nil {
		return "", err
	}
	return active, nil
}

// SetActiveAccount sets or clears the active account.
func (s *Store) SetActiveAccount(id string) error {
	if id != "" {
		if err := checkAccountID(id); err != nil {
			return err
		}
	}
	return s.withLock(func() error {
		if id != "" {
			if _, err := os.Stat(s.accountPath(id)); err != nil {
				if errors.Is(err, os.ErrNotExist) {
					return apperr.New(apperr.CodeNotFound, "account "+id+" not found")
				}
				return storeErr("cannot read account", err)
			}
		}
		return s.writeStateLocked(State{SchemaVersion: 1, ActiveAccount: id})
	})
}

func keyringKey(id string) string { return "account." + id }

// Token returns the token for an account. An existing 0600 token file is
// authoritative because SetToken writes the file only when the keyring write
// fails (and deletes it whenever a keyring write succeeds).
func (s *Store) Token(id string) (string, error) {
	if err := checkAccountID(id); err != nil {
		return "", err
	}
	var token string
	err := s.withLock(func() error {
		var err error
		token, err = s.tokenLocked(id)
		return err
	})
	if err != nil {
		return "", err
	}
	return token, nil
}

func (s *Store) tokenLocked(id string) (string, error) {
	path := s.tokenPath(id)
	data, err := readFile(path)
	if err != nil {
		if !errors.Is(err, os.ErrNotExist) {
			return "", storeErr("cannot read token file", err)
		}
	} else {
		_ = os.Chmod(path, 0o600)
		if tok := strings.TrimSpace(string(data)); tok != "" {
			return tok, nil
		}
	}
	if s.keyring != nil {
		if b, err := s.keyring.Get(keyringKey(id)); err == nil {
			if tok := strings.TrimSpace(string(b)); tok != "" {
				return tok, nil
			}
		}
	}
	return "", apperr.New(apperr.CodeAuthRequired, "no token for account "+id)
}

// SetToken stores an account token, preferring the keyring and falling back to
// a 0600 file. It returns the backend used: "keyring" or "file".
func (s *Store) SetToken(id, token string) (string, error) {
	if err := checkAccountID(id); err != nil {
		return "", err
	}
	token = strings.TrimSpace(token)
	if token == "" {
		return "", apperr.New(apperr.CodeUsage, "token is required")
	}
	var backend string
	err := s.withLock(func() error {
		var err error
		backend, err = s.setTokenLocked(id, token)
		return err
	})
	if err != nil {
		return "", err
	}
	return backend, nil
}

func (s *Store) setTokenLocked(id, token string) (string, error) {
	if s.keyring != nil {
		if err := s.keyring.Set(keyringKey(id), []byte(token)); err == nil {
			_ = os.Remove(s.tokenPath(id))
			return "keyring", nil
		}
	}
	if err := atomicWriteFile(s.tokenPath(id), []byte(token)); err != nil {
		return "", storeErr("cannot write token file", err)
	}
	if s.keyring != nil {
		// Remove any stale keyring secret so an older value cannot resurface
		// if the file is later removed.
		_ = s.keyring.Delete(keyringKey(id))
	}
	return "file", nil
}

// DeleteToken removes an account token from the keyring and file store.
func (s *Store) DeleteToken(id string) error {
	if err := checkAccountID(id); err != nil {
		return err
	}
	return s.withLock(func() error { return s.deleteToken(id) })
}

func (s *Store) deleteToken(id string) error {
	if s.keyring != nil {
		_ = s.keyring.Delete(keyringKey(id))
	}
	if err := os.Remove(s.tokenPath(id)); err != nil && !errors.Is(err, os.ErrNotExist) {
		return storeErr("cannot delete token file", err)
	}
	return nil
}

type legacyConfig struct {
	Title        string          `json:"title"`
	Game         string          `json:"game"`
	AudienceType json.RawMessage `json:"audience_type"`
	Token        string          `json:"token"`
}

// MigrateLegacy imports a legacy plaintext config.json from cwd or the config
// dir into an account and renames the file to config.json.imported.
func (s *Store) MigrateLegacy(cwd string) (bool, string, error) {
	accounts, err := s.ListAccounts()
	if err != nil {
		return false, "", err
	}
	if len(accounts) > 0 {
		return false, "", nil
	}
	candidates := []string{filepath.Join(cwd, "config.json")}
	dirCandidate := filepath.Join(s.dir, "config.json")
	if filepath.Clean(candidates[0]) != filepath.Clean(dirCandidate) {
		candidates = append(candidates, dirCandidate)
	}
	for _, path := range candidates {
		data, err := readFile(path)
		if err != nil {
			continue
		}
		var legacy legacyConfig
		if err := json.Unmarshal(data, &legacy); err != nil {
			continue
		}
		token := strings.TrimSpace(legacy.Token)
		if token == "" {
			continue
		}
		id := MakeAccountID("", "", "", token)
		audience := legacyAudience(legacy.AudienceType)
		account := &Account{
			SchemaVersion: 1,
			ID:            id,
			Identity:      Identity{Source: "legacy"},
			Defaults: Defaults{
				Title:        legacy.Title,
				Category:     legacy.Game,
				AudienceType: audience,
			},
		}
		if _, err := s.SetToken(id, token); err != nil {
			return false, "", err
		}
		if err := s.SaveAccount(account); err != nil {
			return false, "", err
		}
		active, err := s.ActiveAccount()
		if err != nil {
			return false, "", err
		}
		if active == "" {
			if err := s.SetActiveAccount(id); err != nil {
				return false, "", err
			}
		}
		if err := os.Rename(path, path+".imported"); err != nil && !errors.Is(err, os.ErrNotExist) {
			return true, id, storeErr("cannot rename legacy config", err)
		}
		return true, id, nil
	}
	return false, "", nil
}

func legacyAudience(raw json.RawMessage) string {
	if len(raw) == 0 || string(raw) == "null" {
		return "0"
	}
	var str string
	if err := json.Unmarshal(raw, &str); err == nil {
		if str = strings.TrimSpace(str); str != "" {
			return str
		}
		return "0"
	}
	var num json.Number
	if err := json.Unmarshal(raw, &num); err == nil && num.String() != "" {
		return num.String()
	}
	return "0"
}

// SavePendingLogin writes a detached login record to run/login-<id>.json.
func (s *Store) SavePendingLogin(p *PendingLogin) error {
	if p == nil {
		return apperr.New(apperr.CodeUsage, "pending login is required")
	}
	if !loginIDRe.MatchString(p.LoginID) {
		return apperr.New(apperr.CodeUsage, "invalid login id")
	}
	return s.withLock(func() error {
		if p.Status == "" {
			p.Status = "pending"
		}
		data, err := marshalJSON(p)
		if err != nil {
			return storeErr("cannot encode pending login", err)
		}
		if err := atomicWriteFile(s.pendingPath(p.LoginID), data); err != nil {
			return storeErr("cannot write pending login", err)
		}
		return nil
	})
}

// GetPendingLogin loads a pending login record by login ID.
func (s *Store) GetPendingLogin(loginID string) (*PendingLogin, error) {
	if !loginIDRe.MatchString(loginID) {
		return nil, apperr.New(apperr.CodeNotFound, "pending login not found")
	}
	var pending *PendingLogin
	err := s.withLock(func() error {
		var err error
		pending, err = s.getPendingLoginLocked(loginID)
		return err
	})
	if err != nil {
		return nil, err
	}
	return pending, nil
}

func (s *Store) getPendingLoginLocked(loginID string) (*PendingLogin, error) {
	data, err := readFile(s.pendingPath(loginID))
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return nil, apperr.New(apperr.CodeNotFound, "pending login "+loginID+" not found")
		}
		return nil, storeErr("cannot read pending login", err)
	}
	var p PendingLogin
	if err := json.Unmarshal(data, &p); err != nil {
		return nil, storeErr("cannot parse pending login", err)
	}
	if p.LoginID == "" {
		p.LoginID = loginID
	}
	return &p, nil
}
