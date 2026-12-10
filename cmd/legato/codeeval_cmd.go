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
	codeeval, closeIt, err := cliCodeEval()
	if err != nil {
		return renderCommandError(command, &commandError{Code: "config_failed", Message: err.Error(), Exit: exitEnvironment}, jsonMode)
	}
	defer closeIt()
	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Minute)
	defer cancel()

	switch action {
	case "status":
		st, checkErr := codeeval.Check(ctx)
		if checkErr != nil && st.CheckError == "" {
			st.CheckError = checkErr.Error()
		}
		return writeCommandSuccess(command, st, formatCodeEval(st), jsonMode)
	case "install":
		err = codeeval.Install(ctx, parsed.Values["version"])
	case "update":
		err = codeeval.Update(ctx)
	case "manage":
		err = codeeval.Manage(ctx)
	case "rollback":
		err = codeeval.Rollback(ctx)
	case "pin":
		path, absErr := filepath.Abs(parsed.Positionals[0])
		if absErr != nil {
			err = absErr
		} else {
			err = codeeval.Pin(ctx, path)
		}
	case "unpin":
		err = codeeval.Unpin(ctx)
	}
	ipc.Broadcast(ipc.Message{Type: ipcToolsChanged})
	if err != nil {
		code, exit := "failed", exitInternal
		switch {
		case errors.Is(err, service.ErrCodeEvalManual):
			code, exit = "manual_install", exitForbidden
		case errors.Is(err, service.ErrCodeEvalPinned):
			code, exit = "pinned", exitForbidden
		case errors.Is(err, service.ErrCodeEvalNotPinned):
			code, exit = "not_pinned", exitForbidden
		case errors.Is(err, service.ErrCodeEvalNotManaged):
			code, exit = "not_managed", exitForbidden
		case errors.Is(err, service.ErrNoUpdate):
			code, exit = "no_update", exitForbidden
		case errors.Is(err, service.ErrNoLastGood):
			code, exit = "no_previous", exitForbidden
		case errors.Is(err, codeevalrelease.ErrUnsupportedPlatform):
			code, exit = "unsupported_platform", exitForbidden
		case errors.Is(err, codeevalrelease.ErrChecksumMismatch):
			code = "checksum_mismatch"
		case errors.Is(err, codeevalrelease.ErrNoRelease):
			code, exit = "not_found", exitNotFound
		}
		return renderCommandError(command, &commandError{Code: code, Message: err.Error(), Exit: exit}, jsonMode)
	}
	st := codeeval.Status(ctx)
	return writeCommandSuccess(command, st, formatCodeEval(st), jsonMode)
}

// formatCodeEval is where CodeEval stands, for a person.
func formatCodeEval(st service.CodeEvalStatus) string {
	var b strings.Builder
	switch st.State {
	case service.CodeEvalManaged:
		fmt.Fprintf(&b, "CodeEval %s, kept by Legato (%s)\n", st.Version, st.Path)
	case service.CodeEvalPinned:
		fmt.Fprintf(&b, "CodeEval pinned to your own build at %s; updates leave it alone until legato codeeval unpin\n", st.Pinned)
	case service.CodeEvalManual:
		fmt.Fprintf(&b, "CodeEval is installed by hand, so Legato leaves it alone:\n")
		for _, m := range st.Manual {
			fmt.Fprintf(&b, "  %s\n", m)
		}
		b.WriteString("Run legato codeeval manage to let Legato manage it.\n")
	case service.CodeEvalUnsupported:
		fmt.Fprintf(&b, "CodeEval publishes no build for %s: install it by hand\n", st.Platform)
	default:
		b.WriteString("CodeEval is not installed; legato codeeval install installs the latest release\n")
	}
	fmt.Fprintf(&b, "updates: %s", st.Mode)
	if st.Latest != "" {
		fmt.Fprintf(&b, ", latest %s", st.Latest)
		if st.Available {
			b.WriteString(" (available)")
		}
	}
	if !st.CheckedAt.IsZero() {
		fmt.Fprintf(&b, ", checked %s", st.CheckedAt.Local().Format("2006-01-02 15:04"))
	}
	b.WriteString("\n")
	if st.Previous != "" {
		fmt.Fprintf(&b, "previous: %s", st.Previous)
		if !st.CanRollback {
			b.WriteString(" (in use)")
		}
		b.WriteString("\n")
	}
	if st.Held != "" {
		fmt.Fprintf(&b, "held back: %s (rolled back from)\n", st.Held)
	}
	for _, p := range st.Parts {
		line := fmt.Sprintf("%-6s %s", p.Name, p.State)
		if p.Path != "" {
			line += " " + p.Path
		}
		if p.Leads != "" {
			line += " → " + p.Leads
		}
		fmt.Fprintf(&b, "%s\n", line)
	}
	if st.CheckError != "" {
		fmt.Fprintf(&b, "last check failed: %s\n", st.CheckError)
	}
	if st.Error != "" {
		fmt.Fprintf(&b, "installing %s failed: %s\n", st.ErrorVersion, st.Error)
	}
	return b.String()
}
