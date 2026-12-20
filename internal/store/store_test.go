package store

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/jveko/streamlabs-tiktok-stream-key-generator/internal/apperr"
)

func requireCode(t *testing.T, err error, code apperr.Code) *apperr.Error {
	t.Helper()
	if err == nil {
		t.Fatalf("expected error code %q, got nil", code)
	}
	var ae *apperr.Error
	if !errors.As(err, &ae) {
		t.Fatalf("expected *apperr.Error with code %q, got %T: %v", code, err, err)
	}
	if ae.Code != code {
		t.Fatalf("expected code %q, got %q (%s)", code, ae.Code, ae.Message)
	}
	return ae
}

func checkPerm(t *testing.T, path string, want os.FileMode) {
	t.Helper()
	if runtime.GOOS == "windows" {
		return
	}
	info, err := os.Stat(path)
	if err != nil {
		t.Fatalf("stat %s: %v", path, err)
	}
	if got := info.Mode().Perm(); got != want {
		t.Fatalf("perm %s = %04o, want %04o", path, got, want)
	}
}

func openTestStore(t *testing.T, opts ...Option) *Store {
	t.Helper()
	return openStoreAt(t, filepath.Join(t.TempDir(), "store"), opts...)
}

func openStoreAt(t *testing.T, dir string, opts ...Option) *Store {
	t.Helper()
	st, err := Open(dir, opts...)
	if err != nil {
		t.Fatalf("Open(%s): %v", dir, err)
	}
	return st
}

// fakeKeyring is an in-memory secretBackend for tests; it never touches the OS
// keyring.
type fakeKeyring struct {
	mu      sync.Mutex
	data    map[string][]byte
	setErr  error
	getErr  error
	delErr  error
	deleted []string
}

func newFakeKeyring() *fakeKeyring {
	return &fakeKeyring{data: make(map[string][]byte)}
}

func (f *fakeKeyring) Get(key string) ([]byte, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.getErr != nil {
		return nil, f.getErr
	}
	v, ok := f.data[key]
	if !ok {
		return nil, errors.New("secret not found")
	}
	return append([]byte(nil), v...), nil
}

func (f *fakeKeyring) Set(key string, value []byte) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.setErr != nil {
		return f.setErr
	}
	f.data[key] = append([]byte(nil), value...)
	return nil
}

func (f *fakeKeyring) Delete(key string) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.deleted = append(f.deleted, key)
	if f.delErr != nil {
		return f.delErr
	}
	delete(f.data, key)
	return nil
}

func TestConfigDirPrecedence(t *testing.T) {
	t.Setenv("SLOBS_TIKTOK_CONFIG_DIR", "/tmp/env-config")
	flag := filepath.Join(t.TempDir(), "flag-config")
	if got, err := ConfigDir(flag); err != nil || got != flag {
		t.Fatalf("ConfigDir(flag) = %q, %v; want %q", got, err, flag)
	}
	if got, err := ConfigDir(""); err != nil || got != "/tmp/env-config" {
		t.Fatalf("ConfigDir(env) = %q, %v; want env value", got, err)
	}

	t.Setenv("SLOBS_TIKTOK_CONFIG_DIR", "")
	var want string
	switch runtime.GOOS {
	case "windows":
		appData := t.TempDir()
		t.Setenv("AppData", appData)
		want = filepath.Join(appData, DirName)
	case "darwin":
		home := t.TempDir()
		t.Setenv("HOME", home)
		want = filepath.Join(home, "Library", "Application Support", DirName)
	default:
		xdg := t.TempDir()
		t.Setenv("XDG_CONFIG_HOME", xdg)
		want = filepath.Join(xdg, DirName)
	}
	got, err := ConfigDir("")
	if err != nil {
		t.Fatalf("ConfigDir(default): %v", err)
	}
	if got != want {
		t.Fatalf("ConfigDir(default) = %q, want %q", got, want)
	}
}

func TestOpenCreatesPrivateDirectories(t *testing.T) {
	root := filepath.Join(t.TempDir(), "nested", "cfg")
	st, err := Open(root)
	if err != nil {
		t.Fatalf("Open: %v", err)
	}
	if st.Dir() != root {
		t.Fatalf("Dir() = %q, want %q", st.Dir(), root)
	}
	checkPerm(t, root, 0o700)
	for _, sub := range []string{"accounts", "tokens", "run"} {
		info, err := os.Stat(filepath.Join(root, sub))
		if err != nil {
			t.Fatalf("stat %s: %v", sub, err)
		}
		if !info.IsDir() {
			t.Fatalf("%s is not a directory", sub)
		}
		checkPerm(t, filepath.Join(root, sub), 0o700)
	}
}

func TestOpenWidensExistingDir(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("unix permissions")
	}
	root := filepath.Join(t.TempDir(), "wide")
	if err := os.MkdirAll(root, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.Chmod(root, 0o755); err != nil {
		t.Fatal(err)
	}
	openStoreAt(t, root)
	checkPerm(t, root, 0o700)
}

