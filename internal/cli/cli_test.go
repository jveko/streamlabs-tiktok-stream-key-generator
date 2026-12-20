package cli

import (
	"bytes"
	"context"
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"

	"github.com/jveko/streamlabs-tiktok-stream-key-generator/internal/apperr"
	"github.com/jveko/streamlabs-tiktok-stream-key-generator/internal/auth"
	"github.com/jveko/streamlabs-tiktok-stream-key-generator/internal/buildinfo"
	"github.com/jveko/streamlabs-tiktok-stream-key-generator/internal/streamlabs"
	"github.com/jveko/streamlabs-tiktok-stream-key-generator/internal/update"
)

func TestGlobalFlagsBeforeAndAfterCommand(t *testing.T) {
	e := newTestEnv(t)
	e.seedAccount("tt-1", "alice", new(true))

	code, env, _ := e.jsonRun("--json", "--account", "tt-1", "accounts", "show")
	if code != 0 || env.Command != "accounts.show" {
		t.Fatalf("before: code=%d command=%q", code, env.Command)
	}
	var data struct {
		ID string `json:"id"`
	}
	decodeData(t, env, &data)
	if data.ID != "tt-1" {
		t.Fatalf("before: id=%q", data.ID)
	}

	code, env, _ = e.jsonRun("accounts", "show", "--account=tt-1", "--json")
	if code != 0 || env.Command != "accounts.show" {
		t.Fatalf("after: code=%d command=%q", code, env.Command)
	}
	decodeData(t, env, &data)
	if data.ID != "tt-1" {
		t.Fatalf("after: id=%q", data.ID)
	}
}

func TestConfigDirFlagAndEnvPrecedence(t *testing.T) {
	e := newTestEnv(t)
	other := t.TempDir()

	code, env, _ := e.jsonRun("--json", "--config-dir", other, "config", "path")
	if code != 0 {
		t.Fatalf("code=%d", code)
	}
	var data struct {
		Path string `json:"path"`
	}
	decodeData(t, env, &data)
	if data.Path != other {
		t.Fatalf("path=%q want %q", data.Path, other)
	}

	e2 := newTestEnv(t)
	e2.envConfigDir = other
	code, env, _ = e2.jsonRun("--json", "config", "path")
	if code != 0 {
		t.Fatalf("env code=%d", code)
	}
	decodeData(t, env, &data)
	if data.Path != other {
		t.Fatalf("env path=%q want %q", data.Path, other)
	}

	code, out, _ := e2.textRun("config", "path")
	if code != 0 || strings.TrimSpace(out) != other {
		t.Fatalf("text path code=%d out=%q", code, out)
	}
}

func TestJSONErrorEnvelope(t *testing.T) {
	e := newTestEnv(t)
	code, env, raw := e.jsonRun("bogus", "--json")
	if code != 2 {
		t.Fatalf("exit=%d want 2", code)
	}
	if env.Error == nil || env.Error.Code != apperr.CodeUsage {
		t.Fatalf("error=%+v", env.Error)
	}
	if env.Error.Hint == "" {
		t.Fatalf("expected nearest-match hint, got none")
	}
	if !strings.Contains(raw, `"warnings":[]`) || !strings.Contains(raw, `"data":null`) {
		t.Fatalf("raw envelope not as expected: %s", raw)
	}
}

func TestTextErrorGoesToStderr(t *testing.T) {
	e := newTestEnv(t)
	code, out, errOut := e.textRun("bogus")
	if code != 2 {
		t.Fatalf("exit=%d", code)
	}
	if out != "" {
		t.Fatalf("stdout=%q want empty", out)
	}
	if !strings.Contains(errOut, "error:") || !strings.Contains(errOut, "hint:") {
		t.Fatalf("stderr=%q", errOut)
	}
}

func TestInvalidGlobalTimeoutIsUsage(t *testing.T) {
	e := newTestEnv(t)
	code, env, _ := e.jsonRun("--json", "--timeout", "nope", "version")
	if code != 2 || env.Error == nil || env.Error.Code != apperr.CodeUsage {
		t.Fatalf("code=%d error=%+v", code, env.Error)
	}
}

