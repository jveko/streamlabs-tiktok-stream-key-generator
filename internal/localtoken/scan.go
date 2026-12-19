// Package localtoken performs a read-only scan of Streamlabs Desktop's local
// LevelDB files for previously stored API tokens.
package localtoken

import (
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
	"time"

	"github.com/jveko/streamlabs-tiktok-stream-key-generator/internal/apperr"
)

const maxFileSize int64 = 64 * 1024 * 1024 // 64 MiB

// rawTokenRe matches ASCII records. The UTF-16LE form is scanned separately so
// that stripping NUL bytes can never splice bytes across records.
var rawTokenRe = regexp.MustCompile(`(?i)"apiToken":"([0-9a-f]+)"`)

// utf16TokenPrefix is the UTF-16LE encoding of `"apiToken":"` (ASCII bytes
// interleaved with 0x00). Its letter bytes are compared case-insensitively.
var utf16TokenPrefix = []byte{
	'"', 0, 'a', 0, 'p', 0, 'i', 0, 'T', 0, 'o', 0, 'k', 0, 'e', 0, 'n', 0,
	'"', 0, ':', 0, '"', 0,
}

// Stats summarizes a scan.
type Stats struct {
	FilesScanned int
	FilesMatched int
	FilesSkipped int
}

// DefaultDir returns the Streamlabs Desktop LevelDB directory under the
// user's configuration directory.
func DefaultDir() (string, error) {
	configDir, err := os.UserConfigDir()
	if err != nil {
		return "", fmt.Errorf("localtoken: determine user config dir: %w", err)
	}
	return filepath.Join(configDir, "slobs-client", "Local Storage", "leveldb"), nil
}

// DefaultPatterns returns the glob patterns for the default LevelDB directory.
func DefaultPatterns() ([]string, error) {
	dir, err := DefaultDir()
	if err != nil {
		return nil, err
	}
	return dirPatterns(dir), nil
}

// PatternsForPath returns glob patterns for p. An empty p uses DefaultPatterns;
// an existing directory (even one whose name contains glob metacharacters) is
// expanded to its *.log and *.ldb patterns; a path containing glob
// metacharacters is otherwise used as-is; anything else is treated as a
// directory.
func PatternsForPath(p string) ([]string, error) {
	if p == "" {
		return DefaultPatterns()
	}
	if info, err := os.Stat(p); err == nil && info.IsDir() {
		return dirPatterns(p), nil
	}
	if strings.ContainsAny(p, "*?[") {
		return []string{p}, nil
	}
	return dirPatterns(p), nil
}

func dirPatterns(dir string) []string {
	dir = escapeGlobMeta(dir)
	return []string{
		filepath.Join(dir, "*.log"),
		filepath.Join(dir, "*.ldb"),
	}
}

// escapeGlobMeta rewrites glob metacharacters in a literal path so that
// filepath.Glob matches the path itself rather than treating it as a pattern.
func escapeGlobMeta(p string) string {
	if !strings.ContainsAny(p, "*?[") {
		return p
	}
	var b strings.Builder
	b.Grow(len(p) + 8)
	for i := range len(p) {
		switch p[i] {
		case '*':
			b.WriteString("[*]")
		case '?':
			b.WriteString("[?]")
		case '[':
			b.WriteString("[[]")
		default:
			b.WriteByte(p[i])
		}
	}
	return b.String()
}

type fileEntry struct {
	path string
	mod  time.Time
}