func TestAccountCRUD(t *testing.T) {
	st := openTestStore(t, WithoutKeyring())
	acct := &Account{
		ID:    "tt-1001",
		Label: "Main",
		Identity: Identity{
			PlatformID: "1001",
			Username:   "handle",
			Source:     "web_login",
		},
		Defaults: Defaults{Title: "Hello", Category: "Fortnite", AudienceType: "1"},
	}
	if err := st.SaveAccount(acct); err != nil {
		t.Fatalf("SaveAccount: %v", err)
	}
	if acct.SchemaVersion != 1 {
		t.Fatalf("SchemaVersion = %d, want 1", acct.SchemaVersion)
	}
	if acct.CreatedAt == "" || acct.UpdatedAt == "" {
		t.Fatalf("timestamps not set: createdAt=%q updatedAt=%q", acct.CreatedAt, acct.UpdatedAt)
	}
	for _, ts := range []string{acct.CreatedAt, acct.UpdatedAt} {
		if _, err := time.Parse(time.RFC3339, ts); err != nil {
			t.Fatalf("timestamp %q is not RFC3339: %v", ts, err)
		}
	}
	checkPerm(t, filepath.Join(st.Dir(), "accounts", "tt-1001.json"), 0o600)

	got, err := st.GetAccount("tt-1001")
	if err != nil {
		t.Fatalf("GetAccount: %v", err)
	}
	if got.Label != "Main" || got.Identity.Username != "handle" || got.Defaults.Category != "Fortnite" {
		t.Fatalf("GetAccount mismatch: %+v", got)
	}
	if got.Live != nil {
		t.Fatalf("expected nil live state, got %+v", got.Live)
	}

	// SaveAccount preserves an explicit CreatedAt and refreshes UpdatedAt.
	created := "2000-01-01T00:00:00Z"
	acct.CreatedAt = created
	acct.UpdatedAt = created
	if err := st.SaveAccount(acct); err != nil {
		t.Fatalf("SaveAccount second: %v", err)
	}
	if acct.CreatedAt != created {
		t.Fatalf("CreatedAt overwritten: %q", acct.CreatedAt)
	}
	if acct.UpdatedAt == created {
		t.Fatalf("UpdatedAt was not refreshed")
	}

	// UpdateAccount applies mutate, persists, and preserves CreatedAt.
	updated, err := st.UpdateAccount("tt-1001", func(a *Account) error {
		a.Label = "Renamed"
		a.Live = &LiveState{StreamID: "s1", RTMP: "rtmp://x", Key: "k", StartedAt: "2026-01-01T00:00:00Z"}
		return nil
	})
	if err != nil {
		t.Fatalf("UpdateAccount: %v", err)
	}
	if updated.Label != "Renamed" || updated.Live == nil || updated.Live.StreamID != "s1" {
		t.Fatalf("UpdateAccount result mismatch: %+v", updated)
	}
	if updated.CreatedAt != created {
		t.Fatalf("CreatedAt = %q, want %q", updated.CreatedAt, created)
	}
	reloaded, err := st.GetAccount("tt-1001")
	if err != nil {
		t.Fatalf("GetAccount after update: %v", err)
	}
	if reloaded.Label != "Renamed" || reloaded.Live == nil || reloaded.Live.StreamID != "s1" {
		t.Fatalf("persisted update mismatch: %+v", reloaded)
	}

	// UpdateAccount propagates mutate errors without writing.
	sentinel := errors.New("mutate failed")
	if _, err := st.UpdateAccount("tt-1001", func(a *Account) error {
		a.Label = "ShouldNotPersist"
		return sentinel
	}); !errors.Is(err, sentinel) {
		t.Fatalf("UpdateAccount mutate error = %v, want sentinel", err)
	}
	after, err := st.GetAccount("tt-1001")
	if err != nil {
		t.Fatal(err)
	}
	if after.Label != "Renamed" {
		t.Fatalf("mutate error still persisted label %q", after.Label)
	}

	_, err = st.GetAccount("tt-missing")
	requireCode(t, err, apperr.CodeNotFound)
	if _, err := st.UpdateAccount("tt-missing", func(*Account) error { return nil }); err == nil {
		t.Fatal("UpdateAccount missing succeeded")
	} else {
		requireCode(t, err, apperr.CodeNotFound)
	}

	if err := st.SaveAccount(nil); err == nil {
		t.Fatal("SaveAccount(nil) succeeded")
	}
}