func TestNoCommandPrintsHelp(t *testing.T) {
	e := newTestEnv(t)
	code, out, _ := e.textRun()
	if code != 0 {
		t.Fatalf("exit=%d", code)
	}
	if !strings.Contains(out, "sltk") || !strings.Contains(out, "stream start") {
		t.Fatalf("help output missing commands: %q", out)
	}
}

func TestVersionCommandAndGlobalFlag(t *testing.T) {
	e := newTestEnv(t)
	code, out, _ := e.textRun("version")
	if code != 0 || out != "sltk 1.2.3\n" {
		t.Fatalf("code=%d out=%q", code, out)
	}
	code, out, _ = e.textRun("--version")
	if code != 0 || out != "sltk 1.2.3\n" {
		t.Fatalf("global --version code=%d out=%q", code, out)
	}

	code, env, _ := e.jsonRun("version", "--json")
	if code != 0 || env.Command != "version" {
		t.Fatalf("code=%d command=%q", code, env.Command)
	}
	var data struct {
		Version     string `json:"version"`
		GoVersion   string `json:"goVersion"`
		MyGoVersion string `json:"mygoVersion"`
		OS          string `json:"os"`
		Arch        string `json:"arch"`
	}
	decodeData(t, env, &data)
	if data.Version != "1.2.3" || data.GoVersion != runtime.Version() ||
		data.MyGoVersion != buildinfo.MyGoVersion || data.OS != runtime.GOOS || data.Arch != runtime.GOARCH {
		t.Fatalf("unexpected version data: %+v", data)
	}
}

func TestHelpJSONContract(t *testing.T) {
	e := newTestEnv(t)
	for _, args := range [][]string{{"help", "--json"}, {"--json", "help"}} {
		code, env, _ := e.jsonRun(args...)
		if code != 0 {
			t.Fatalf("%v: exit=%d", args, code)
		}
		var data struct {
			Commands    []json.RawMessage `json:"commands"`
			GlobalFlags []map[string]any  `json:"globalFlags"`
			ExitCodes   map[string]string `json:"exitCodes"`
			Env         []map[string]any  `json:"env"`
			Examples    []string          `json:"examples"`
		}
		decodeData(t, env, &data)
		if len(data.Commands) == 0 || len(data.GlobalFlags) == 0 || len(data.ExitCodes) == 0 || len(data.Env) == 0 || len(data.Examples) == 0 {
			t.Fatalf("incomplete help json: %+v", data)
		}
		for _, code := range []string{"0", "1", "2", "3", "4", "5", "6", "7", "8", "9", "10", "11", "130"} {
			if _, ok := data.ExitCodes[code]; !ok {
				t.Fatalf("exitCodes missing %s", code)
			}
		}
		raw := string(env.Data)
		for _, want := range []string{"stream", "start", "auth", "login", "SLOBS_TIKTOK_CONFIG_DIR", "SLOBS_TIKTOK_ACCOUNT", "--json", "uncolored", "warnings and chatty notices"} {
			if !strings.Contains(raw, want) {
				t.Fatalf("help json missing %q", want)
			}
		}
	}

	code, out, _ := e.textRun("--help")
	if code != 0 || !strings.Contains(out, "sltk") || !strings.Contains(out, "Usage") ||
		!strings.Contains(out, "stream start") || !strings.Contains(out, "Global flags") {
		t.Fatalf("--help code=%d out=%q", code, out)
	}
	code, out, _ = e.textRun("stream", "start", "--help")
	if code != 0 || !strings.Contains(out, "--title") || !strings.Contains(out, "--key-file") {
		t.Fatalf("stream start --help code=%d out=%q", code, out)
	}
	code, out, _ = e.textRun("auth", "--help")
	if code != 0 || !strings.Contains(out, "login") {
		t.Fatalf("auth --help code=%d out=%q", code, out)
	}
}

