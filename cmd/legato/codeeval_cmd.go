package main

import (
	"context"
	"errors"
	"fmt"
	"path/filepath"
	"strings"
	"time"

	"github.com/cpave3/legato/config"
	"github.com/cpave3/legato/internal/engine/codeevalrelease"
	"github.com/cpave3/legato/internal/engine/ipc"
	"github.com/cpave3/legato/internal/service"
)

// cliCodeEval is the CodeEval keeper legato codeeval acts on, with what
// closes it; tests replace it.
var cliCodeEval = func() (*service.CodeEvalService, func(), error) {
	cfg, err := config.Load()
	if err != nil {
		return nil, nil, err
	}
	db, err := openStore(cfg)
	if err != nil {
		return nil, nil, err
	}
	return newCodeEvalService(cfg, db, nil), func() { db.Close() }, nil
}

// runCodeEvalCmd runs legato codeeval here, on the host: CodeEval's state
// is files in its shared folder, under a lock, so no running Legato is
// needed. Running Legatos are then told to look again.
func runCodeEvalCmd(action string, args []string) int {
	command := "codeeval." + action
	parsed, parseErr := parseCommandArgs(args, commandFlagSpecs("codeeval", action))
	jsonMode := parsed.Present["json"]
	if parseErr != nil {
		return renderCommandError(command, parseErr, jsonMode)
	}
	if sandboxed() {
		return renderCommandError(command, &commandError{Code: "host_only", Message: "legato codeeval runs on the host only, not in an agent's sandbox", Exit: exitForbidden}, jsonMode)
	}
	want := 0
	if action == "pin" {
		want = 1
	}
	if len(parsed.Positionals) != want {
		usage := "usage: legato codeeval " + action
		if want == 1 {
			usage += " <path>"
		}
		return renderCommandError(command, usageError("usage", usage), jsonMode)
	}
	if v := parsed.Values["version"]; v != "" {
		if _, err := codeevalrelease.VersionOf(v); err != nil {
			return renderCommandError(command, usageError("usage", err.Error()), jsonMode)
		}
	}
	codeeval, closeIt, err := cliCodeEval()
	if err != nil {
		return renderCommandError(command, &commandError{Code: "config_failed", Message: err.Error(), Exit: exitEnvironment}, jsonMode)
	}
	defer closeIt()
	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Minute)
	defer cancel()

	if action == "status" {
		st, checkErr := codeeval.Check(ctx)
		if checkErr != nil && st.CheckError == "" {
			st.CheckError = checkErr.Error()
		}
		return writeCommandSuccess(command, st, formatCodeEval(st), jsonMode)
	}
	err = runCodeEvalAction(ctx, codeeval, action, parsed)
	ipc.Broadcast(ipc.Message{Type: ipcCodeEvalChanged})
	if err != nil {
		return renderCommandError(command, codeEvalCommandError(err), jsonMode)
	}
	st := codeeval.Status(ctx)
	return writeCommandSuccess(command, st, formatCodeEval(st), jsonMode)
}

// runCodeEvalAction runs one of the commands that change CodeEval.
func runCodeEvalAction(ctx context.Context, codeeval *service.CodeEvalService, action string, parsed parsedArgs) error {
	switch action {
	case "install":
		return codeeval.Install(ctx, parsed.Values["version"])
	case "update":
		return codeeval.Update(ctx)
	case "manage":
		return codeeval.Manage(ctx)
	case "rollback":
		return codeeval.Rollback(ctx)
	case "unpin":
		return codeeval.Unpin(ctx)
	}
	path, err := filepath.Abs(parsed.Positionals[0])
	if err != nil {
		return err
	}
	return codeeval.Pin(ctx, path)
}

// codeEvalErrorCodes are the codes and exits of the refusals legato
// codeeval names; anything else is failed, exit 1.
var codeEvalErrorCodes = []struct {
	err  error
	code string
	exit int
}{
	{service.ErrCodeEvalManual, "manual_install", exitForbidden},
	{service.ErrCodeEvalPinned, "pinned", exitForbidden},
	{service.ErrCodeEvalNotPinned, "not_pinned", exitForbidden},
	{service.ErrCodeEvalNotManaged, "not_managed", exitForbidden},
	{service.ErrNoUpdate, "no_update", exitForbidden},
	{service.ErrNoLastGood, "no_previous", exitForbidden},
	{codeevalrelease.ErrUnsupportedPlatform, "unsupported_platform", exitForbidden},
	{codeevalrelease.ErrChecksumMismatch, "checksum_mismatch", exitInternal},
	{codeevalrelease.ErrNoRelease, "not_found", exitNotFound},
}

func codeEvalCommandError(err error) *commandError {
	for _, known := range codeEvalErrorCodes {
		if errors.Is(err, known.err) {
			return &commandError{Code: known.code, Message: err.Error(), Exit: known.exit}
		}
	}
	return &commandError{Code: "failed", Message: err.Error(), Exit: exitInternal}
}

// formatCodeEval is where CodeEval stands, for a person.
func formatCodeEval(st service.CodeEvalStatus) string {
	var b strings.Builder
	b.WriteString(codeEvalHeadline(st))
	b.WriteString(codeEvalUpdatesLine(st))
	if st.Previous != "" {
		inUse := map[bool]string{true: " (in use)", false: ""}[st.State == service.CodeEvalManaged && st.Version == st.Previous]
		fmt.Fprintf(&b, "previous: %s%s\n", st.Previous, inUse)
	}
	if st.Held != "" {
		fmt.Fprintf(&b, "held back: %s (rolled back from)\n", st.Held)
	}
	for _, p := range st.Parts {
		b.WriteString(codeEvalPartLine(p))
	}
	if st.CheckError != "" {
		fmt.Fprintf(&b, "last check failed: %s\n", st.CheckError)
	}
	if st.Error != "" {
		fmt.Fprintf(&b, "installing %s failed: %s\n", st.ErrorVersion, st.Error)
	}
	return b.String()
}

// codeEvalHeadline says whose CodeEval this is.
func codeEvalHeadline(st service.CodeEvalStatus) string {
	switch st.State {
	case service.CodeEvalManaged:
		return fmt.Sprintf("CodeEval %s, kept by Legato (%s)\n", st.Version, st.Path)
	case service.CodeEvalPinned:
		return fmt.Sprintf("CodeEval pinned to your own build at %s; updates leave it alone until legato codeeval unpin\n", st.Pinned)
	case service.CodeEvalManual:
		return "CodeEval is installed by hand, so Legato leaves it alone:\n  " + strings.Join(st.Manual, "\n  ") +
			"\nRun legato codeeval manage to let Legato manage it.\n"
	case service.CodeEvalUnsupported:
		return fmt.Sprintf("CodeEval publishes no build for %s: install it by hand\n", st.Platform)
	}
	return "CodeEval is not installed; legato codeeval install installs the latest release\n"
}

func codeEvalUpdatesLine(st service.CodeEvalStatus) string {
	line := "updates: " + st.Mode
	if st.Latest != "" {
		line += ", latest " + st.Latest
	}
	if st.Available {
		line += " (available)"
	}
	if !st.CheckedAt.IsZero() {
		line += ", checked " + st.CheckedAt.Local().Format("2006-01-02 15:04")
	}
	return line + "\n"
}

func codeEvalPartLine(p service.CodeEvalPart) string {
	line := fmt.Sprintf("%-6s %s %s", p.Name, p.State, p.Path)
	if p.Leads != "" {
		line += " → " + p.Leads
	}
	return strings.TrimRight(line, " ") + "\n"
}
