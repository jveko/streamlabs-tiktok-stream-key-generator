package localtoken

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/jveko/streamlabs-tiktok-stream-key-generator/internal/apperr"
)

// utf16LE encodes ASCII text as UTF-16LE (each byte followed by 0x00), the
// format Streamlabs Desktop uses for some LevelDB values.
func utf16LE(s string) []byte {
	out := make([]byte, 0, len(s)*2)
	for i := range len(s) {
		out = append(out, s[i], 0)
	}
	return out
}

func writeFileAt(t *testing.T, path string, data []byte, mod time.Time) {
	t.Helper()
	if err := os.WriteFile(path, data, 0o600); err != nil {
		t.Fatalf("write %s: %v", path, err)
	}
	if err := os.Chtimes(path, mod, mod); err != nil {
		t.Fatalf("chtimes %s: %v", path, err)
	}
}

func TestDefaultDirAndPatterns(t *testing.T) {
	cfg, err := os.UserConfigDir()
	if err != nil {
		t.Fatalf("UserConfigDir: %v", err)
	}
	wantDir := filepath.Join(cfg, "slobs-client", "Local Storage", "leveldb")
	dir, err := DefaultDir()
	if err != nil {
		t.Fatalf("DefaultDir: %v", err)
	}
	if dir != wantDir {
		t.Fatalf("DefaultDir = %q, want %q", dir, wantDir)
	}

	patterns, err := DefaultPatterns()
	if err != nil {
		t.Fatalf("DefaultPatterns: %v", err)
	}
	want := []string{
		filepath.Join(wantDir, "*.log"),
		filepath.Join(wantDir, "*.ldb"),
	}
	if len(patterns) != len(want) {
		t.Fatalf("DefaultPatterns = %v, want %v", patterns, want)
	}
	for i := range want {
		if patterns[i] != want[i] {
			t.Fatalf("DefaultPatterns[%d] = %q, want %q", i, patterns[i], want[i])
		}
	}
}

func TestPatternsForPath(t *testing.T) {
	t.Setenv("XDG_CONFIG_HOME", filepath.Join(t.TempDir(), "config"))
	t.Setenv("HOME", t.TempDir())

	dir := t.TempDir()
	t.Run("empty uses defaults", func(t *testing.T) {
		got, err := PatternsForPath("")
		if err != nil {
			t.Fatalf("PatternsForPath: %v", err)
		}
		want, _ := DefaultPatterns()
		if strings.Join(got, "|") != strings.Join(want, "|") {
			t.Fatalf("got %v, want %v", got, want)
		}
	})
	t.Run("existing directory", func(t *testing.T) {
		got, err := PatternsForPath(dir)
		if err != nil {
			t.Fatalf("PatternsForPath: %v", err)
		}
		want := []string{filepath.Join(dir, "*.log"), filepath.Join(dir, "*.ldb")}
		if strings.Join(got, "|") != strings.Join(want, "|") {
			t.Fatalf("got %v, want %v", got, want)
		}
	})
	t.Run("glob pattern passthrough", func(t *testing.T) {
		for _, p := range []string{"/x/*.ldb", "/x/a?.log", "/x/[ab].log"} {
			got, err := PatternsForPath(p)
			if err != nil {
				t.Fatalf("PatternsForPath(%q): %v", p, err)
			}
			if len(got) != 1 || got[0] != p {
				t.Fatalf("PatternsForPath(%q) = %v, want [%q]", p, got, p)
			}
		}
	})
	t.Run("missing path treated as dir", func(t *testing.T) {
		p := filepath.Join(dir, "missing")
		got, err := PatternsForPath(p)
		if err != nil {
			t.Fatalf("PatternsForPath: %v", err)
		}
		want := []string{filepath.Join(p, "*.log"), filepath.Join(p, "*.ldb")}
		if strings.Join(got, "|") != strings.Join(want, "|") {
			t.Fatalf("got %v, want %v", got, want)
		}
	})
	t.Run("existing regular file joined as dir", func(t *testing.T) {
		f := filepath.Join(dir, "plain.txt")
		if err := os.WriteFile(f, []byte("x"), 0o600); err != nil {
			t.Fatal(err)
		}
		got, err := PatternsForPath(f)
		if err != nil {
			t.Fatalf("PatternsForPath: %v", err)
		}
		want := []string{filepath.Join(f, "*.log"), filepath.Join(f, "*.ldb")}
		if strings.Join(got, "|") != strings.Join(want, "|") {
			t.Fatalf("got %v, want %v", got, want)
		}
	})
}