func TestSchemaCommand(t *testing.T) {
	e := newTestEnv(t)
	code, env, _ := e.jsonRun("schema", "--json")
	if code != 0 {
		t.Fatalf("exit=%d", code)
	}
	var schema map[string]any
	decodeData(t, env, &schema)
	if !strings.Contains(schema["$schema"].(string), "2020-12") {
		t.Fatalf("$schema=%v", schema["$schema"])
	}
	raw, _ := json.Marshal(schema)
	for _, want := range []string{"schemaVersion", "warnings", "error", "ok", "data"} {
		if !strings.Contains(string(raw), want) {
			t.Fatalf("schema missing %q", want)
		}
	}

	code, out, _ := e.textRun("schema")
	if code != 0 {
		t.Fatalf("text schema exit=%d", code)
	}
	var direct map[string]any
	if err := json.Unmarshal([]byte(out), &direct); err != nil {
		t.Fatalf("schema text is not JSON: %v", err)
	}
	if direct["$schema"] == nil {
		t.Fatalf("schema text missing $schema")
	}
}

func TestCompletionCommand(t *testing.T) {
	e := newTestEnv(t)
	for _, shell := range []string{"bash", "zsh", "fish", "powershell"} {
		code, out, _ := e.textRun("completion", shell)
		if code != 0 || !strings.Contains(out, "sltk") || !strings.Contains(out, "stream start") {
			t.Fatalf("%s completion code=%d out=%q", shell, code, out)
		}
		code, env, _ := e.jsonRun("completion", shell, "--json")
		if code != 0 {
			t.Fatalf("%s json completion exit=%d", shell, code)
		}
		var data struct {
			Shell  string `json:"shell"`
			Script string `json:"script"`
		}
		decodeData(t, env, &data)
		if data.Shell != shell || !strings.Contains(data.Script, "sltk") {
			t.Fatalf("%s json data=%+v", shell, data)
		}
	}
	code, env, _ := e.jsonRun("completion", "tcsh", "--json")
	if code != 2 || env.Error == nil || env.Error.Code != apperr.CodeUsage {
		t.Fatalf("invalid shell code=%d error=%+v", code, env.Error)
	}
	code, env, _ = e.jsonRun("completion", "--json")
	if code != 2 || env.Error == nil || env.Error.Code != apperr.CodeUsage {
		t.Fatalf("missing shell code=%d error=%+v", code, env.Error)
	}
}

func TestSkillCommand(t *testing.T) {
	e := newTestEnv(t)
	code, out, _ := e.textRun("skill")
	if code != 0 {
		t.Fatalf("exit=%d", code)
	}
	for _, want := range []string{"sltk", "schemaVersion", "--json", "--yes", "--wait", "--login-id", "stream start", "uncolored", "warnings and chatty notices"} {
		if !strings.Contains(out, want) {
			t.Fatalf("skill output missing %q", want)
		}
	}
	code, env, _ := e.jsonRun("skill", "--json")
	if code != 0 {
		t.Fatalf("json exit=%d", code)
	}
	var data struct {
		Markdown string `json:"markdown"`
	}
	decodeData(t, env, &data)
	if !strings.Contains(data.Markdown, "schemaVersion") {
		t.Fatalf("json skill missing markdown")
	}
}

func TestGlobalFlagsAfterDoubleDashArePositional(t *testing.T) {
	e := newTestEnv(t)
	e.seedAccount("tt-1", "alice", new(true))
	e.b.search = []streamlabs.Category{{FullName: "Other", Synthetic: true}}
	code, out, _ := e.textRun("categories", "search", "--", "--json")
	if code != 0 {
		t.Fatalf("exit=%d", code)
	}
	if strings.HasPrefix(strings.TrimSpace(out), "{") {
		t.Fatalf("expected text output, got %q", out)
	}
	if len(e.b.searchCalls) != 1 || e.b.searchCalls[0] != "--json" {
		t.Fatalf("search calls=%v", e.b.searchCalls)
	}
}

