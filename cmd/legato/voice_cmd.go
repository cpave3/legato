package main

import (
	"context"
	"errors"
	"fmt"
	"io"
	"log"
	"os"
	"os/signal"
	"strings"
	"syscall"
	"time"

	"golang.org/x/term"

	"github.com/cpave3/legato/config"
	"github.com/cpave3/legato/internal/engine/crispasr"
	"github.com/cpave3/legato/internal/engine/store"
	"github.com/cpave3/legato/internal/service"
)

// runVoiceCmd runs legato voice setup, status or remove here, on the host:
// local transcription is files under the data folder, so it needs no
// running Legato. A Legato whose voice.backend is local starts the runtime
// once setup has put it there.
func runVoiceCmd(action string, args []string) int {
	command := "voice." + action
	parsed, parseErr := parseCommandArgs(args, commandFlagSpecs("voice", action))
	jsonMode := parsed.Present["json"]
	if parseErr == nil {
		parseErr = voiceCmdRefusal(action, parsed)
	}
	if parseErr != nil {
		return renderCommandError(command, parseErr, jsonMode)
	}
	// What the service logs, this command prints itself.
	log.SetOutput(io.Discard)
	cfg, db, cerr := voiceCmdConfig()
	if cerr != nil {
		return renderCommandError(command, cerr, jsonMode)
	}
	defer db.Close()
	lv := localVoiceFor(cfg, db)
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()

	switch action {
	case "status":
		st := lv.Status(ctx, cfg.Voice.Transcribes() && cfg.Voice.BackendName() == config.VoiceBackendLocal)
		return writeCommandSuccess(command, st, formatLocalVoiceStatus(cfg, st), jsonMode)
	case "remove":
		freed, err := lv.Remove(ctx)
		if err != nil {
			return renderCommandError(command, &commandError{Code: "remove_failed", Message: err.Error(), Exit: exitInternal}, jsonMode)
		}
		return writeCommandSuccess(command, map[string]int64{"freed_bytes": freed}, fmt.Sprintf("Removed local transcription, freeing %s.", humanBytes(freed)), jsonMode)
	}
	return runVoiceSetup(ctx, lv, cfg, parsed, jsonMode)
}

// voiceCmdRefusal refuses arguments, and a run inside an agent's sandbox.
func voiceCmdRefusal(action string, parsed parsedArgs) *commandError {
	if len(parsed.Positionals) != 0 {
		return usageError("unexpected_argument", "legato voice "+action+" takes no arguments")
	}
	if sandboxed() {
		return &commandError{Code: "host_only", Message: "legato voice runs on the host only, not in an agent's sandbox", Exit: exitForbidden}
	}
	return nil
}

// voiceCmdConfig is the effective configuration and the open database.
func voiceCmdConfig() (*config.Config, *store.Store, *commandError) {
	cfg, err := config.Load()
	if err != nil {
		return nil, nil, &commandError{Code: "config_failed", Message: err.Error(), Exit: exitEnvironment}
	}
	db, err := openStore(cfg)
	if err != nil {
		return nil, nil, &commandError{Code: "database_failed", Message: err.Error(), Exit: exitEnvironment}
	}
	if effective, err := settingsFor(db).Effective(context.Background()); err == nil && effective != nil {
		cfg = effective
	}
	return cfg, db, nil
}

// runVoiceSetup downloads and checks what the flags and settings name,
// showing progress on stderr unless --json.
func runVoiceSetup(ctx context.Context, lv *service.LocalVoice, cfg *config.Config, parsed parsedArgs, jsonMode bool) int {
	const command = "voice.setup"
	choice := service.LocalVoiceChoice{Model: parsed.Values["model"], Quant: parsed.Values["quant"], Accelerator: parsed.Values["accelerator"]}
	var out io.Writer = os.Stderr
	if jsonMode {
		out = io.Discard
	}
	started := time.Now()
	show := setupPrinter(out)
	plan, err := lv.Setup(ctx, choice, show)
	show(service.LocalVoiceSetup{})
	if err != nil {
		return renderCommandError(command, setupError(err), jsonMode)
	}
	return writeCommandSuccess(command, plan, setupDoneText(cfg, plan, time.Since(started)), jsonMode)
}

// setupError is a failed setup as the CLI reports it.
func setupError(err error) *commandError {
	switch {
	case errors.Is(err, service.ErrLocalVoiceSettingUp):
		return &commandError{Code: "setup_running", Message: err.Error(), Exit: exitInternal}
	case errors.Is(err, service.ErrLocalVoiceChoice):
		return &commandError{Code: "invalid_choice", Message: err.Error(), Exit: exitUsage}
	case errors.Is(err, crispasr.ErrHashMismatch):
		return &commandError{Code: "hash_mismatch", Message: err.Error(), Exit: exitDependency}
	}
	return &commandError{Code: "setup_failed", Message: err.Error(), Exit: exitDependency}
}