func TestListAccountsSorted(t *testing.T) {
	st := openTestStore(t, WithoutKeyring())
	for _, id := range []string{"tt-z", "tt-a", "u-mid"} {
		if err := st.SaveAccount(&Account{ID: id}); err != nil {
			t.Fatalf("SaveAccount(%s): %v", id, err)
		}
	}
	// Non-JSON files in the accounts dir are ignored.
	if err := os.WriteFile(filepath.Join(st.Dir(), "accounts", "notes.txt"), []byte("x"), 0o600); err != nil {
		t.Fatal(err)
	}
	accounts, err := st.ListAccounts()
	if err != nil {
		t.Fatalf("ListAccounts: %v", err)
	}
	if len(accounts) != 3 {
		t.Fatalf("ListAccounts len = %d, want 3", len(accounts))
	}
	want := []string{"tt-a", "tt-z", "u-mid"}
	for i, a := range accounts {
		if a.ID != want[i] {
			t.Fatalf("accounts[%d].ID = %q, want %q", i, a.ID, want[i])
		}
	}

	empty, err := Open(filepath.Join(t.TempDir(), "empty"), WithoutKeyring())
	if err != nil {
		t.Fatal(err)
	}
	list, err := empty.ListAccounts()
	if err != nil {
		t.Fatalf("ListAccounts empty: %v", err)
	}
	if len(list) != 0 {
		t.Fatalf("ListAccounts empty = %d accounts", len(list))
	}
}

func TestListAccountsSkipsCorruptFilesAndUsesFileName(t *testing.T) {
	st := openTestStore(t, WithoutKeyring())
	for _, id := range []string{"tt-a", "tt-b"} {
		if err := st.SaveAccount(&Account{ID: id, Label: id}); err != nil {
			t.Fatalf("SaveAccount(%s): %v", id, err)
		}
	}
	dir := filepath.Join(st.Dir(), "accounts")
	if err := os.WriteFile(filepath.Join(dir, "tt-corrupt.json"), []byte("{not json"), 0o600); err != nil {
		t.Fatal(err)
	}
	// The filename wins over a differing id inside the JSON.
	mismatch := []byte(`{"schemaVersion":1,"id":"tt-inside","label":"file-named"}`)
	if err := os.WriteFile(filepath.Join(dir, "tt-mismatch.json"), mismatch, 0o600); err != nil {
		t.Fatal(err)
	}
	accounts, err := st.ListAccounts()
	if err != nil {
		t.Fatalf("ListAccounts: %v", err)
	}
	if len(accounts) != 3 {
		t.Fatalf("ListAccounts len = %d, want 3: %+v", len(accounts), accounts)
	}
	want := []string{"tt-a", "tt-b", "tt-mismatch"}
	for i, a := range accounts {
		if a.ID != want[i] {
			t.Fatalf("accounts[%d].ID = %q, want %q", i, a.ID, want[i])
		}
	}
	if accounts[2].Label != "file-named" {
		t.Fatalf("mismatch account label = %q", accounts[2].Label)
	}

	// Directory read errors still fail ListAccounts.
	accountsPath := filepath.Join(st.Dir(), "accounts")
	if runtime.GOOS != "windows" {
		if err := os.RemoveAll(accountsPath); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(accountsPath, []byte("not a dir"), 0o600); err != nil {
			t.Fatal(err)
		}
		if _, err := st.ListAccounts(); err == nil {
			t.Fatal("ListAccounts with unreadable accounts dir succeeded")
		}
	}
}

