// Package buildinfo holds build-time metadata shared by the GUI and CLI.
package buildinfo

// Version is the fallback application version when the packaged app does not
// provide one. Keep it in sync with mygo.json.
var Version = "0.1.0"

// MyGoVersion is the pinned MyGo framework version.
const MyGoVersion = "1.0.0-beta.14"
