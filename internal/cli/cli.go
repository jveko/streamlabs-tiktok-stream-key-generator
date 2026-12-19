// Package cli implements the sltk command-line interface: global flag
// parsing, the JSON envelope contract, exit-code mapping, and every command.
package cli

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"os/signal"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"
	"time"

	"github.com/jveko/streamlabs-tiktok-stream-key-generator/internal/apperr"
	"github.com/jveko/streamlabs-tiktok-stream-key-generator/internal/auth"
	"github.com/jveko/streamlabs-tiktok-stream-key-generator/internal/buildinfo"
	"github.com/jveko/streamlabs-tiktok-stream-key-generator/internal/core"
	"github.com/jveko/streamlabs-tiktok-stream-key-generator/internal/localtoken"
	"github.com/jveko/streamlabs-tiktok-stream-key-generator/internal/store"
	"github.com/jveko/streamlabs-tiktok-stream-key-generator/internal/streamlabs"
	"github.com/jveko/streamlabs-tiktok-stream-key-generator/internal/update"
)

// Deps holds every external dependency of the CLI so tests can inject fakes.
type Deps struct {
	Version       string
	Stdin         io.Reader
	Stdout        io.Writer
	Stderr        io.Writer
	IsTTY         bool
	Now           func() time.Time
	OpenStore     func(dir string) (*store.Store, error)
	NewAPI        func(token string) core.API
	Login         func(ctx context.Context, cfg auth.Config, opts auth.LoginOptions) (*auth.ExchangeResult, error)
	Exchange      func(ctx context.Context, cfg auth.Config, code, verifier string) (*auth.ExchangeResult, error)
	OpenBrowser   func(url string) error
	Scan          func(patterns []string) ([]string, localtoken.Stats, error)
	UpdateCheck   func(ctx context.Context, current string) (*update.Release, error)
	StartDetached func(loginID, configDir string) error
	RunGUI        func(account, configDir string) error
	AuthBaseURL   string
	KeyringProbe  func() error
	PollInterval  time.Duration
}

// DefaultDeps returns a Deps wired to the real implementations.
func DefaultDeps(version string) *Deps {
	return &Deps{
		Version:       version,
		Stdin:         os.Stdin,
		Stdout:        os.Stdout,
		Stderr:        os.Stderr,
		IsTTY:         stdinIsTerminal(),
		Now:           time.Now,
		OpenStore:     func(dir string) (*store.Store, error) { return store.Open(dir) },
		NewAPI:        func(token string) core.API { return streamlabs.New(token) },
		Login:         auth.Login,
		Exchange:      auth.Exchange,
		OpenBrowser:   auth.OpenBrowser,
		Scan:          localtoken.Scan,
		UpdateCheck:   update.CheckLatest,
		StartDetached: defaultStartDetached,
		RunGUI:        nil,
		AuthBaseURL:   "",
		KeyringProbe:  nil,
		PollInterval:  200 * time.Millisecond,
	}
}

func stdinIsTerminal() bool {
	info, err := os.Stdin.Stat()
	if err != nil {
		return false
	}
	return info.Mode()&os.ModeCharDevice != 0
}

func (d *Deps) withDefaults() *Deps {
	def := DefaultDeps("")
	if d == nil {
		d = def
	}
	out := *d
	if out.Version == "" {
		out.Version = buildinfo.Version
	}
	if out.Stdin == nil {
		out.Stdin = os.Stdin
	}
	if out.Stdout == nil {
		out.Stdout = os.Stdout
	}
	if out.Stderr == nil {
		out.Stderr = os.Stderr
	}
	if out.Now == nil {
		out.Now = time.Now
	}
	if out.OpenStore == nil {
		out.OpenStore = def.OpenStore
	}
	if out.NewAPI == nil {
		out.NewAPI = def.NewAPI
	}
	if out.Login == nil {
		out.Login = def.Login
	}
	if out.Exchange == nil {
		out.Exchange = def.Exchange
	}
	if out.OpenBrowser == nil {
		out.OpenBrowser = def.OpenBrowser
	}
	if out.Scan == nil {
		out.Scan = def.Scan
	}
	if out.UpdateCheck == nil {
		out.UpdateCheck = def.UpdateCheck
	}
	if out.StartDetached == nil {
		out.StartDetached = def.StartDetached
	}
	if out.PollInterval <= 0 {
		out.PollInterval = 200 * time.Millisecond
	}
	// KeyringProbe stays nil by default so doctor reports "not checked".
	// RunGUI stays nil so builds without a GUI return exit 11 for `gui`.
	return &out
}