// setupDoneText says what was set up and what is left to do.
func setupDoneText(cfg *config.Config, plan service.LocalVoicePlan, took time.Duration) string {
	text := fmt.Sprintf("Set up %s (%s) on %s in %s.", plan.Model, plan.Quant, plan.Accelerator, took.Round(time.Second))
	if cfg.Voice.BackendName() != config.VoiceBackendLocal || !cfg.Voice.Enabled {
		text += "\nTo dictate with it, turn on Settings › Input and terminal › Dictation and set Transcription to local (voice.enabled: true, voice.backend: local), then restart Legato."
	} else {
		text += "\nA running Legato starts it within seconds; a new one at start."
	}
	if differs(cfg.Voice.Local, plan) {
		text += fmt.Sprintf("\nThe settings name another model or accelerator: set voice.local.model to %s and voice.local.accelerator to %s, or leave them empty to run what was set up.", plan.Model, plan.Requested)
	}
	return text
}

// differs reports whether the settings name something other than what
// was set up, so the runtime would look for files that are not there.
func differs(local config.VoiceLocalConfig, plan service.LocalVoicePlan) bool {
	if m := strings.TrimSpace(local.Model); m != "" && m != plan.Model {
		return true
	}
	if q := strings.TrimSpace(local.Quant); q != "" && q != plan.Quant {
		return true
	}
	a := strings.TrimSpace(local.Accelerator)
	return a != "" && a != plan.Requested && a != plan.Accelerator
}

// setupPrinter shows a setup's progress: one line redrawn on a terminal,
// a line a step and every 10% elsewhere. An empty setup ends the line.
func setupPrinter(out io.Writer) func(service.LocalVoiceSetup) {
	f, ok := out.(*os.File)
	tty := ok && term.IsTerminal(int(f.Fd()))
	step, lastPercent, drawn := "", -1, false
	var lastDraw time.Time
	return func(s service.LocalVoiceSetup) {
		if s.Step == "" && s.Files == nil {
			if drawn && tty {
				fmt.Fprintln(out)
			}
			return
		}
		done, total := s.Bytes()
		percent := 0
		if total > 0 {
			percent = int(done * 100 / total)
		}
		line := fmt.Sprintf("%s: %s of %s (%d%%)", s.Step, humanBytes(done), humanBytes(total), percent)
		switch {
		case tty:
			if s.Step == step && time.Since(lastDraw) < 100*time.Millisecond && percent != 100 {
				return
			}
			fmt.Fprintf(out, "\r\033[K%s", line)
			lastDraw, drawn = time.Now(), true
		case s.Step != step || percent/10 != lastPercent/10:
			fmt.Fprintln(out, line)
		}
		step, lastPercent = s.Step, percent
	}
}

func formatLocalVoiceStatus(cfg *config.Config, st service.LocalVoiceStatus) string {
	var b strings.Builder
	fmt.Fprintf(&b, "Transcription: %s", cfg.Voice.BackendName())
	if !cfg.Voice.Enabled {
		b.WriteString(" (dictation is off)")
	}
	b.WriteString("\n")
	if st.Plan != nil {
		if st.Ready {
			fmt.Fprintf(&b, "Local: %s (%s) on %s, set up\n", st.Plan.Model, st.Plan.Quant, st.Plan.Accelerator)
		} else {
			fmt.Fprintf(&b, "Local: %s (%s) on %s, not set up; %s to download\n", st.Plan.Model, st.Plan.Quant, st.Plan.Accelerator, humanBytes(st.Plan.Download))
		}
	} else if st.Error != "" {
		fmt.Fprintf(&b, "Local: %s\n", st.Error)
	}
	fmt.Fprintf(&b, "On disk: %s\n", humanBytes(st.Disk))
	runtime := st.Info.State
	if st.Info.Fallback {
		runtime += " on the CPU (fallback)"
	}
	fmt.Fprintf(&b, "Runtime: %s", runtime)
	if st.Info.Detail != "" {
		fmt.Fprintf(&b, ": %s", st.Info.Detail)
	}
	return b.String()
}

func humanBytes(n int64) string {
	switch {
	case n >= 1<<30:
		return fmt.Sprintf("%.2f GB", float64(n)/(1<<30))
	case n >= 1<<20:
		return fmt.Sprintf("%.0f MB", float64(n)/(1<<20))
	case n >= 1<<10:
		return fmt.Sprintf("%.0f KB", float64(n)/(1<<10))
	}
	return fmt.Sprintf("%d B", n)
}
