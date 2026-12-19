// Package localtoken performs a read-only scan of Streamlabs Desktop's local
// LevelDB files for previously stored API tokens.
package localtoken

import (
	"bytes"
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

var tokenRe = regexp.MustCompile(`(?i)"apiToken":"([0-9a-f]+)"`)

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
// a path containing glob metacharacters is used as-is; anything else is treated
// as a directory and expanded to its *.log and *.ldb patterns.
func PatternsForPath(p string) ([]string, error) {
	if p == "" {
		return DefaultPatterns()
	}
	if strings.ContainsAny(p, "*?[") {
		return []string{p}, nil
	}
	return dirPatterns(p), nil
}

func dirPatterns(dir string) []string {
	return []string{
		filepath.Join(dir, "*.log"),
		filepath.Join(dir, "*.ldb"),
	}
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

		if bytes.IndexByte(data, 0) >= 0 {
			data = bytes.ReplaceAll(data, []byte{0}, nil)
		}
		matches := tokenRe.FindAllSubmatch(data, -1)
		if len(matches) == 0 {
			continue
		}
		stats.FilesMatched++

		// Within a LevelDB log, later writes appear later in the file, so
		// walk matches backwards to prefer the most recent value.
		for i := len(matches) - 1; i >= 0; i-- {
			token := string(matches[i][1])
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