type globalOpts struct {
	JSON       bool
	NDJSON     bool
	Account    string
	ConfigDir  string
	Yes        bool
	DryRun     bool
	Timeout    time.Duration
	TimeoutSet bool
	NoColor    bool
	Verbose    bool
	Quiet      bool
	Version    bool
	Help       bool
}

var commandValueFlags = map[string]bool{
	"--label":         true,
	"--code":          true,
	"--login-id":      true,
	"--callback-port": true,
	"--token-file":    true,
	"--path":          true,
	"--title":         true,
	"--category":      true,
	"--category-id":   true,
	"--key-file":      true,
	"--limit":         true,
	"--id":            true,
}

func usageErr(message, hint string) *apperr.Error {
	e := apperr.New(apperr.CodeUsage, message)
	e.Hint = hint
	return e
}

func extractGlobals(args []string) (globalOpts, []string, error) {
	var g globalOpts
	rem := make([]string, 0, len(args))
	for i := 0; i < len(args); i++ {
		tok := args[i]
		if tok == "--" {
			rem = append(rem, args[i:]...)
			break
		}
		if tok == "-" || !strings.HasPrefix(tok, "-") {
			rem = append(rem, tok)
			continue
		}
		name := tok
		val := ""
		hasVal := false
		if j := strings.IndexByte(tok, '='); j >= 0 {
			name, val, hasVal = tok[:j], tok[j+1:], true
		}
		switch name {
		case "--json", "--ndjson", "--no-color", "--verbose", "--quiet", "-q",
			"--yes", "-y", "--dry-run", "--version", "-v", "--help", "-h":
			b := true
			if hasVal {
				parsed, err := strconv.ParseBool(val)
				if err != nil {
					return g, rem, usageErr("invalid boolean value for "+name+": "+val, "")
				}
				b = parsed
			}
			switch name {
			case "--json":
				g.JSON = b
			case "--ndjson":
				g.NDJSON = b
			case "--no-color":
				g.NoColor = b
			case "--verbose":
				g.Verbose = b
			case "--quiet", "-q":
				g.Quiet = b
			case "--yes", "-y":
				g.Yes = b
			case "--dry-run":
				g.DryRun = b
			case "--version", "-v":
				g.Version = b
			case "--help", "-h":
				g.Help = b
			}
			continue
		case "--account", "--config-dir":
			if !hasVal {
				if i+1 >= len(args) {
					return g, rem, usageErr(name+" requires a value", "")
				}
				i++
				val = args[i]
			}
			if val == "" {
				return g, rem, usageErr(name+" requires a non-empty value", "")
			}
			if name == "--account" {
				g.Account = val
			} else {
				g.ConfigDir = val
			}
			continue
		case "--timeout":
			if !hasVal {
				if i+1 >= len(args) {
					return g, rem, usageErr("--timeout requires a duration", "example: --timeout 30s")
				}
				i++
				val = args[i]
			}
			d, err := time.ParseDuration(val)
			if err != nil || d <= 0 {
				return g, rem, usageErr("invalid --timeout value: "+val, "use a duration like 30s or 5m")
			}
			g.Timeout = d
			g.TimeoutSet = true
			continue
		}
		if !hasVal && commandValueFlags[name] {
			rem = append(rem, tok)
			if i+1 < len(args) {
				i++
				rem = append(rem, args[i])
			}
			continue
		}
		rem = append(rem, tok)
	}
	return g, rem, nil
}

