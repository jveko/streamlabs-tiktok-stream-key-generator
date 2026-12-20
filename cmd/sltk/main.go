package main

import (
	"os"

	"github.com/jveko/streamlabs-tiktok-stream-key-generator/internal/buildinfo"
	"github.com/jveko/streamlabs-tiktok-stream-key-generator/internal/cli"
)

func main() {
	os.Exit(cli.Run(os.Args[1:], cli.DefaultDeps(buildinfo.VersionString())))
}
