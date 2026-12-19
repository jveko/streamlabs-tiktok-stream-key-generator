package cli

import (
	"fmt"
	"strings"

	"github.com/jveko/streamlabs-tiktok-stream-key-generator/internal/apperr"
	"github.com/jveko/streamlabs-tiktok-stream-key-generator/internal/core"
)

type streamStatusStream struct {
	StreamID     string `json:"streamId"`
	RTMPURL      string `json:"rtmpUrl"`
	Title        string `json:"title,omitempty"`
	Category     string `json:"category,omitempty"`
	CategoryID   string `json:"categoryId,omitempty"`
	AudienceType string `json:"audienceType,omitempty"`
	StartedAt    string `json:"startedAt"`
	StreamKey    string `json:"streamKey,omitempty"`
}

type streamStatusData struct {
	AccountID         string              `json:"accountId"`
	Username          string              `json:"username"`
	Live              bool                `json:"live"`
	Stream            *streamStatusStream `json:"stream"`
	CanBeLive         *bool               `json:"canBeLive"`
	ApplicationStatus string              `json:"applicationStatus"`
}

type startCategory struct {
	ID   string `json:"id"`
	Name string `json:"name"`
}

type dryRunData struct {
	DryRun       bool          `json:"dryRun"`
	AccountID    string        `json:"accountId"`
	Username     string        `json:"username"`
	Title        string        `json:"title"`
	Category     startCategory `json:"category"`
	AudienceType string        `json:"audienceType"`
	Mature       bool          `json:"mature"`
	AlreadyLive  bool          `json:"alreadyLive"`
	Endpoint     string        `json:"endpoint"`
}

type streamStartData struct {
	AccountID     string        `json:"accountId"`
	Username      string        `json:"username"`
	Live          bool          `json:"live"`
	AlreadyLive   bool          `json:"alreadyLive"`
	StreamID      string        `json:"streamId"`
	RTMPURL       string        `json:"rtmpUrl"`
	StreamKey     string        `json:"streamKey,omitempty"`
	StreamKeyFile string        `json:"streamKeyFile,omitempty"`
	Title         string        `json:"title"`
	Category      startCategory `json:"category"`
	AudienceType  string        `json:"audienceType"`
	Mature        bool          `json:"mature"`
	StartedAt     string        `json:"startedAt"`
}

const startEndpoint = "/api/v5/slobs/tiktok/stream/start"

func (r *runCtx) dispatchStream(args []string) cmdResult {
	if len(args) == 0 {
		r.command = "stream"
		return cmdResult{err: usageErr("stream requires a subcommand", "available: status, start, stop")}
	}
	switch args[0] {
	case "status":
		r.command = "stream.status"
		return r.cmdStreamStatus(args[1:])
	case "start":
		r.command = "stream.start"
		return r.cmdStreamStart(args[1:])
	case "stop":
		r.command = "stream.stop"
		return r.cmdStreamStop(args[1:])
	default:
		r.command = "stream." + args[0]
		return cmdResult{err: usageErr("unknown stream subcommand: "+args[0], "available: status, start, stop")}
	}
}