func hasJSONFlag(args []string) bool {
	for _, a := range args {
		if a == "--" {
			break
		}
		if a == "--json" || a == "--ndjson" {
			return true
		}
		if strings.HasPrefix(a, "--json=") {
			if v, err := strconv.ParseBool(strings.TrimPrefix(a, "--json=")); err == nil && v {
				return true
			}
		}
	}
	return false
}

type envelope struct {
	SchemaVersion string           `json:"schemaVersion"`
	Command       string           `json:"command"`
	OK            bool             `json:"ok"`
	Data          any              `json:"data"`
	Warnings      []apperr.Warning `json:"warnings"`
	Error         *apperr.Error    `json:"error"`
}

type cmdResult struct {
	data     any
	warnings []apperr.Warning
	err      error
	text     string
	silent   bool
	exit     int
	hasExit  bool
}

func (r *runCtx) withExit(code int) cmdResult {
	return cmdResult{silent: true, exit: code, hasExit: true}
}

type runCtx struct {
	dep     *Deps
	g       globalOpts
	ctx     context.Context
	stdout  io.Writer
	stderr  io.Writer
	store   *store.Store
	svc     *core.Service
	command string

	pendingWarnings []apperr.Warning
}

func (r *runCtx) jsonMode() bool { return r.g.JSON || r.g.NDJSON }

func (r *runCtx) debugf(format string, args ...any) {
	if !r.g.Verbose {
		return
	}
	fmt.Fprintf(r.stderr, "debug: "+format+"\n", args...)
}

func (r *runCtx) openStore() (*store.Store, error) {
	if r.store != nil {
		return r.store, nil
	}
	dir, err := store.ConfigDir(r.g.ConfigDir)
	if err != nil {
		return nil, err
	}
	st, err := r.dep.OpenStore(dir)
	if err != nil {
		return nil, err
	}
	cwd, _ := os.Getwd()
	migrated, id, merr := st.MigrateLegacy(cwd)
	if merr != nil {
		r.pendingWarnings = append(r.pendingWarnings, apperr.Warning{
			Code:    "legacy_migration_failed",
			Message: "legacy config migration failed",
		})
		r.debugf("legacy migration failed: %v", merr)
	} else if migrated {
		r.debugf("migrated legacy config to account %s", id)
	}
	r.store = st
	svc := core.New(st)
	svc.NewAPI = r.dep.NewAPI
	svc.Now = r.dep.Now
	svc.ScanTokens = r.dep.Scan
	r.svc = svc
	return st, nil
}

func (r *runCtx) service() (*core.Service, error) {
	if _, err := r.openStore(); err != nil {
		return nil, err
	}
	return r.svc, nil
}

func (r *runCtx) confirm(prompt string, details map[string]any) error {
	if r.g.Yes {
		return nil
	}
	if !r.dep.IsTTY {
		e := apperr.New(apperr.CodeConfirmation, "confirmation required: pass --yes")
		e.Hint = "re-run with --yes"
		e.Details = details
		return e
	}
	fmt.Fprintf(r.stderr, "%s [y/N] ", prompt)
	if !confirmYes(readInputLine(r.dep.Stdin)) {
		return apperr.New(apperr.CodeConfirmation, "operation cancelled")
	}
	return nil
}

func confirmYes(answer string) bool {
	answer = strings.ToLower(strings.TrimSpace(answer))
	return answer == "y" || answer == "yes"
}

func readInputLine(r io.Reader) string {
	br := bufio.NewReader(r)
	line, _ := br.ReadString('\n')
	return strings.TrimSpace(line)
}

func writeJSON(w io.Writer, v any) error {
	enc := json.NewEncoder(w)
	enc.SetEscapeHTML(false)
	return enc.Encode(v)
}

func (r *runCtx) emitEvent(event string, fields map[string]any) {
	if !r.g.NDJSON {
		return
	}
	payload := make(map[string]any, len(fields)+2)
	payload["schemaVersion"] = "1"
	payload["event"] = event
	for k, v := range fields {
		payload[k] = v
	}
	_ = writeJSON(r.stdout, payload)
}