func TestOpenTightensExistingFilePermissions(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("unix permissions")
	}
	dir := filepath.Join(t.TempDir(), "store")
	accountsDir := filepath.Join(dir, "accounts")
	tokensDir := filepath.Join(dir, "tokens")
	if err := os.MkdirAll(accountsDir, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(tokensDir, 0o700); err != nil {
		t.Fatal(err)
	}
	accountPath := filepath.Join(accountsDir, "tt-old.json")
	accountData := []byte(`{"schemaVersion":1,"id":"tt-old","label":"Old"}`)
	if err := os.WriteFile(accountPath, accountData, 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.Chmod(accountPath, 0o644); err != nil {
		t.Fatal(err)
	}
	tokenPath := filepath.Join(tokensDir, "tt-old.token")
	if err := os.WriteFile(tokenPath, []byte("old-token"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.Chmod(tokenPath, 0o644); err != nil {
		t.Fatal(err)
	}

	st, err := Open(dir, WithoutKeyring())
	if err != nil {
		t.Fatalf("Open: %v", err)
	}
	checkPerm(t, accountPath, 0o600)
	checkPerm(t, tokenPath, 0o600)

	// Read paths tighten files that appear after Open as well.
	lateToken := filepath.Join(tokensDir, "tt-late.token")
	if err := os.WriteFile(lateToken, []byte("late-token"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.Chmod(lateToken, 0o644); err != nil {
		t.Fatal(err)
	}
	if _, err := st.Token("tt-late"); err != nil {
		t.Fatalf("Token late: %v", err)
	}
	checkPerm(t, lateToken, 0o600)

	lateAccount := filepath.Join(accountsDir, "tt-late.json")
	lateData := []byte(`{"schemaVersion":1,"id":"tt-late","label":"Late"}`)
	if err := os.WriteFile(lateAccount, lateData, 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.Chmod(lateAccount, 0o644); err != nil {
		t.Fatal(err)
	}
	if _, err := st.GetAccount("tt-late"); err != nil {
		t.Fatalf("GetAccount late: %v", err)
	}
	checkPerm(t, lateAccount, 0o600)
}

func TestMakeAccountID(t *testing.T) {
	hashOf := func(token string) string {
		sum := sha256.Sum256([]byte(token))
		return "h-" + hex.EncodeToString(sum[:])[:16]
	}
	long := strings.Repeat("A", 200)
	tests := []struct {
		name                              string
		platformID, username, openID, tok string
		want                              string
	}{
		{"platform wins", "12345", "user", "open", "tok", "tt-12345"},
		{"open wins over username", "", "user", "open", "tok", "oid-open"},
		{"username", "", "@MyHandle", "", "tok", "u-myhandle"},
		{"platform sanitized", "../Foo Bar/Baz", "", "", "tok", "tt-foo-bar-baz"},
		{"uppercase and punctuation", "ABC_123.def", "", "", "tok", "tt-abc_123.def"},
		{"empty sanitized falls through", "///", "@User", "", "", "u-user"},
		{"all empty sanitized", "///", "@@@", "!!!", "tok", hashOf("tok")},
		{"hash fallback", "", "", "", "token-abc", hashOf("token-abc")},
		{"hash deterministic", "", "", "", "token-abc", hashOf("token-abc")},
		{"long truncated", long, "", "", "tok", "tt-" + strings.Repeat("a", 77)},
		{"username only @", "", "@", "", "tok", hashOf("tok")},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			got := MakeAccountID(tc.platformID, tc.username, tc.openID, tc.tok)
			if got != tc.want {
				t.Fatalf("MakeAccountID(%q,%q,%q,%q) = %q, want %q", tc.platformID, tc.username, tc.openID, tc.tok, got, tc.want)
			}
			if len(got) > 80 {
				t.Fatalf("id length %d > 80", len(got))
			}
			if !accountIDRe.MatchString(got) {
				t.Fatalf("id %q does not match validation", got)
			}
		})
	}

	if MakeAccountID("", "", "", "a") == MakeAccountID("", "", "", "b") {
		t.Fatal("different tokens produced the same hash id")
	}
	// Truncation never leaves a trailing separator.
	got := MakeAccountID(strings.Repeat("a", 76)+"!!", "", "", "")
	want := "tt-" + strings.Repeat("a", 76)
	if got != want {
		t.Fatalf("trailing separator truncation = %q, want %q", got, want)
	}
}

func TestAccountIDValidationBlocksTraversal(t *testing.T) {
	st := openTestStore(t, WithoutKeyring())
	bad := []string{"", "../escape", "a/b", `a\b`, "TT-1", ".hidden", "a..b/..", strings.Repeat("a", 81)}
	for _, id := range bad {
		if err := st.SaveAccount(&Account{ID: id}); err == nil {
			t.Fatalf("SaveAccount accepted invalid id %q", id)
		}
		if _, err := st.GetAccount(id); err == nil {
			t.Fatalf("GetAccount accepted invalid id %q", id)
		}
		if _, err := st.SetToken(id, "tok"); err == nil {
			t.Fatalf("SetToken accepted invalid id %q", id)
		}
		if _, err := st.Token(id); err == nil {
			t.Fatalf("Token accepted invalid id %q", id)
		}
		if err := st.DeleteToken(id); err == nil {
			t.Fatalf("DeleteToken accepted invalid id %q", id)
		}
	}
	if _, err := os.Stat(filepath.Join(filepath.Dir(st.Dir()), "escape.json")); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("traversal file exists: %v", err)
	}
}

func TestConcurrentUpdateAccountPreservesUpdates(t *testing.T) {
	st := openTestStore(t, WithoutKeyring())
	if err := st.SaveAccount(&Account{ID: "tt-concurrent", Label: ""}); err != nil {
		t.Fatal(err)
	}
	const workers = 12
	var wg sync.WaitGroup
	errs := make(chan error, workers)
	for range workers {
		wg.Add(1)
		go func() {
			defer wg.Done()
			_, err := st.UpdateAccount("tt-concurrent", func(a *Account) error {
				a.Label += "x"
				return nil
			})
			if err != nil {
				errs <- err
			}
		}()
	}
	wg.Wait()
	close(errs)
	for err := range errs {
		t.Fatalf("concurrent UpdateAccount: %v", err)
	}
	got, err := st.GetAccount("tt-concurrent")
	if err != nil {
		t.Fatal(err)
	}
	if got.Label != strings.Repeat("x", workers) {
		t.Fatalf("label = %q, want %d x's", got.Label, workers)
	}
}

func TestTokenFileFallback(t *testing.T) {
	st := openTestStore(t, WithoutKeyring())
	if err := st.SaveAccount(&Account{ID: "tt-1"}); err != nil {
		t.Fatal(err)
	}
	backend, err := st.SetToken("tt-1", "secret-token")
	if err != nil {
		t.Fatalf("SetToken: %v", err)
	}
	if backend != "file" {
		t.Fatalf("backend = %q, want file", backend)
	}
	path := filepath.Join(st.Dir(), "tokens", "tt-1.token")
	checkPerm(t, path, 0o600)
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("read token file: %v", err)
	}
	if string(data) != "secret-token" {
		t.Fatalf("token file = %q", string(data))
	}
	got, err := st.Token("tt-1")
	if err != nil {
		t.Fatalf("Token: %v", err)
	}
	if got != "secret-token" {
		t.Fatalf("Token = %q", got)
	}

	if err := st.DeleteToken("tt-1"); err != nil {
		t.Fatalf("DeleteToken: %v", err)
	}
	if _, err := os.Stat(path); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("token file still exists: %v", err)
	}
	if err := st.DeleteToken("tt-1"); err != nil {
		t.Fatalf("DeleteToken idempotent: %v", err)
	}
	_, err = st.Token("tt-1")
	ae := requireCode(t, err, apperr.CodeAuthRequired)
	if !strings.Contains(ae.Message, "tt-1") {
		t.Fatalf("message %q does not mention account id", ae.Message)
	}
	if _, err := st.SetToken("tt-1", ""); err == nil {
		t.Fatal("SetToken empty succeeded")
	}
}

func TestTokenKeyringFirstAndFallback(t *testing.T) {
	kr := newFakeKeyring()
	dir := filepath.Join(t.TempDir(), "store")
	st := openStoreAt(t, dir, withKeyringBackend(kr))

	if err := st.SaveAccount(&Account{ID: "tt-1"}); err != nil {
		t.Fatal(err)
	}
	backend, err := st.SetToken("tt-1", "from-keyring")
	if err != nil {
		t.Fatalf("SetToken: %v", err)
	}
	if backend != "keyring" {
		t.Fatalf("backend = %q, want keyring", backend)
	}
	if got := string(kr.data["account.tt-1"]); got != "from-keyring" {
		t.Fatalf("keyring value = %q", got)
	}
	if _, err := os.Stat(filepath.Join(dir, "tokens", "tt-1.token")); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("token file written despite keyring success: %v", err)
	}
	got, err := st.Token("tt-1")
	if err != nil || got != "from-keyring" {
		t.Fatalf("Token = %q, %v", got, err)
	}

	// Stale file is deleted when the keyring set succeeds, and Token reads the
	// keyring value.
	stale := filepath.Join(dir, "tokens", "tt-1.token")
	if err := os.WriteFile(stale, []byte("stale"), 0o600); err != nil {
		t.Fatal(err)
	}
	if backend, err := st.SetToken("tt-1", "from-keyring-2"); err != nil || backend != "keyring" {
		t.Fatalf("SetToken = %q, %v", backend, err)
	}
	if _, err := os.Stat(stale); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("stale token file not removed: %v", err)
	}
	got, err = st.Token("tt-1")
	if err != nil || got != "from-keyring-2" {
		t.Fatalf("Token after keyring set = %q, %v", got, err)
	}

	// An existing token file is authoritative over the keyring.
	if err := os.WriteFile(stale, []byte("file-value"), 0o600); err != nil {
		t.Fatal(err)
	}
	got, err = st.Token("tt-1")
	if err != nil || got != "file-value" {
		t.Fatalf("Token file-authoritative = %q, %v", got, err)
	}
	if err := os.Remove(stale); err != nil {
		t.Fatal(err)
	}
	got, err = st.Token("tt-1")
	if err != nil || got != "from-keyring-2" {
		t.Fatalf("Token keyring fallback after file removal = %q, %v", got, err)
	}

	// Keyring Set failure falls back to the file, returns "file", and removes
	// the stale keyring secret.
	kr.setErr = errors.New("unsupported")
	backend, err = st.SetToken("tt-1", "fallback-value")
	if err != nil || backend != "file" {
		t.Fatalf("SetToken fallback = %q, %v", backend, err)
	}
	kr.setErr = nil
	data, err := os.ReadFile(stale)
	if err != nil || string(data) != "fallback-value" {
		t.Fatalf("fallback file = %q, %v", string(data), err)
	}
	checkPerm(t, stale, 0o600)
	got, err = st.Token("tt-1")
	if err != nil || got != "fallback-value" {
		t.Fatalf("Token after fallback = %q, %v", got, err)
	}
	if _, ok := kr.data["account.tt-1"]; ok {
		t.Fatal("stale keyring secret not removed after file fallback")
	}

	// DeleteToken deletes from both backends.
	if err := st.DeleteToken("tt-1"); err != nil {
		t.Fatalf("DeleteToken: %v", err)
	}
	if _, ok := kr.data["account.tt-1"]; ok {
		t.Fatal("keyring secret still present after DeleteToken")
	}
	if _, err := os.Stat(stale); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("token file still present: %v", err)
	}
}