func TestUpdateCheck(t *testing.T) {
	e := newTestEnv(t)
	var current string
	e.deps.UpdateCheck = func(ctx context.Context, cur string) (*update.Release, error) {
		current = cur
		return &update.Release{Current: cur, Latest: "1.3.0", UpdateAvailable: true, URL: "https://example.test/r"}, nil
	}
	code, env, _ := e.jsonRun("update", "check", "--json")
	if code != 0 || env.Command != "update.check" {
		t.Fatalf("code=%d command=%q", code, env.Command)
	}
	if current != "1.2.3" {
		t.Fatalf("current=%q", current)
	}
	var rel update.Release
	decodeData(t, env, &rel)
	if rel.Latest != "1.3.0" || !rel.UpdateAvailable {
		t.Fatalf("release=%+v", rel)
	}

	code, out, _ := e.textRun("update", "check")
	if code != 0 || !strings.Contains(out, "update available: 1.2.3 -> 1.3.0") || !strings.Contains(out, "https://example.test/r") {
		t.Fatalf("text code=%d out=%q", code, out)
	}

	e.deps.UpdateCheck = func(ctx context.Context, cur string) (*update.Release, error) {
		return &update.Release{Current: cur, Latest: cur}, nil
	}
	code, out, _ = e.textRun("update", "check")
	if code != 0 || !strings.Contains(out, "up to date (1.2.3)") {
		t.Fatalf("up-to-date code=%d out=%q", code, out)
	}

	e.deps.UpdateCheck = func(ctx context.Context, cur string) (*update.Release, error) {
		return nil, apperr.New(apperr.CodeNetwork, "offline")
	}
	code, env, _ = e.jsonRun("update", "check", "--json")
	if code != 5 || env.Error == nil || env.Error.Code != apperr.CodeNetwork {
		t.Fatalf("network code=%d error=%+v", code, env.Error)
	}
}

func TestDoctorChecks(t *testing.T) {
	e := newTestEnv(t)
	e.seedAccount("tt-1", "alice", new(true))
	code, env, _ := e.jsonRun("doctor", "--json")
	if code != 0 {
		t.Fatalf("exit=%d error=%+v", code, env.Error)
	}
	var data struct {
		Checks []struct {
			Name   string `json:"name"`
			Status string `json:"status"`
			Detail string `json:"detail"`
		} `json:"checks"`
	}
	decodeData(t, env, &data)
	byName := map[string]struct{ status, detail string }{}
	for _, c := range data.Checks {
		byName[c.Name] = struct{ status, detail string }{c.Status, c.Detail}
	}
	for _, name := range []string{"config_dir", "keyring", "active_account", "token", "local_streamlabs", "api", "browser"} {
		if _, ok := byName[name]; !ok {
			t.Fatalf("doctor missing check %q: %+v", name, data.Checks)
		}
	}
	if byName["config_dir"].status != "ok" {
		t.Fatalf("config_dir=%+v", byName["config_dir"])
	}
	if byName["keyring"].status != "warn" || byName["keyring"].detail != "not checked" {
		t.Fatalf("keyring=%+v", byName["keyring"])
	}
	if byName["token"].status != "ok" || byName["api"].status != "ok" || byName["browser"].status != "ok" {
		t.Fatalf("checks=%+v", byName)
	}

	// Keyring probe failure warns but does not fail doctor.
	e.deps.KeyringProbe = func() error { return errFake }
	code, env, _ = e.jsonRun("doctor", "--json")
	if code != 0 {
		t.Fatalf("keyring warn exit=%d", code)
	}
	decodeData(t, env, &data)
	for _, c := range data.Checks {
		if c.Name == "keyring" && (c.Status != "warn" || c.Detail != "fake failure") {
			t.Fatalf("keyring check=%+v", c)
		}
	}

	// API failure marks the check failed and exits 1.
	e.deps.KeyringProbe = func() error { return nil }
	e.b.setInfo(func(token string) (*streamlabs.Info, error) {
		return nil, apperr.New(apperr.CodeInvalidToken, "token rejected")
	})
	code, env, _ = e.jsonRun("doctor", "--json")
	if code != 1 || !env.OK {
		t.Fatalf("api failure code=%d ok=%v", code, env.OK)
	}
	decodeData(t, env, &data)
	var apiFailed bool
	for _, c := range data.Checks {
		if c.Name == "api" && c.Status == "fail" {
			apiFailed = true
		}
	}
	if !apiFailed {
		t.Fatalf("expected api fail: %+v", data.Checks)
	}
}