func exitCodeForCode(code apperr.Code) int {
	switch code {
	case apperr.CodeUsage:
		return 2
	case apperr.CodeInternal:
		return 1
	case apperr.CodeAuthRequired, apperr.CodeInvalidToken, apperr.CodeNoTikTokLink:
		return 3
	case apperr.CodeEligibilityDenied:
		return 4
	case apperr.CodeNetwork, apperr.CodeUpstream, apperr.CodeRateLimited:
		return 5
	case apperr.CodeAlreadyLive, apperr.CodeStateConflict:
		return 6
	case apperr.CodeNotFound:
		return 7
	case apperr.CodeConfirmation:
		return 8
	case apperr.CodeLoginPending:
		return 9
	case apperr.CodeTimeout:
		return 10
	case apperr.CodeUnsupported:
		return 11
	default:
		return 1
	}
}

func mapError(err error) (*apperr.Error, int) {
	if errors.Is(err, context.Canceled) {
		return &apperr.Error{Code: apperr.Code("interrupted"), Message: "interrupted"}, 130
	}
	if errors.Is(err, context.DeadlineExceeded) {
		return &apperr.Error{Code: apperr.CodeTimeout, Message: "operation timed out", Retryable: true}, 10
	}
	var ae *apperr.Error
	if errors.As(err, &ae) && ae != nil {
		if ae.Message == "" {
			ae = &apperr.Error{Code: ae.Code, Message: string(ae.Code), Hint: ae.Hint, Retryable: ae.Retryable, Details: ae.Details}
		}
		return ae, exitCodeForCode(ae.Code)
	}
	return &apperr.Error{Code: apperr.CodeInternal, Message: err.Error()}, 1
}

func (r *runCtx) finish(res cmdResult) int {
	warnings := make([]apperr.Warning, 0, len(r.pendingWarnings)+len(res.warnings))
	warnings = append(warnings, r.pendingWarnings...)
	warnings = append(warnings, res.warnings...)
	if res.err != nil {
		ae, code := mapError(res.err)
		if r.jsonMode() {
			_ = writeJSON(r.stdout, envelope{
				SchemaVersion: "1",
				Command:       r.command,
				OK:            false,
				Data:          nil,
				Warnings:      warnings,
				Error:         ae,
			})
		} else {
			fmt.Fprintf(r.stderr, "error: %s\n", ae.Message)
			if ae.Hint != "" {
				fmt.Fprintf(r.stderr, "hint: %s\n", ae.Hint)
			}
		}
		if res.hasExit {
			return res.exit
		}
		return code
	}
	if r.jsonMode() {
		_ = writeJSON(r.stdout, envelope{
			SchemaVersion: "1",
			Command:       r.command,
			OK:            true,
			Data:          res.data,
			Warnings:      warnings,
			Error:         nil,
		})
	} else {
		if !res.silent && res.text != "" {
			_, _ = io.WriteString(r.stdout, res.text)
		}
		if !r.g.Quiet {
			for _, w := range warnings {
				fmt.Fprintf(r.stderr, "warning: %s\n", w.Message)
			}
		}
	}
	if res.hasExit {
		return res.exit
	}
	return 0
}