func (r *runCtx) cmdStreamStatus(args []string) cmdResult {
	fs := newFlagSet("stream status")
	showKey := fs.Bool("show-key", false, "include stream key")
	pos, err := parseFlags(fs, args)
	if err != nil {
		return cmdResult{err: err}
	}
	if len(pos) > 0 {
		return cmdResult{err: usageErr("stream status takes no positional arguments", "")}
	}
	svc, err := r.service()
	if err != nil {
		return cmdResult{err: err}
	}
	acct, err := svc.ResolveAccount(r.g.Account)
	if err != nil {
		return cmdResult{err: err}
	}
	data := streamStatusData{
		AccountID:         acct.ID,
		Username:          acct.Identity.Username,
		Live:              acct.Live != nil,
		CanBeLive:         acct.Eligibility.CanBeLive,
		ApplicationStatus: acct.Eligibility.ApplicationStatus,
	}
	if acct.Live != nil {
		live := acct.Live
		data.Stream = &streamStatusStream{
			StreamID:     live.StreamID,
			RTMPURL:      live.RTMP,
			Title:        live.Title,
			Category:     live.Category,
			CategoryID:   live.CategoryID,
			AudienceType: live.AudienceType,
			StartedAt:    live.StartedAt,
		}
		if *showKey {
			data.Stream.StreamKey = live.Key
		}
	}
	var b strings.Builder
	fmt.Fprintf(&b, "account: %s\n", data.AccountID)
	if data.Username != "" {
		fmt.Fprintf(&b, "username: %s\n", data.Username)
	}
	fmt.Fprintf(&b, "live: %t\n", data.Live)
	if data.CanBeLive != nil {
		fmt.Fprintf(&b, "canBeLive: %t\n", *data.CanBeLive)
	}
	if data.ApplicationStatus != "" {
		fmt.Fprintf(&b, "applicationStatus: %s\n", data.ApplicationStatus)
	}
	if data.Stream != nil {
		fmt.Fprintf(&b, "streamId: %s\n", data.Stream.StreamID)
		fmt.Fprintf(&b, "rtmpUrl: %s\n", data.Stream.RTMPURL)
		if data.Stream.Title != "" {
			fmt.Fprintf(&b, "title: %s\n", data.Stream.Title)
		}
		if data.Stream.Category != "" {
			fmt.Fprintf(&b, "category: %s\n", data.Stream.Category)
		}
		if data.Stream.AudienceType != "" {
			fmt.Fprintf(&b, "audienceType: %s\n", data.Stream.AudienceType)
		}
		if data.Stream.StartedAt != "" {
			fmt.Fprintf(&b, "startedAt: %s\n", data.Stream.StartedAt)
		}
		if *showKey && data.Stream.StreamKey != "" {
			fmt.Fprintf(&b, "streamKey: %s\n", data.Stream.StreamKey)
		}
	}
	return cmdResult{data: data, text: b.String()}
}

func previewDetails(plan *core.StartPlan) map[string]any {
	return map[string]any{
		"accountId":    plan.AccountID,
		"username":     plan.Username,
		"title":        plan.Title,
		"category":     map[string]any{"id": plan.CategoryID, "name": plan.CategoryName},
		"categoryId":   plan.CategoryID,
		"categoryName": plan.CategoryName,
		"audienceType": plan.AudienceType,
		"mature":       plan.Mature,
		"alreadyLive":  plan.AlreadyLive,
		"endpoint":     startEndpoint,
	}
}

func previewText(plan *core.StartPlan) string {
	var b strings.Builder
	fmt.Fprintf(&b, "account: %s", plan.AccountID)
	if plan.Username != "" {
		fmt.Fprintf(&b, " (%s)", plan.Username)
	}
	b.WriteString("\n")
	fmt.Fprintf(&b, "title: %s\n", plan.Title)
	fmt.Fprintf(&b, "category: %s (%s)\n", plan.CategoryName, plan.CategoryID)
	fmt.Fprintf(&b, "audienceType: %s (mature=%t)\n", plan.AudienceType, plan.Mature)
	fmt.Fprintf(&b, "alreadyLive: %t\n", plan.AlreadyLive)
	fmt.Fprintf(&b, "endpoint: %s\n", startEndpoint)
	return b.String()
}