func TestDoctorEmptyConfigDoesNotFail(t *testing.T) {
	e := newTestEnv(t)
	code, env, _ := e.jsonRun("doctor", "--json")
	if code != 0 {
		t.Fatalf("exit=%d error=%+v", code, env.Error)
	}
}

func TestGUIUnavailableAndHook(t *testing.T) {
	e := newTestEnv(t)
	code, env, _ := e.jsonRun("gui", "--json")
	if code != 11 || env.Error == nil || env.Error.Code != apperr.CodeUnsupported {
		t.Fatalf("code=%d error=%+v", code, env.Error)
	}
	var gotAccount, gotConfigDir string
	e.deps.RunGUI = func(account, configDir string) error {
		gotAccount = account
		gotConfigDir = configDir
		return nil
	}
	code, env, _ = e.jsonRun("gui", "--account", "tt-9", "--config-dir", e.dir, "--json")
	if code != 0 || gotAccount != "tt-9" || gotConfigDir != e.dir {
		t.Fatalf("code=%d account=%q configDir=%q error=%+v", code, gotAccount, gotConfigDir, env.Error)
	}
	e.deps.RunGUI = func(account, configDir string) error { return apperr.New(apperr.CodeUnsupported, "no display") }
	code, env, _ = e.jsonRun("gui", "--json")
	if code != 11 || env.Error == nil {
		t.Fatalf("error code=%d env=%+v", code, env.Error)
	}
}

func TestContextTimeoutAndCancelExitCodes(t *testing.T) {
	e := newTestEnv(t)
	e.deps.Login = func(ctx context.Context, cfg auth.Config, opts auth.LoginOptions) (*auth.ExchangeResult, error) {
		<-ctx.Done()
		return nil, ctx.Err()
	}
	code, env, _ := e.jsonRun("--json", "--timeout", "20ms", "auth", "login")
	if code != 10 || env.Error == nil || env.Error.Code != apperr.CodeTimeout {
		t.Fatalf("timeout code=%d error=%+v", code, env.Error)
	}

	e.deps.Login = func(ctx context.Context, cfg auth.Config, opts auth.LoginOptions) (*auth.ExchangeResult, error) {
		return nil, context.Canceled
	}
	code, env, _ = e.jsonRun("auth", "login", "--json")
	if code != 130 || env.Error == nil || env.Error.Code != "interrupted" {
		t.Fatalf("cancel code=%d error=%+v", code, env.Error)
	}
}

func TestStreamCommandTimeoutActuallyCancels(t *testing.T) {
	e := newTestEnv(t)
	e.deps.Login = func(ctx context.Context, cfg auth.Config, opts auth.LoginOptions) (*auth.ExchangeResult, error) {
		<-ctx.Done()
		return nil, ctx.Err()
	}
	code, env, _ := e.jsonRun("auth", "login", "--json", "--timeout=20ms")
	if code != 10 || env.Error == nil || env.Error.Code != apperr.CodeTimeout {
		t.Fatalf("code=%d error=%+v", code, env.Error)
	}
}