func TestSetTokenFallbackDoesNotResurrectStaleKeyringSecret(t *testing.T) {
	kr := newFakeKeyring()
	kr.data["account.tt-1"] = []byte("OLD")
	kr.setErr = errors.New("keyring unavailable")
	st := openStoreAt(t, filepath.Join(t.TempDir(), "store"), withKeyringBackend(kr))

	backend, err := st.SetToken("tt-1", "NEW")
	if err != nil || backend != "file" {
		t.Fatalf("SetToken = %q, %v; want file", backend, err)
	}
	got, err := st.Token("tt-1")
	if err != nil || got != "NEW" {
		t.Fatalf("Token = %q, %v; want NEW", got, err)
	}
	if _, ok := kr.data["account.tt-1"]; ok {
		t.Fatal("OLD keyring secret still present after fallback set")
	}
	// Even with the keyring reachable again, the stale OLD value cannot win.
	kr.setErr = nil
	kr.getErr = nil
	got, err = st.Token("tt-1")
	if err != nil || got != "NEW" {
		t.Fatalf("Token after keyring recovery = %q, %v; want NEW", got, err)
	}
}

func TestWithoutKeyringDisablesInjectedBackend(t *testing.T) {
	kr := newFakeKeyring()
	st := openTestStore(t, withKeyringBackend(kr), WithoutKeyring())
	if err := st.SaveAccount(&Account{ID: "tt-1"}); err != nil {
		t.Fatal(err)
	}
	backend, err := st.SetToken("tt-1", "only-file")
	if err != nil || backend != "file" {
		t.Fatalf("SetToken = %q, %v", backend, err)
	}
	if len(kr.data) != 0 {
		t.Fatalf("keyring was used despite WithoutKeyring: %v", kr.data)
	}
}