// Run parses args and runs one CLI command, returning the process exit code.
func Run(args []string, dep *Deps) int {
	d := dep.withDefaults()
	g, remaining, parseErr := extractGlobals(args)
	if parseErr != nil {
		if hasJSONFlag(args) {
			g.JSON = true
		}
		r := &runCtx{dep: d, g: g, ctx: context.Background(), stdout: d.Stdout, stderr: d.Stderr}
		if len(remaining) > 0 {
			r.command = remaining[0]
		}
		return r.finish(cmdResult{err: parseErr})
	}

	r := &runCtx{dep: d, g: g, stdout: d.Stdout, stderr: d.Stderr}

	if g.Help {
		if r.jsonMode() {
			r.command = "help"
			return r.finish(r.cmdHelp(remaining))
		}
		if len(remaining) == 0 {
			_, _ = io.WriteString(r.stdout, globalHelpText)
			return 0
		}
		cmd := remaining[0]
		r.command = cmd
		if !isKnownTopCommand(cmd) {
			return r.finish(cmdResult{err: unknownCommandError(cmd)})
		}
		for n := len(remaining); n >= 1; n-- {
			if text, ok := helpTextForPath(remaining[:n]); ok {
				_, _ = io.WriteString(r.stdout, text)
				return 0
			}
		}
		return r.finish(cmdResult{err: unknownCommandError(strings.Join(remaining, " "))})
	}

	if g.Version {
		remaining = []string{"version"}
	}
	if len(remaining) == 0 {
		remaining = []string{"help"}
	}

	baseCtx := context.Background()
	if remaining[0] != "gui" {
		ctx, cancel := context.WithCancel(context.Background())
		baseCtx = ctx
		sigCh := make(chan os.Signal, 1)
		signal.Notify(sigCh, os.Interrupt, syscall.SIGTERM)
		done := make(chan struct{})
		finished := make(chan struct{})
		go func() {
			defer close(finished)
			select {
			case <-sigCh:
				// Restore the default disposition before cancelling so a
				// second SIGINT/SIGTERM terminates a blocked process.
				signal.Stop(sigCh)
				cancel()
			case <-done:
			}
		}()
		defer func() {
			signal.Stop(sigCh)
			close(done)
			cancel()
			<-finished
		}()
	}
	if g.Timeout > 0 {
		ctx, cancel := context.WithTimeout(baseCtx, g.Timeout)
		defer cancel()
		r.ctx = ctx
	} else {
		r.ctx = baseCtx
	}

	return r.finish(r.dispatch(remaining))
}

func (r *runCtx) dispatch(remaining []string) cmdResult {
	cmd := remaining[0]
	args := remaining[1:]
	switch cmd {
	case "version":
		r.command = "version"
		return r.cmdVersion(args)
	case "help":
		r.command = "help"
		return r.cmdHelp(args)
	case "schema":
		r.command = "schema"
		return r.cmdSchema(args)
	case "completion":
		r.command = "completion"
		return r.cmdCompletion(args)
	case "skill":
		r.command = "skill"
		return r.cmdSkill(args)
	case "doctor":
		r.command = "doctor"
		return r.cmdDoctor(args)
	case "auth":
		return r.dispatchAuth(args)
	case "accounts":
		return r.dispatchAccounts(args)
	case "categories":
		return r.dispatchCategories(args)
	case "stream":
		return r.dispatchStream(args)
	case "config":
		return r.dispatchConfig(args)
	case "update":
		return r.dispatchUpdate(args)
	case "gui":
		r.command = "gui"
		return r.cmdGUI(args)
	case "__auth-helper":
		r.command = "__auth-helper"
		return r.cmdAuthHelper(args)
	default:
		r.command = cmd
		return cmdResult{err: unknownCommandError(cmd)}
	}
}

func (r *runCtx) dispatchUpdate(args []string) cmdResult {
	if len(args) == 0 {
		r.command = "update"
		return cmdResult{err: usageErr("update requires a subcommand", "available: check")}
	}
	switch args[0] {
	case "check":
		r.command = "update.check"
		return r.cmdUpdateCheck(args[1:])
	default:
		r.command = "update." + args[0]
		e := usageErr("unknown update subcommand: "+args[0], "available: check")
		return cmdResult{err: e}
	}
}

func unknownCommandError(name string) *apperr.Error {
	e := apperr.New(apperr.CodeUsage, "unknown command: "+name)
	if match := nearestCommand(name, topCommands); match != "" {
		e.Hint = `did you mean "` + match + `"?`
	} else {
		e.Hint = "run sltk help to see available commands"
	}
	return e
}

var topCommands = []string{
	"version", "help", "schema", "completion", "skill", "doctor", "auth",
	"accounts", "categories", "stream", "config", "update", "gui",
}