func TestInterruptCancelsRunningCommandExit130(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("Process.Signal(os.Interrupt) is not supported on Windows")
	}
	e := newTestEnv(t)
	t.Setenv("SLOBS_TIKTOK_CONFIG_DIR", e.dir)

	ready := make(chan struct{})
	deps := *e.deps
	var outBuf, errBuf bytes.Buffer
	deps.Stdout = &outBuf
	deps.Stderr = &errBuf
	deps.Login = func(ctx context.Context, cfg auth.Config, opts auth.LoginOptions) (*auth.ExchangeResult, error) {
		close(ready)
		<-ctx.Done()
		return nil, ctx.Err()
	}

	codeCh := make(chan int, 1)
	go func() {
		codeCh <- Run([]string{"auth", "login", "--json"}, &deps)
	}()

	select {
	case <-ready:
	case <-time.After(2 * time.Second):
		t.Fatal("fake login did not start")
	}
	proc, err := os.FindProcess(os.Getpid())
	if err != nil {
		t.Fatalf("find process: %v", err)
	}
	if err := proc.Signal(os.Interrupt); err != nil {
		t.Fatalf("send interrupt: %v", err)
	}

	var code int
	select {
	case code = <-codeCh:
	case <-time.After(2 * time.Second):
		t.Fatal("command did not exit after interrupt")
	}
	if code != 130 {
		t.Fatalf("exit=%d want 130 stderr=%q", code, errBuf.String())
	}
	var env testEnvelope
	if err := json.Unmarshal(outBuf.Bytes(), &env); err != nil {
		t.Fatalf("decode envelope %q: %v (stderr=%q)", outBuf.String(), err, errBuf.String())
	}
	if env.SchemaVersion != "1" || env.Command != "auth.login" || env.OK || env.Error == nil {
		t.Fatalf("envelope=%+v", env)
	}
	if env.Error.Code != "interrupted" {
		t.Fatalf("error code=%q want interrupted", env.Error.Code)
	}
	if env.Warnings == nil {
		t.Fatalf("warnings is null")
	}

	// The signal handler must be stopped after Run returns; a following command works.
	var nextOut bytes.Buffer
	deps.Stdout = &nextOut
	if next := Run([]string{"version"}, &deps); next != 0 {
		t.Fatalf("subsequent command exit=%d", next)
	}
}

func TestHelpJSONFlagAndTopic(t *testing.T) {
	e := newTestEnv(t)

	code, env, _ := e.jsonRun("--json", "--help")
	if code != 0 || !env.OK || env.Command != "help" {
		t.Fatalf("--json --help code=%d ok=%v command=%q err=%+v", code, env.OK, env.Command, env.Error)
	}
	var full struct {
		Commands []json.RawMessage `json:"commands"`
	}
	decodeData(t, env, &full)
	if len(full.Commands) == 0 {
		t.Fatalf("--json --help returned no commands")
	}

	code, env, _ = e.jsonRun("help", "--json", "stream")
	if code != 0 || !env.OK || env.Command != "help" {
		t.Fatalf("help --json stream code=%d ok=%v err=%+v", code, env.OK, env.Error)
	}
	var stream struct {
		Name     string `json:"name"`
		Commands []struct {
			Name string `json:"name"`
		} `json:"commands"`
	}
	decodeData(t, env, &stream)
	if stream.Name != "stream" || len(stream.Commands) != 3 {
		t.Fatalf("stream descriptor=%+v", stream)
	}
	names := map[string]bool{}
	for _, c := range stream.Commands {
		names[c.Name] = true
	}
	for _, want := range []string{"status", "start", "stop"} {
		if !names[want] {
			t.Fatalf("stream descriptor missing %q: %+v", want, stream.Commands)
		}
	}

	code, env, _ = e.jsonRun("--json", "--help", "stream", "start")
	if code != 0 {
		t.Fatalf("--json --help stream start code=%d err=%+v", code, env.Error)
	}
	var start struct {
		Name  string `json:"name"`
		Flags []struct {
			Name string `json:"name"`
		} `json:"flags"`
	}
	decodeData(t, env, &start)
	if start.Name != "start" || len(start.Flags) == 0 {
		t.Fatalf("start descriptor=%+v", start)
	}

	code, env, _ = e.jsonRun("--json", "--help", "bogus")
	if code != 2 || env.Error == nil || env.Error.Code != apperr.CodeUsage {
		t.Fatalf("--json --help bogus code=%d err=%+v", code, env.Error)
	}

	// Human help remains text.
	code, out, _ := e.textRun("--help")
	if code != 0 || !strings.Contains(out, "Usage:") || strings.Contains(strings.TrimSpace(out), "\"schemaVersion\"") {
		t.Fatalf("--help text code=%d out=%q", code, out)
	}
	code, out, _ = e.textRun("help", "stream")
	if code != 0 || !strings.Contains(out, "Usage: sltk stream") || !strings.Contains(out, "status") ||
		!strings.Contains(out, "start") || !strings.Contains(out, "stop") {
		t.Fatalf("help stream text code=%d out=%q", code, out)
	}
}