func TestScanOrderDedupeAndStats(t *testing.T) {
	dir := t.TempDir()
	base := time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)

	oldLog := filepath.Join(dir, "000001.log")
	writeFileAt(t, oldLog, utf16LE(`data{"apiToken":"aaaa1111"}`), base.Add(1*time.Hour))

	midLDB := filepath.Join(dir, "000002.ldb")
	writeFileAt(t, midLDB, []byte(`x{"apiToken":"bbbb2222"}y{"apiToken":"AAAA1111"}z`), base.Add(2*time.Hour))

	newLog := filepath.Join(dir, "000003.log")
	writeFileAt(t, newLog, []byte(`{"apiToken":"CCCC3333"}{"apiToken":"bbbb2222"}`), base.Add(3*time.Hour))

	// Ignored extension and non-hex token should not be collected.
	ignored := filepath.Join(dir, "ignored.txt")
	writeFileAt(t, ignored, []byte(`{"apiToken":"dddd4444"}`), base.Add(4*time.Hour))
	nonHex := filepath.Join(dir, "000004.log")
	writeFileAt(t, nonHex, []byte(`{"apiToken":"not-hex"}`), base.Add(4*time.Hour))

	patterns, err := PatternsForPath(dir)
	if err != nil {
		t.Fatalf("PatternsForPath: %v", err)
	}
	// Add duplicates to exercise pattern deduplication.
	patterns = append(patterns, oldLog, filepath.Join(dir, "*.log"), filepath.Join(dir, "*.ldb"))

	tokens, stats, err := Scan(patterns)
	if err != nil {
		t.Fatalf("Scan: %v", err)
	}

	// Newest file first; within a file, later matches first; dedupe is
	// case-insensitive keeping the first occurrence.
	want := []string{"bbbb2222", "CCCC3333", "AAAA1111"}
	if strings.Join(tokens, ",") != strings.Join(want, ",") {
		t.Fatalf("tokens = %v, want %v", tokens, want)
	}
	if stats.FilesScanned != 4 {
		t.Errorf("FilesScanned = %d, want 4", stats.FilesScanned)
	}
	if stats.FilesMatched != 3 {
		t.Errorf("FilesMatched = %d, want 3", stats.FilesMatched)
	}
}

func TestScanDoesNotSpliceNULSeparatedRecords(t *testing.T) {
	dir := t.TempDir()
	// Removing NULs would turn these into "apiToken":"aabb" and a valid
	// token, but the raw records are invalid and must not match.
	writeFileAt(t, filepath.Join(dir, "000001.log"), []byte(`{"apiToken":"aa`+"\x00"+`bb"}`), time.Now())
	writeFileAt(t, filepath.Join(dir, "000002.ldb"), []byte(`{"apiToken`+"\x00"+`":"aabb"}`), time.Now())

	patterns, err := PatternsForPath(dir)
	if err != nil {
		t.Fatal(err)
	}
	tokens, stats, err := Scan(patterns)
	if err != nil {
		t.Fatalf("Scan: %v", err)
	}
	if len(tokens) != 0 {
		t.Fatalf("tokens = %v, want none", tokens)
	}
	if stats.FilesScanned != 2 {
		t.Errorf("FilesScanned = %d, want 2", stats.FilesScanned)
	}
	if stats.FilesMatched != 0 {
		t.Errorf("FilesMatched = %d, want 0", stats.FilesMatched)
	}
}

func TestScanUTF16LETokens(t *testing.T) {
	dir := t.TempDir()
	content := append(utf16LE(`{"apiToken":"1111aaaa"}`), utf16LE(`{"APITOKEN":"DeadBeef"}`)...)
	writeFileAt(t, filepath.Join(dir, "000001.log"), content, time.Now())

	patterns, err := PatternsForPath(dir)
	if err != nil {
		t.Fatal(err)
	}
	tokens, stats, err := Scan(patterns)
	if err != nil {
		t.Fatalf("Scan: %v", err)
	}
	want := []string{"DeadBeef", "1111aaaa"}
	if strings.Join(tokens, ",") != strings.Join(want, ",") {
		t.Fatalf("tokens = %v, want %v", tokens, want)
	}
	if stats.FilesMatched != 1 {
		t.Errorf("FilesMatched = %d, want 1", stats.FilesMatched)
	}
}

func TestScanMixedASCIIAndUTF16Ordering(t *testing.T) {
	dir := t.TempDir()
	base := time.Date(2026, 3, 1, 0, 0, 0, 0, time.UTC)

	oldLog := append([]byte(`{"apiToken":"1111aaaa"}`), utf16LE(`{"apiToken":"2222bbbb"}`)...)
	writeFileAt(t, filepath.Join(dir, "000001.log"), oldLog, base)

	newLog := append(utf16LE(`{"apiToken":"3333cccc"}`), []byte(`{"apiToken":"4444dddd"}`)...)
	writeFileAt(t, filepath.Join(dir, "000002.log"), newLog, base.Add(time.Hour))

	patterns, err := PatternsForPath(dir)
	if err != nil {
		t.Fatal(err)
	}
	tokens, _, err := Scan(patterns)
	if err != nil {
		t.Fatalf("Scan: %v", err)
	}
	want := []string{"4444dddd", "3333cccc", "2222bbbb", "1111aaaa"}
	if strings.Join(tokens, ",") != strings.Join(want, ",") {
		t.Fatalf("tokens = %v, want %v", tokens, want)
	}
}