func isKnownTopCommand(name string) bool {
	for _, c := range topCommands {
		if c == name {
			return true
		}
	}
	return false
}

func nearestCommand(input string, choices []string) string {
	best := ""
	bestDist := 1 << 30
	for _, c := range choices {
		d := editDistance(input, c)
		if d < bestDist {
			bestDist = d
			best = c
		}
	}
	if bestDist <= 3 {
		return best
	}
	return ""
}

func editDistance(a, b string) int {
	ar, br := []rune(a), []rune(b)
	prev := make([]int, len(br)+1)
	cur := make([]int, len(br)+1)
	for j := range prev {
		prev[j] = j
	}
	for i := 1; i <= len(ar); i++ {
		cur[0] = i
		for j := 1; j <= len(br); j++ {
			cost := 1
			if ar[i-1] == br[j-1] {
				cost = 0
			}
			v := prev[j] + 1
			if cur[j-1]+1 < v {
				v = cur[j-1] + 1
			}
			if prev[j-1]+cost < v {
				v = prev[j-1] + cost
			}
			cur[j] = v
		}
		prev, cur = cur, prev
	}
	return prev[len(br)]
}

func parseFlags(fs *flag.FlagSet, args []string) ([]string, error) {
	fs.SetOutput(io.Discard)
	var flagArgs, pos []string
	for i := 0; i < len(args); i++ {
		a := args[i]
		if a == "--" {
			pos = append(pos, args[i+1:]...)
			break
		}
		if len(a) > 1 && a[0] == '-' {
			lookup := strings.TrimLeft(a, "-")
			if eq := strings.IndexByte(lookup, '='); eq >= 0 {
				lookup = lookup[:eq]
			}
			f := fs.Lookup(lookup)
			if f == nil {
				flagArgs = append(flagArgs, a)
				continue
			}
			if strings.Contains(a, "=") {
				flagArgs = append(flagArgs, a)
				continue
			}
			if bf, ok := f.Value.(interface{ IsBoolFlag() bool }); ok && bf.IsBoolFlag() {
				flagArgs = append(flagArgs, a)
				continue
			}
			flagArgs = append(flagArgs, a)
			if i+1 < len(args) {
				i++
				flagArgs = append(flagArgs, args[i])
			}
			continue
		}
		pos = append(pos, a)
	}
	parseArgs := make([]string, 0, len(flagArgs)+1+len(pos))
	parseArgs = append(parseArgs, flagArgs...)
	parseArgs = append(parseArgs, "--")
	parseArgs = append(parseArgs, pos...)
	if err := fs.Parse(parseArgs); err != nil {
		if errors.Is(err, flag.ErrHelp) {
			return nil, nil
		}
		return nil, usageErr("invalid flag: "+err.Error(), "")
	}
	return pos, nil
}

func newFlagSet(name string) *flag.FlagSet {
	fs := flag.NewFlagSet(name, flag.ContinueOnError)
	fs.SetOutput(io.Discard)
	return fs
}

func flagWasSet(fs *flag.FlagSet, name string) bool {
	set := false
	fs.Visit(func(f *flag.Flag) {
		if f.Name == name {
			set = true
		}
	})
	return set
}

func writeSecureFile(path string, data []byte) error {
	dir := filepath.Dir(path)
	f, err := os.CreateTemp(dir, ".tmp-*")
	if err != nil {
		return err
	}
	tmp := f.Name()
	cleanup := func() {
		_ = f.Close()
		_ = os.Remove(tmp)
	}
	if err := f.Chmod(0o600); err != nil {
		cleanup()
		return err
	}
	if _, err := f.Write(data); err != nil {
		cleanup()
		return err
	}
	if err := f.Sync(); err != nil {
		cleanup()
		return err
	}
	if err := f.Close(); err != nil {
		_ = os.Remove(tmp)
		return err
	}
	if err := os.Rename(tmp, path); err != nil {
		_ = os.Remove(tmp)
		return err
	}
	return nil
}