func (r *runCtx) cmdStreamStart(args []string) cmdResult {
	fs := newFlagSet("stream start")
	title := fs.String("title", "", "stream title")
	category := fs.String("category", "", "category name")
	categoryID := fs.String("category-id", "", "category id")
	mature := fs.Bool("mature", false, "enable mature content")
	force := fs.Bool("force", false, "restart even if live")
	keyFile := fs.String("key-file", "", "write the stream key to a 0600 file")
	redact := fs.Bool("redact", false, "omit the stream key from output")
	pos, err := parseFlags(fs, args)
	if err != nil {
		return cmdResult{err: err}
	}
	if len(pos) > 0 {
		return cmdResult{err: usageErr("stream start takes no positional arguments", "use flags like --title and --category")}
	}
	svc, err := r.service()
	if err != nil {
		return cmdResult{err: err}
	}
	acct, err := svc.ResolveAccount(r.g.Account)
	if err != nil {
		return cmdResult{err: err}
	}
	req := core.StartRequest{
		Title:      strings.TrimSpace(*title),
		Category:   strings.TrimSpace(*category),
		CategoryID: strings.TrimSpace(*categoryID),
		Mature:     *mature,
		MatureSet:  flagWasSet(fs, "mature"),
		Force:      *force,
	}

	if r.g.DryRun {
		plan, err := svc.PreviewStart(r.ctx, acct.ID, req)
		if err != nil {
			return cmdResult{err: err}
		}
		data := dryRunData{
			DryRun:       true,
			AccountID:    plan.AccountID,
			Username:     plan.Username,
			Title:        plan.Title,
			Category:     startCategory{ID: plan.CategoryID, Name: plan.CategoryName},
			AudienceType: plan.AudienceType,
			Mature:       plan.Mature,
			AlreadyLive:  plan.AlreadyLive,
			Endpoint:     startEndpoint,
		}
		return cmdResult{data: data, text: "dry run\n" + previewText(plan)}
	}

	var warnings []apperr.Warning
	if !r.g.Yes {
		plan, err := svc.PreviewStart(r.ctx, acct.ID, req)
		if err != nil {
			return cmdResult{err: err}
		}
		details := previewDetails(plan)
		if !r.dep.IsTTY {
			e := apperr.New(apperr.CodeConfirmation, "confirmation required: pass --yes to start a live stream")
			e.Hint = "re-run with --yes, or preview with --dry-run"
			e.Details = details
			return cmdResult{err: e}
		}
		_, _ = fmt.Fprint(r.stderr, previewText(plan))
		_, _ = fmt.Fprint(r.stderr, "Start live? [y/N] ")
		if !confirmYes(readInputLine(r.dep.Stdin)) {
			e := apperr.New(apperr.CodeConfirmation, "confirmation required: pass --yes to start a live stream")
			e.Hint = "re-run with --yes, or preview with --dry-run"
			e.Details = details
			return cmdResult{err: e}
		}
	}

	outcome, err := svc.StartStream(r.ctx, acct.ID, req)
	if err != nil {
		return cmdResult{err: err}
	}
	warnings = outcome.Warnings
	if warnings == nil {
		warnings = []apperr.Warning{}
	}

	data := streamStartData{
		AccountID:    outcome.Account.ID,
		Username:     firstNonEmptyString(outcome.Plan.Username, outcome.Account.Identity.Username),
		Live:         true,
		AlreadyLive:  outcome.AlreadyLive,
		Title:        outcome.Plan.Title,
		Category:     startCategory{ID: outcome.Plan.CategoryID, Name: outcome.Plan.CategoryName},
		AudienceType: outcome.Plan.AudienceType,
		Mature:       outcome.Plan.Mature,
	}
	key := ""
	if live := outcome.Account.Live; live != nil {
		data.StreamID = live.StreamID
		data.RTMPURL = live.RTMP
		data.StartedAt = live.StartedAt
		if live.Title != "" {
			data.Title = live.Title
		}
		if live.CategoryID != "" || live.Category != "" {
			data.Category = startCategory{ID: live.CategoryID, Name: live.Category}
		}
		if live.AudienceType != "" {
			data.AudienceType = live.AudienceType
			data.Mature = live.AudienceType == "1"
		}
		key = live.Key
	}

	switch {
	case strings.TrimSpace(*keyFile) != "":
		if err := writeSecureFile(*keyFile, []byte(key)); err != nil {
			e := apperr.New(apperr.CodeInternal, "stream is live but the stream key file could not be written")
			e.Hint = "the stream is already live; recover the key with `sltk stream status --show-key --account " +
				outcome.Account.ID + "` and check that the key-file directory is writable"
			return cmdResult{err: e}
		}
		data.StreamKeyFile = *keyFile
		data.StreamKey = ""
	case *redact:
		data.StreamKey = ""
	default:
		data.StreamKey = key
	}

	text := streamStartText(data, r.g.Quiet, *redact)
	return cmdResult{data: data, warnings: warnings, text: text}
}