func TestDeleteAccountClearsActiveAndToken(t *testing.T) {
	st := openTestStore(t, WithoutKeyring())
	for _, id := range []string{"tt-a", "tt-b"} {
		if err := st.SaveAccount(&Account{ID: id}); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := st.SetToken("tt-a", "tok-a"); err != nil {
		t.Fatal(err)
	}
	if err := st.SetActiveAccount("tt-a"); err != nil {
		t.Fatal(err)
	}
	if err := st.DeleteAccount("tt-a"); err != nil {
		t.Fatalf("DeleteAccount: %v", err)
	}
	if _, err := st.GetAccount("tt-a"); err == nil {
		t.Fatal("deleted account still found")
	} else {
		requireCode(t, err, apperr.CodeNotFound)
	}
	if _, err := os.Stat(filepath.Join(st.Dir(), "tokens", "tt-a.token")); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("token file not removed: %v", err)
	}
	active, err := st.ActiveAccount()
	if err != nil {
		t.Fatal(err)
	}
	if active != "" {
		t.Fatalf("active = %q, want empty", active)
	}
	if _, err := st.GetAccount("tt-b"); err != nil {
		t.Fatalf("other account affected: %v", err)
	}

	// Deleting a non-active account leaves active untouched.
	if err := st.SetActiveAccount("tt-b"); err != nil {
		t.Fatal(err)
	}
	if err := st.DeleteAccount("tt-missing"); err != nil {
		t.Fatalf("DeleteAccount missing: %v", err)
	}
	active, err = st.ActiveAccount()
	if err != nil || active != "tt-b" {
		t.Fatalf("active = %q, %v; want tt-b", active, err)
	}
}

func TestDeleteAccountLeavesAccountWhenTokenDeleteFails(t *testing.T) {
	st := openTestStore(t, WithoutKeyring())
	if err := st.SaveAccount(&Account{ID: "tt-a", Label: "Keep"}); err != nil {
		t.Fatal(err)
	}
	if _, err := st.SetToken("tt-a", "tok-a"); err != nil {
		t.Fatal(err)
	}
	if err := st.SetActiveAccount("tt-a"); err != nil {
		t.Fatal(err)
	}
	// Make token removal fail: replace the token file with a non-empty
	// directory so os.Remove returns an error.
	tokenPath := filepath.Join(st.Dir(), "tokens", "tt-a.token")
	if err := os.Remove(tokenPath); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(filepath.Join(tokenPath, "blocker"), 0o700); err != nil {
		t.Fatal(err)
	}

	if err := st.DeleteAccount("tt-a"); err == nil {
		t.Fatal("DeleteAccount succeeded despite token removal failure")
	}
	acct, err := st.GetAccount("tt-a")
	if err != nil {
		t.Fatalf("account file was removed before token delete failed: %v", err)
	}
	if acct.Label != "Keep" {
		t.Fatalf("account label = %q, want Keep", acct.Label)
	}
	if active, err := st.ActiveAccount(); err != nil || active != "tt-a" {
		t.Fatalf("active = %q, %v; want tt-a", active, err)
	}

	// Once the blocker is gone, retrying deletion succeeds.
	if err := os.RemoveAll(tokenPath); err != nil {
		t.Fatal(err)
	}
	if err := st.DeleteAccount("tt-a"); err != nil {
		t.Fatalf("DeleteAccount retry: %v", err)
	}
	if _, err := st.GetAccount("tt-a"); err == nil {
		t.Fatal("account still present after retry")
	}
	if active, err := st.ActiveAccount(); err != nil || active != "" {
		t.Fatalf("active after retry = %q, %v; want empty", active, err)
	}
}