func TestGlobalVersionWinsOverCommand(t *testing.T) {
	e := newTestEnv(t)
	code, env, _ := e.jsonRun("--version", "accounts", "list", "--json")
	if code != 0 || !env.OK || env.Command != "version" {
		t.Fatalf("code=%d ok=%v command=%q err=%+v", code, env.OK, env.Command, env.Error)
	}
	var data struct {
		Version string `json:"version"`
	}
	decodeData(t, env, &data)
	if data.Version != "1.2.3" {
		t.Fatalf("version=%q", data.Version)
	}

	code, out, _ := e.textRun("--version", "accounts", "list")
	if code != 0 || out != "sltk 1.2.3\n" {
		t.Fatalf("text code=%d out=%q", code, out)
	}
}

const signalHelperEnv = "SLTK_CLI_SIGNAL_HELPER"
const signalSentinelEnv = "SLTK_CLI_SIGNAL_SENTINEL"

func TestSignalCleanupHelper(t *testing.T) {
	if os.Getenv(signalHelperEnv) != "1" {
		return
	}
	sentinel := os.Getenv(signalSentinelEnv)
	ready := make(chan struct{})
	deps := DefaultDeps("1.2.3")
	var outBuf, errBuf bytes.Buffer
	deps.Stdout = &outBuf
	deps.Stderr = &errBuf
	deps.Stdin = strings.NewReader("")
	deps.IsTTY = false
	deps.Login = func(ctx context.Context, cfg auth.Config, opts auth.LoginOptions) (*auth.ExchangeResult, error) {
		close(ready)
		<-ctx.Done()
		return nil, ctx.Err()
	}
	codeCh := make(chan int, 1)
	go func() {
		codeCh <- Run([]string{"auth", "login", "--json"}, deps)
	}()
	select {
	case <-ready:
	case <-time.After(2 * time.Second):
		t.Fatal("helper: fake login did not start")
	}
	proc, err := os.FindProcess(os.Getpid())
	if err != nil {
		t.Fatal(err)
	}
	if err := proc.Signal(os.Interrupt); err != nil {
		t.Fatalf("helper: first interrupt: %v", err)
	}
	select {
	case code := <-codeCh:
		if code != 130 {
			t.Fatalf("helper: exit=%d want 130 stderr=%q", code, errBuf.String())
		}
	case <-time.After(2 * time.Second):
		t.Fatal("helper: Run did not return after first interrupt")
	}
	if err := os.WriteFile(sentinel, []byte("ok"), 0o600); err != nil {
		t.Fatal(err)
	}
	// After Run returns the handler must be stopped, so this second interrupt
	// uses the default disposition and terminates the process.
	if err := proc.Signal(os.Interrupt); err != nil {
		t.Fatalf("helper: second interrupt: %v", err)
	}
	time.Sleep(500 * time.Millisecond)
	_ = os.WriteFile(sentinel+".ignored", []byte("ignored"), 0o600)
	t.Fatal("second interrupt was ignored; signal handler was not cleaned up")
}

func TestSignalHandlerCleanedUpAfterRun(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("OS signal termination semantics differ on Windows")
	}
	dir := t.TempDir()
	sentinel := filepath.Join(dir, "graceful-ok")
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, os.Args[0], "-test.run=^TestSignalCleanupHelper$")
	cmd.Env = append(os.Environ(), signalHelperEnv+"=1", signalSentinelEnv+"="+sentinel)
	var out bytes.Buffer
	cmd.Stdout = &out
	cmd.Stderr = &out
	err := cmd.Run()
	if ctx.Err() == context.DeadlineExceeded {
		t.Fatalf("child hung after signals: %s", out.String())
	}
	if _, statErr := os.Stat(sentinel); statErr != nil {
		t.Fatalf("child did not complete graceful interrupt: %v (err=%v output=%s)", statErr, err, out.String())
	}
	if _, statErr := os.Stat(sentinel + ".ignored"); statErr == nil {
		t.Fatalf("second signal was ignored by lingering handler: %s", out.String())
	}
	if err == nil {
		t.Fatalf("child exited successfully; expected termination by second signal")
	}
}