func TestScanSkipsSymlinksDirectoriesAndOversizedFiles(t *testing.T) {
	dir := t.TempDir()
	base := time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)

	target := filepath.Join(t.TempDir(), "target.log")
	writeFileAt(t, target, []byte(`{"apiToken":"1111aaaa"}`), base)

	// Symlink inside the scanned directory, named like a log file.
	link := filepath.Join(dir, "link.log")
	if err := os.Symlink(target, link); err != nil {
		t.Logf("symlink unsupported, skipping symlink assertion: %v", err)
	}

	// A directory matching the glob is not a regular file.
	sub := filepath.Join(dir, "sub.log")
	if err := os.Mkdir(sub, 0o700); err != nil {
		t.Fatal(err)
	}

	// Sparse file just over the 64 MiB cap.
	big := filepath.Join(dir, "big.ldb")
	f, err := os.Create(big)
	if err != nil {
		t.Fatal(err)
	}
	if err := f.Truncate(64*1024*1024 + 1); err != nil {
		f.Close()
		t.Fatal(err)
	}
	if err := f.Close(); err != nil {
		t.Fatal(err)
	}
	_ = os.Chtimes(big, base, base)

	okFile := filepath.Join(dir, "ok.log")
	writeFileAt(t, okFile, []byte(`{"apiToken":"2222bbbb"}`), base)

	patterns, err := PatternsForPath(dir)
	if err != nil {
		t.Fatal(err)
	}
	tokens, stats, err := Scan(patterns)
	if err != nil {
		t.Fatalf("Scan: %v", err)
	}
	if len(tokens) != 1 || tokens[0] != "2222bbbb" {
		t.Fatalf("tokens = %v, want [2222bbbb]", tokens)
	}
	if stats.FilesScanned != 1 {
		t.Errorf("FilesScanned = %d, want 1", stats.FilesScanned)
	}
	if stats.FilesMatched != 1 {
		t.Errorf("FilesMatched = %d, want 1", stats.FilesMatched)
	}
	wantSkipped := 2 // subdirectory + oversized file
	if _, err := os.Lstat(link); err == nil {
		if fi, lerr := os.Lstat(link); lerr == nil && fi.Mode()&os.ModeSymlink != 0 {
			wantSkipped++
		}
	}
	if stats.FilesSkipped != wantSkipped {
		t.Errorf("FilesSkipped = %d, want %d", stats.FilesSkipped, wantSkipped)
	}
}

func TestScanBadGlobReturnsUsageError(t *testing.T) {
	_, _, err := Scan([]string{"[unterminated"})
	if err == nil {
		t.Fatal("expected error for bad glob")
	}
	var ae *apperr.Error
	if !errors.As(err, &ae) {
		t.Fatalf("error type = %T, want *apperr.Error", err)
	}
	if ae.Code != apperr.CodeUsage {
		t.Fatalf("code = %q, want %q", ae.Code, apperr.CodeUsage)
	}
}

func TestScanMissingDirectoryReturnsEmpty(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "does-not-exist")
	patterns, err := PatternsForPath(dir)
	if err != nil {
		t.Fatal(err)
	}
	tokens, stats, err := Scan(patterns)
	if err != nil {
		t.Fatalf("Scan: %v", err)
	}
	if len(tokens) != 0 {
		t.Fatalf("tokens = %v, want empty", tokens)
	}
	if stats != (Stats{}) {
		t.Fatalf("stats = %+v, want zero", stats)
	}
}

func TestPatternsForPathExistingDirWithGlobMeta(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "level[db]")
	if err := os.MkdirAll(dir, 0o700); err != nil {
		t.Fatal(err)
	}
	writeFileAt(t, filepath.Join(dir, "000001.log"), []byte(`{"apiToken":"abcd1234"}`), time.Now())

	patterns, err := PatternsForPath(dir)
	if err != nil {
		t.Fatalf("PatternsForPath: %v", err)
	}
	tokens, stats, err := Scan(patterns)
	if err != nil {
		t.Fatalf("Scan: %v", err)
	}
	if len(tokens) != 1 || tokens[0] != "abcd1234" {
		t.Fatalf("tokens = %v, want [abcd1234]", tokens)
	}
	if stats.FilesScanned != 1 {
		t.Errorf("FilesScanned = %d, want 1", stats.FilesScanned)
	}
}

func TestScanTieBreaksByPathAscending(t *testing.T) {
	dir := t.TempDir()
	mod := time.Date(2026, 2, 2, 0, 0, 0, 0, time.UTC)
	a := filepath.Join(dir, "a.log")
	b := filepath.Join(dir, "b.log")
	writeFileAt(t, a, []byte(`{"apiToken":"aaaa"}`), mod)
	writeFileAt(t, b, []byte(`{"apiToken":"bbbb"}`), mod)

	patterns, err := PatternsForPath(dir)
	if err != nil {
		t.Fatal(err)
	}
	tokens, _, err := Scan(patterns)
	if err != nil {
		t.Fatal(err)
	}
	if len(tokens) != 2 || tokens[0] != "aaaa" || tokens[1] != "bbbb" {
		t.Fatalf("tokens = %v, want [aaaa bbbb]", tokens)
	}
}