func TestSetActiveAccount(t *testing.T) {
	st := openTestStore(t, WithoutKeyring())
	if err := st.SaveAccount(&Account{ID: "tt-a"}); err != nil {
		t.Fatal(err)
	}
	if active, err := st.ActiveAccount(); err != nil || active != "" {
		t.Fatalf("initial active = %q, %v", active, err)
	}
	if err := st.SetActiveAccount("tt-a"); err != nil {
		t.Fatalf("SetActiveAccount: %v", err)
	}
	active, err := st.ActiveAccount()
	if err != nil || active != "tt-a" {
		t.Fatalf("active = %q, %v", active, err)
	}
	checkPerm(t, filepath.Join(st.Dir(), "state.json"), 0o600)

	if err := st.SetActiveAccount("tt-missing"); err == nil {
		t.Fatal("SetActiveAccount missing succeeded")
	} else {
		requireCode(t, err, apperr.CodeNotFound)
	}
	if err := st.SetActiveAccount("../bad"); err == nil {
		t.Fatal("SetActiveAccount invalid id succeeded")
	}
	if active, _ := st.ActiveAccount(); active != "tt-a" {
		t.Fatalf("failed SetActiveAccount changed active to %q", active)
	}
	if err := st.SetActiveAccount(""); err != nil {
		t.Fatalf("SetActiveAccount clear: %v", err)
	}
	if active, _ := st.ActiveAccount(); active != "" {
		t.Fatalf("active after clear = %q", active)
	}
}

func TestMigrateLegacy(t *testing.T) {
	token := "abcdef0123456789"
	id := MakeAccountID("", "", "", token)
	cwd := t.TempDir()
	legacyPath := filepath.Join(cwd, "config.json")
	legacy := map[string]any{
		"title":         "Legacy title",
		"game":          "Fortnite",
		"audience_type": "1",
		"token":         token,
	}
	raw, err := json.Marshal(legacy)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(legacyPath, raw, 0o600); err != nil {
		t.Fatal(err)
	}

	st := openTestStore(t, WithoutKeyring())
	migrated, gotID, err := st.MigrateLegacy(cwd)
	if err != nil {
		t.Fatalf("MigrateLegacy: %v", err)
	}
	if !migrated || gotID != id {
		t.Fatalf("MigrateLegacy = %v, %q; want true, %q", migrated, gotID, id)
	}
	acct, err := st.GetAccount(id)
	if err != nil {
		t.Fatalf("GetAccount migrated: %v", err)
	}
	if acct.Identity.Source != "legacy" {
		t.Fatalf("source = %q, want legacy", acct.Identity.Source)
	}
	if acct.Defaults.Title != "Legacy title" || acct.Defaults.Category != "Fortnite" || acct.Defaults.AudienceType != "1" {
		t.Fatalf("defaults = %+v", acct.Defaults)
	}
	tok, err := st.Token(id)
	if err != nil || tok != token {
		t.Fatalf("migrated token = %q, %v", tok, err)
	}
	if active, err := st.ActiveAccount(); err != nil || active != id {
		t.Fatalf("active = %q, %v; want %q", active, err, id)
	}
	if _, err := os.Stat(legacyPath); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("legacy config still in place: %v", err)
	}
	imported := legacyPath + ".imported"
	if data, err := os.ReadFile(imported); err != nil || len(data) == 0 {
		t.Fatalf("imported config = %q, %v", string(data), err)
	}

	// With accounts present, migration is a no-op even if another config exists.
	againPath := filepath.Join(cwd, "config.json")
	if err := os.WriteFile(againPath, raw, 0o600); err != nil {
		t.Fatal(err)
	}
	migrated, gotID, err = st.MigrateLegacy(cwd)
	if err != nil || migrated || gotID != "" {
		t.Fatalf("second MigrateLegacy = %v, %q, %v", migrated, gotID, err)
	}
	if _, err := os.Stat(againPath); err != nil {
		t.Fatalf("second migration removed config: %v", err)
	}
}

func TestMigrateLegacyFromConfigDirAndDefaults(t *testing.T) {
	token := "fedcba9876543210"
	dir := filepath.Join(t.TempDir(), "store")
	st := openStoreAt(t, dir, WithoutKeyring())
	legacyPath := filepath.Join(dir, "config.json")
	raw := []byte(`{"title":"","game":"","audience_type":1,"token":"` + token + `"}`)
	if err := os.WriteFile(legacyPath, raw, 0o600); err != nil {
		t.Fatal(err)
	}
	cwd := t.TempDir()
	migrated, id, err := st.MigrateLegacy(cwd)
	if err != nil || !migrated {
		t.Fatalf("MigrateLegacy = %v, %q, %v", migrated, id, err)
	}
	acct, err := st.GetAccount(id)
	if err != nil {
		t.Fatal(err)
	}
	if acct.Defaults.AudienceType != "1" {
		t.Fatalf("numeric audience_type = %q, want 1", acct.Defaults.AudienceType)
	}
	if _, err := os.Stat(legacyPath); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("config-dir legacy file still present: %v", err)
	}
	if _, err := os.Stat(legacyPath + ".imported"); err != nil {
		t.Fatalf("imported file missing: %v", err)
	}

	// Empty token is ignored and the file is left alone.
	emptyDir := t.TempDir()
	emptyStore := openStoreAt(t, emptyDir, WithoutKeyring())
	emptyLegacy := filepath.Join(cwd, "config.json")
	if err := os.WriteFile(emptyLegacy, []byte(`{"title":"x","game":"y","token":""}`), 0o600); err != nil {
		t.Fatal(err)
	}
	migrated, id, err = emptyStore.MigrateLegacy(cwd)
	if err != nil || migrated || id != "" {
		t.Fatalf("empty token MigrateLegacy = %v, %q, %v", migrated, id, err)
	}
	if _, err := os.Stat(emptyLegacy); err != nil {
		t.Fatalf("empty-token config renamed: %v", err)
	}
}

