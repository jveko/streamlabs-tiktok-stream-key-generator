// Package buildinfo holds build-time metadata shared by the GUI and CLI.
package buildinfo

import (
	"runtime/debug"
	"strings"
)

// Version is the fallback application version when neither the packaged app
// nor Go module metadata provides one. Keep it in sync with mygo.json.
var Version = "0.1.0"

// MyGoVersion is the pinned MyGo framework version.
const MyGoVersion = "1.0.0-beta.14"

// VersionString returns the Go module version reported by debug.ReadBuildInfo
// (which makes `go install ...@vX.Y.Z` accurate), falling back to Version.
func VersionString() string {
	main := ""
	if bi, ok := debug.ReadBuildInfo(); ok {
		main = bi.Main.Version
	}
	return ResolveVersion(main, Version)
}

// ResolveVersion strips a leading "v" from a Go module version and ignores
// empty or "(devel)" values.
func ResolveVersion(mainVersion, fallback string) string {
	v := strings.TrimPrefix(mainVersion, "v")
	if v != "" && v != "(devel)" {
		return v
	}
	return fallback
}