// Scan reads the regular files matched by patterns, newest first, and returns
// the API tokens found in them in reverse write order. Patterns are expanded
// with filepath.Glob; an invalid pattern returns an apperr.CodeUsage error.
// Symlinks, non-regular files, unreadable files, and files larger than 64 MiB
// are skipped and counted in Stats.FilesSkipped.
func Scan(patterns []string) ([]string, Stats, error) {
	var stats Stats
	seenFiles := make(map[string]struct{})
	var files []fileEntry

	for _, pattern := range patterns {
		matches, err := filepath.Glob(pattern)
		if err != nil {
			return nil, stats, apperr.New(apperr.CodeUsage, fmt.Sprintf("invalid glob pattern %q: %v", pattern, err))
		}
		for _, match := range matches {
			path := filepath.Clean(match)
			if _, seen := seenFiles[path]; seen {
				continue
			}
			seenFiles[path] = struct{}{}

			info, err := os.Lstat(path)
			if err != nil {
				stats.FilesSkipped++
				continue
			}
			mode := info.Mode()
			if mode&os.ModeSymlink != 0 || !mode.IsRegular() {
				stats.FilesSkipped++
				continue
			}
			if info.Size() > maxFileSize {
				stats.FilesSkipped++
				continue
			}
			files = append(files, fileEntry{path: path, mod: info.ModTime()})
		}
	}

	sort.Slice(files, func(i, j int) bool {
		if !files[i].mod.Equal(files[j].mod) {
			return files[i].mod.After(files[j].mod)
		}
		return files[i].path < files[j].path
	})

	tokens := make([]string, 0)
	seenTokens := make(map[string]struct{})
	for _, f := range files {
		data, err := os.ReadFile(f.path)
		if err != nil {
			stats.FilesSkipped++
			continue
		}
		stats.FilesScanned++

		matches := findTokenMatches(data)
		if len(matches) == 0 {
			continue
		}
		stats.FilesMatched++

		// Within a LevelDB log, later writes appear later in the file, so
		// walk matches backwards to prefer the most recent value.
		for i := len(matches) - 1; i >= 0; i-- {
			token := matches[i].token
			key := strings.ToLower(token)
			if _, seen := seenTokens[key]; seen {
				continue
			}
			seenTokens[key] = struct{}{}
			tokens = append(tokens, token)
		}
	}

	return tokens, stats, nil
}

type tokenMatch struct {
	offset int
	token  string
}

// findTokenMatches returns ASCII and UTF-16LE token occurrences ordered by
// byte offset, with identical offset/token pairs deduplicated.
func findTokenMatches(data []byte) []tokenMatch {
	raw := findRawTokenMatches(data)
	utf := findUTF16TokenMatches(data)
	if len(utf) == 0 {
		return raw
	}
	if len(raw) == 0 {
		return utf
	}

	matches := make([]tokenMatch, 0, len(raw)+len(utf))
	matches = append(matches, raw...)
	matches = append(matches, utf...)
	sort.SliceStable(matches, func(i, j int) bool {
		return matches[i].offset < matches[j].offset
	})
	deduped := matches[:0]
	for i, m := range matches {
		if i > 0 && m == matches[i-1] {
			continue
		}
		deduped = append(deduped, m)
	}
	return deduped
}

func findRawTokenMatches(data []byte) []tokenMatch {
	indexes := rawTokenRe.FindAllSubmatchIndex(data, -1)
	if len(indexes) == 0 {
		return nil
	}
	out := make([]tokenMatch, 0, len(indexes))
	for _, m := range indexes {
		out = append(out, tokenMatch{offset: m[0], token: string(data[m[2]:m[3]])})
	}
	return out
}

func findUTF16TokenMatches(data []byte) []tokenMatch {
	prefixLen := len(utf16TokenPrefix)
	if len(data) < prefixLen+4 {
		return nil
	}
	var out []tokenMatch
	for i := 0; i+prefixLen <= len(data); i++ {
		if data[i] != '"' || data[i+1] != 0 {
			continue
		}
		if !utf16PrefixAt(data[i:]) {
			continue
		}
		j := i + prefixLen
		hexStart := j
		for j+1 < len(data) && data[j+1] == 0 && isHexByte(data[j]) {
			j += 2
		}
		if j == hexStart {
			continue
		}
		if j+1 < len(data) && data[j] == '"' && data[j+1] == 0 {
			token := make([]byte, 0, (j-hexStart)/2)
			for k := hexStart; k < j; k += 2 {
				token = append(token, data[k])
			}
			out = append(out, tokenMatch{offset: i, token: string(token)})
		}
	}
	return out
}

func utf16PrefixAt(data []byte) bool {
	if len(data) < len(utf16TokenPrefix) {
		return false
	}
	for k, want := range utf16TokenPrefix {
		got := data[k]
		if k%2 == 1 {
			if got != 0 {
				return false
			}
			continue
		}
		if (want >= 'A' && want <= 'Z') || (want >= 'a' && want <= 'z') {
			if lowerASCII(got) != lowerASCII(want) {
				return false
			}
			continue
		}
		if got != want {
			return false
		}
	}
	return true
}

func isHexByte(c byte) bool {
	return (c >= '0' && c <= '9') || (c >= 'a' && c <= 'f') || (c >= 'A' && c <= 'F')
}

func lowerASCII(c byte) byte {
	if c >= 'A' && c <= 'Z' {
		return c + ('a' - 'A')
	}
	return c
}