func TestMigrateLegacyRenameFailureReturnsError(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("rename-over-directory failure differs on windows")
	}
	token := "0123456789abcdef"
	id := MakeAccountID("", "", "", token)
	cwd := t.TempDir()
	legacyPath := filepath.Join(cwd, "config.json")
	raw := []byte(`{"title":"T","game":"G","audience_type":"0","token":"` + token + `"}`)
	if err := os.WriteFile(legacyPath, raw, 0o600); err != nil {
		t.Fatal(err)
	}
	// A non-empty directory at the rename target makes os.Rename fail.
	imported := legacyPath + ".imported"
	if err := os.MkdirAll(filepath.Join(imported, "blocker"), 0o700); err != nil {
		t.Fatal(err)
	}

	st := openTestStore(t, WithoutKeyring())
	migrated, accountID, err := st.MigrateLegacy(cwd)
	if !migrated || accountID != id {
		t.Fatalf("MigrateLegacy = %v, %q; want true, %q", migrated, accountID, id)
	}
	if err == nil {
		t.Fatal("MigrateLegacy ignored rename failure")
	}
	if _, statErr := os.Stat(legacyPath); statErr != nil {
		t.Fatalf("legacy config removed despite rename failure: %v", statErr)
	}
	acct, getErr := st.GetAccount(id)
	if getErr != nil {
		t.Fatalf("migrated account not persisted on rename failure: %v", getErr)
	}
	if acct.Defaults.Title != "T" || acct.Defaults.Category != "G" {
		t.Fatalf("migrated defaults = %+v", acct.Defaults)
	}
	if tok, tokErr := st.Token(id); tokErr != nil || tok != token {
		t.Fatalf("migrated token = %q, %v", tok, tokErr)
	}
	if active, activeErr := st.ActiveAccount(); activeErr != nil || active != id {
		t.Fatalf("active = %q, %v; want %q", active, activeErr, id)
	}
}

func TestPendingLogin(t *testing.T) {
	st := openTestStore(t, WithoutKeyring())
	p := &PendingLogin{
		LoginID:      "login_1-A",
		Verifier:     "verifier",
		State:        "state",
		CallbackPort: 12345,
		URL:          "https://example.test/auth",
		ExpiresAt:    "2026-12-20T12:00:00Z",
		AccountID:    "tt-1",
		Label:        "Main",
		Use:          true,
	}
	if err := st.SavePendingLogin(p); err != nil {
		t.Fatalf("SavePendingLogin: %v", err)
	}
	if p.Status != "pending" {
		t.Fatalf("Status = %q, want pending", p.Status)
	}
	path := filepath.Join(st.Dir(), "run", "login-login_1-A.json")
	checkPerm(t, path, 0o600)

	got, err := st.GetPendingLogin("login_1-A")
	if err != nil {
		t.Fatalf("GetPendingLogin: %v", err)
	}
	if got.LoginID != p.LoginID || got.Verifier != p.Verifier || got.State != p.State ||
		got.CallbackPort != p.CallbackPort || got.URL != p.URL || got.ExpiresAt != p.ExpiresAt ||
		got.Status != "pending" || got.AccountID != "tt-1" || got.Label != "Main" || !got.Use {
		t.Fatalf("GetPendingLogin mismatch: %+v", got)
	}

	_, err = st.GetPendingLogin("missing")
	requireCode(t, err, apperr.CodeNotFound)

	bad := []string{"", "../evil", "a/b", strings.Repeat("a", 65), "has space"}
	for _, id := range bad {
		if err := st.SavePendingLogin(&PendingLogin{LoginID: id}); err == nil {
			t.Fatalf("SavePendingLogin accepted invalid id %q", id)
		}
		if _, err := st.GetPendingLogin(id); err == nil {
			t.Fatalf("GetPendingLogin accepted invalid id %q", id)
		}
	}
	if err := st.SavePendingLogin(nil); err == nil {
		t.Fatal("SavePendingLogin(nil) succeeded")
	}
	if _, err := os.Stat(filepath.Join(filepath.Dir(st.Dir()), "run", "login-../evil.json")); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("traversal pending login file exists: %v", err)
	}
}
