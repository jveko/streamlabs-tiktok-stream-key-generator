package main

import (
	"bytes"
	"encoding/json"
	"strings"
	"testing"

	"github.com/jveko/streamlabs-tiktok-stream-key-generator/internal/cli"
)

func TestRunMainNoArgsOpensGUI(t *testing.T) {
	var called bool
	var account string
	dep := &cli.Deps{
		Version: "test",
		Stdout:  &bytes.Buffer{},
		Stderr:  &bytes.Buffer{},
		RunGUI: func(a, configDir string) error {
			called = true
			account = a
			if configDir != "" {
				t.Fatalf("configDir %q, want empty", configDir)
			}
			return nil
		},
	}
	if code := runMain(nil, dep); code != 0 {
		t.Fatalf("exit code %d, want 0", code)
	}
	if !called || account != "" {
		t.Fatalf("RunGUI called=%v account=%q, want true and empty", called, account)
	}
}

func TestRunMainPassesGUIAccount(t *testing.T) {
	var account string
	dep := &cli.Deps{
		Version: "test",
		Stdout:  &bytes.Buffer{},
		Stderr:  &bytes.Buffer{},
		RunGUI: func(a, configDir string) error {
			account = a
			if configDir != "/tmp/sltk-test-config" {
				t.Fatalf("configDir %q, want /tmp/sltk-test-config", configDir)
			}
			return nil
		},
	}
	if code := runMain([]string{"gui", "--account", "main", "--config-dir", "/tmp/sltk-test-config"}, dep); code != 0 {
		t.Fatalf("exit code %d, want 0", code)
	}
	if account != "main" {
		t.Fatalf("account %q, want main", account)
	}
}

func TestRunMainVersionUsesCLI(t *testing.T) {
	var stdout bytes.Buffer
	dep := &cli.Deps{
		Version: "1.2.3-test",
		Stdout:  &stdout,
		Stderr:  &bytes.Buffer{},
		RunGUI: func(string, string) error {
			t.Fatal("gui must not open for version")
			return nil
		},
	}
	if code := runMain([]string{"version", "--json"}, dep); code != 0 {
		t.Fatalf("exit code %d, want 0", code)
	}
	var out struct {
		SchemaVersion string `json:"schemaVersion"`
		OK            bool   `json:"ok"`
		Data          struct {
			Version string `json:"version"`
		} `json:"data"`
	}
	if err := json.Unmarshal(stdout.Bytes(), &out); err != nil {
		t.Fatalf("version output is not JSON: %v\n%s", err, stdout.String())
	}
	if !out.OK || out.SchemaVersion != "1" || out.Data.Version != "1.2.3-test" {
		t.Fatalf("unexpected version envelope: %+v", out)
	}
}

func TestRunMainUnknownCommandExits2(t *testing.T) {
	var stderr bytes.Buffer
	dep := &cli.Deps{
		Version: "test",
		Stdout:  &bytes.Buffer{},
		Stderr:  &stderr,
		RunGUI:  func(string, string) error { return nil },
	}
	if code := runMain([]string{"nonesuch"}, dep); code != 2 {
		t.Fatalf("exit code %d, want 2", code)
	}
	if !strings.Contains(stderr.String(), "unknown command") {
		t.Fatalf("stderr %q lacks unknown command message", stderr.String())
	}
}

func TestAppVersionNonEmpty(t *testing.T) {
	if appVersion() == "" {
		t.Fatal("appVersion returned empty")
	}
}
