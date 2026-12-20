package main

import (
	"os"

	"github.com/egoist/mygo"
	"github.com/egoist/mygo/ui"

	"github.com/jveko/streamlabs-tiktok-stream-key-generator/internal/buildinfo"
	"github.com/jveko/streamlabs-tiktok-stream-key-generator/internal/cli"
	"github.com/jveko/streamlabs-tiktok-stream-key-generator/internal/core"
	"github.com/jveko/streamlabs-tiktok-stream-key-generator/internal/store"
)

func main() {
	os.Exit(runMain(os.Args[1:], nil))
}

// runMain dispatches to the CLI, or opens the desktop window when no
// arguments are given. The GUI runs on the main goroutine as MyGo requires.
func runMain(args []string, dep *cli.Deps) int {
	if dep == nil {
		d := cli.DefaultDeps(appVersion())
		d.RunGUI = runGUI
		dep = d
	}
	if len(args) == 0 {
		args = []string{"gui"}
	}
	return cli.Run(args, dep)
}

func appVersion() string {
	if v := mygo.App.Version(); v != "" {
		return v
	}
	return buildinfo.VersionString()
}

func runGUI(account, configDir string) error {
	dir, err := store.ConfigDir(configDir)
	if err != nil {
		return err
	}
	st, err := store.Open(dir)
	if err != nil {
		return err
	}
	if cwd, err := os.Getwd(); err == nil {
		_, _, _ = st.MigrateLegacy(cwd)
	}
	svc := core.New(st)
	a := newApp(svc, guiOptions{
		InitialAccount: account,
		Version:        appVersion(),
	})
	mygo.App.WhenReady(func() {
		mygo.NewWindow(mygo.WindowOptions{
			Title:     windowTitle,
			Width:     guiWindowWidth,
			Height:    guiWindowHeight,
			MinWidth:  guiMinWidth,
			MinHeight: guiMinHeight,
			StateKey:  "main",
			Content:   ui.View(a.view),
		})
	})
	return mygo.App.Run()
}