func streamStartText(data streamStartData, quiet, redact bool) string {
	if quiet {
		if data.StreamKeyFile != "" {
			return data.StreamKeyFile + "\n"
		}
		if !redact && data.StreamKey != "" {
			return data.StreamKey + "\n"
		}
		return ""
	}
	var b strings.Builder
	if data.AlreadyLive {
		fmt.Fprintf(&b, "already live: %s\n", data.StreamID)
	} else {
		fmt.Fprintf(&b, "live: %s\n", data.StreamID)
	}
	fmt.Fprintf(&b, "account: %s\n", data.AccountID)
	fmt.Fprintf(&b, "rtmpUrl: %s\n", data.RTMPURL)
	if data.StreamKeyFile != "" {
		fmt.Fprintf(&b, "streamKeyFile: %s\n", data.StreamKeyFile)
	} else if !redact && data.StreamKey != "" {
		fmt.Fprintf(&b, "streamKey: %s\n", data.StreamKey)
	}
	fmt.Fprintf(&b, "title: %s\n", data.Title)
	fmt.Fprintf(&b, "category: %s (%s)\n", data.Category.Name, data.Category.ID)
	fmt.Fprintf(&b, "audienceType: %s\n", data.AudienceType)
	fmt.Fprintf(&b, "startedAt: %s\n", data.StartedAt)
	return b.String()
}

func firstNonEmptyString(values ...string) string {
	for _, v := range values {
		if v != "" {
			return v
		}
	}
	return ""
}

func (r *runCtx) cmdStreamStop(args []string) cmdResult {
	fs := newFlagSet("stream stop")
	id := fs.String("id", "", "stream id")
	allStale := fs.Bool("all-stale", false, "stop all accounts with live state")
	pos, err := parseFlags(fs, args)
	if err != nil {
		return cmdResult{err: err}
	}
	if len(pos) > 0 {
		return cmdResult{err: usageErr("stream stop takes no positional arguments", "")}
	}
	if *allStale && strings.TrimSpace(*id) != "" {
		return cmdResult{err: usageErr("stream stop accepts --id or --all-stale, not both", "")}
	}
	svc, err := r.service()
	if err != nil {
		return cmdResult{err: err}
	}
	if *allStale {
		outcomes, err := svc.StopAllStale(r.ctx)
		if err != nil {
			ae, _ := mapError(err)
			copied := *ae
			copied.Details = map[string]any{"results": outcomes}
			return cmdResult{err: &copied}
		}
		var b strings.Builder
		for _, out := range outcomes {
			fmt.Fprintf(&b, "stopped %s (%s)\n", out.StreamID, out.AccountID)
		}
		if len(outcomes) == 0 {
			b.WriteString("no stale streams\n")
		}
		return cmdResult{
			data: map[string]any{"results": outcomes},
			text: b.String(),
		}
	}
	acct, err := svc.ResolveAccount(r.g.Account)
	if err != nil {
		return cmdResult{err: err}
	}
	out, err := svc.StopStream(r.ctx, acct.ID, strings.TrimSpace(*id))
	if err != nil {
		return cmdResult{err: err}
	}
	text := "stream stopped"
	if out.Changed {
		text += " " + out.StreamID
	} else {
		text = "already stopped"
	}
	return cmdResult{data: out, text: text + "\n"}
}
