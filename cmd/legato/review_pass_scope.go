package main

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"syscall"

	"github.com/cpave3/legato/config"
	"github.com/cpave3/legato/internal/engine/sandbox"
	"github.com/cpave3/legato/internal/engine/events"
	"github.com/cpave3/legato/internal/engine/store"
	"github.com/cpave3/legato/internal/service"
)

// `legato review-pass scope <loop|owner/name#N>` (LEG-1078): the review
// scope preview. It runs the deterministic review stages a pass starts
// with, through the review engine's own functions, and prints the pass's
// manifest and its reviewer's prompt. It starts no reviewer and writes
// nothing to the store. On the host only: it opens the store and reads
// GitHub as the reviewer App, as legato review-pass list opens the store.

// reviewScopePreviewer is what the command previews through:
// service.ReviewPassService; tests replace it.
type reviewScopePreviewer interface {
	PreviewLoop(ctx context.Context, loopID, preset string) (*service.ReviewScopePreview, error)
	PreviewPR(ctx context.Context, repo string, number int, scope, preset string) (*service.ReviewScopePreview, error)
}

// newReviewScopePreviewer builds a review engine on the command's store
// that never ticks, with this Legato's reviewer App, checkout reader,
// repository cache and both callers, as legato serve wires them.
var newReviewScopePreviewer = func(cfg *config.Config, db *store.Store) (reviewScopePreviewer, error) {
	channels := attachCredentialChannels(cfg, db, nil)
	if channels == nil {
		return nil, errors.New("the credential broker could not be built, so GitHub cannot be read as the reviewer App")
	}
	repos := newRepositoryService(cfg, db)
	repos.SetTokens(channels)
	github := learningPublisher(db, service.NewReviewPublisher(channels, cfg.ReviewPasses.GitHubCredential))
	checkout := service.GitReviewCheckout{Store: db}
	opts := workerReviewPassOptions(cfg, db, service.ReviewPassOptions{GitHub: github, Checkout: checkout})
	overlay := checkoutOverlay(cfg)
	opts.Overlay = func() bool { return overlay }
	// The preview reads the card's ticket as the pass would, saving
	// nothing (LEG-1119).
	if refresher, ok := newTicketSync(cfg, db, events.New(), nil).(service.TicketRefresher); ok {
		opts.Tickets = refresher
	}
	engine := service.NewReviewPassService(db, opts)
	service.NewReviewRunCaller(engine, service.ReviewRunOptions{GitHub: github, Clones: service.ReviewRunRepositories{Repos: repos, Checkout: checkout}})
	service.NewHandoffReviewCaller(engine, service.HandoffReviewCallerOptions{FetchPR: repos.PullHead})
	return engine, nil
}

// checkoutOverlay says whether a reviewer's checkout has a throwaway layer,
// as the agent service says it (CheckoutOverlayAvailable): the prompt says
// what the reviewer may run.
func checkoutOverlay(cfg *config.Config) bool {
	if !cfg.Agents.Sandbox.Enabled {
		return false
	}
	overlays, ok := sandboxBackend(cfg).(sandbox.OverlaySupporter)
	return ok && overlays.SupportsOverlay()
}

// reviewScopeTarget is a pull request named owner/name#N.
var reviewScopeTarget = regexp.MustCompile(`^([A-Za-z0-9_.-]+/[A-Za-z0-9_.-]+)#([0-9]+)$`)

// runReviewPassScopeContract is legato review-pass scope.
func runReviewPassScopeContract(args []string) int {
	const command = "review-pass.scope"
	parsed, parseErr := parseCommandArgs(args, commandFlagSpecs("review-pass", "scope"))
	jsonMode := parsed.Present["json"]
	if parseErr != nil {
		return renderCommandError(command, parseErr, jsonMode)
	}
	if inAgentSession() {
		return renderCommandError(command, &commandError{Code: "scope_in_session", Exit: exitForbidden,
			Message: "review-pass scope is the operator's, on the host: it is refused inside an agent session"}, jsonMode)
	}
	if len(parsed.Positionals) != 1 || strings.TrimSpace(parsed.Positionals[0]) == "" {
		return renderCommandError(command, usageError("missing_argument", "review-pass scope needs a loop ID (rl-…) or a pull request (owner/name#N)"), jsonMode)
	}
	target := strings.TrimSpace(parsed.Positionals[0])
	preset, scope := strings.TrimSpace(parsed.Values["preset"]), strings.TrimSpace(parsed.Values["scope"])
	pr := reviewScopeTarget.FindStringSubmatch(target)
	if pr == nil && scope != "" {
		return renderCommandError(command, usageError("invalid_argument", "--scope is for a pull request (owner/name#N); a loop reviews its own pull requests"), jsonMode)
	}
	cfg, db, code := openCommandStoreWithConfig(command, jsonMode)
	if db == nil {
		return code
	}
	defer db.Close()
	if pr != nil && legatoRunningOn(config.ResolveDataDir(cfg)) {
		return renderCommandError(command, &commandError{Code: "legato_running", Exit: exitEnvironment,
			Message: "a Legato is running on this data folder, and a preview of a pull request copies and fetches into the repository cache it uses: preview it there instead, with Preview scope in the web UI's card menu or GET /api/review-scope?repo=" + pr[1] + "&pr=" + pr[2]}, jsonMode)
	}
	previewer, err := newReviewScopePreviewer(cfg, db)
	if err != nil {
		return renderCommandError(command, &commandError{Code: "preview_unavailable", Message: err.Error(), Exit: exitEnvironment}, jsonMode)
	}
	ctx := context.Background()
	var preview *service.ReviewScopePreview
	if pr != nil {
		number, _ := strconv.Atoi(pr[2])
		preview, err = previewer.PreviewPR(ctx, pr[1], number, scope, preset)
	} else {
		preview, err = previewer.PreviewLoop(ctx, target, preset)
	}
	if err != nil {
		return renderCommandError(command, reviewScopeError(err, pr == nil), jsonMode)
	}
	return writeCommandSuccess(command, preview, reviewScopeText(preview), jsonMode)
}

// legatoRunningOn says whether a TUI or legato serve runs on the data
// folder dir: each holds processes.lock shared while it runs, so an
// exclusive probe is refused. The repository cache has no lock between
// processes (its locks are each process's own mutexes), so the pull
// request form, which clones and fetches into it, is refused beside one
// (f-8da71da3). The loop form is not: open loops exist only while a
// Legato runs, and its preview fetches the loop's heads into the cache as
// that Legato's engine would at the pass (PreviewCheckout, f-3bb07123).
// The probe lets go at once; a Legato starting meanwhile retries its
// shared hold.
func legatoRunningOn(dir string) bool {
	file, err := os.OpenFile(filepath.Join(dir, processLockFile), os.O_RDWR, 0o600)
	if err != nil {
		return false // never held on this folder
	}
	defer file.Close()
	if err := syscall.Flock(int(file.Fd()), syscall.LOCK_EX|syscall.LOCK_NB); err != nil {
		return true
	}
	_ = syscall.Flock(int(file.Fd()), syscall.LOCK_UN)
	return false
}

// reviewScopeError is a preview's refusal as the command's error.
func reviewScopeError(err error, loop bool) *commandError {
	var refused *service.WorkflowStepError
	switch {
	case errors.As(err, &refused) && refused.Code != "":
		return &commandError{Code: refused.Code, Message: err.Error(), Exit: exitUsage}
	case errors.Is(err, service.ErrReviewPreviewBusy):
		return &commandError{Code: "preview_busy", Message: err.Error(), Exit: exitEnvironment}
	case errors.Is(err, service.ErrReviewPreviewUnavailable):
		return &commandError{Code: "preview_unavailable", Message: err.Error(), Exit: exitEnvironment}
	case loop:
		return reviewLoopError(err, "loop")
	}
	return &commandError{Code: "preview_failed", Message: err.Error(), Exit: exitInternal}
}

// reviewScopeText is the preview as the operator reads it: the pass and
// its pull requests, what each stage decided, and the prompt in full.
func reviewScopeText(p *service.ReviewScopePreview) string {
	var b strings.Builder
	numbers := make([]string, 0, len(p.PRs))
	for _, pr := range p.PRs {
		numbers = append(numbers, fmt.Sprintf("#%d", pr.Number))
	}
	fmt.Fprintf(&b, "Review pass %d of %s%s", p.Pass, p.Repo, strings.Join(numbers, ","))
	if p.LoopID != "" {
		fmt.Fprintf(&b, " (loop %s)", p.LoopID)
	} else {
		b.WriteString(" (a first pass: no loop reviews it)")
	}
	b.WriteString("\n")
	preset := p.Preset
	if p.PresetOverride {
		preset += ", asked for in place of the loop's"
	}
	fmt.Fprintf(&b, "Preset: %s (%s)\n", preset, p.Digest)
	for _, pr := range p.PRs {
		fmt.Fprintf(&b, "  #%d %s at %s, base %s\n", pr.Number, pr.Branch, shortSHA(pr.HeadSHA), pr.Base)
	}
	m := p.Manifest
	if p.Skipped {
		fmt.Fprintf(&b, "Skip: %s skips this pass: %s. No reviewer would run; the approval is carried to the new heads.\n", m.Skip.Module, m.Skip.Reason)
		return b.String()
	}
	fmt.Fprintf(&b, "Skip: %s (does not skip)\n", m.Skip.Module)
	if m.Baseline.Pass == 0 {
		fmt.Fprintf(&b, "Baseline: none, reviewed in full (%s)\n", m.Baseline.Module)
	} else {
		fmt.Fprintf(&b, "Baseline: pass %d (%s)\n", m.Baseline.Pass, m.Baseline.Module)
	}
	if m.Widening.Full {
		for _, r := range m.Widening.Reasons {
			fmt.Fprintf(&b, "Widened to a full review by %s: %s\n", r.Module, r.Reason)
		}
	}
	if len(m.Files) > 0 {
		fmt.Fprintf(&b, "Files: %d annotated\n", len(m.Files))
	}
	if t := m.SizeTier; t != nil {
		skim := "files"
		if t.Skimmed == 1 {
			skim = "file"
		}
		fmt.Fprintf(&b, "Size: %s, %d changed lines in %d files, %d %s to skim left out\n", t.Tier, t.Lines, t.Files, t.Skimmed, skim)
	}
	for _, g := range m.Partition {
		prs := make([]string, 0, len(g.PRs))
		for _, n := range g.PRs {
			prs = append(prs, fmt.Sprintf("#%d", n))
		}
		fmt.Fprintf(&b, "Group %s: %s\n", g.Group, strings.Join(prs, ", "))
	}
	if m.PresetChanged != nil {
		fmt.Fprintf(&b, "The preset changed since the baseline pass (was %s)\n", m.PresetChanged.From)
	}
	fmt.Fprintf(&b, "Prompt: %d sections, %d bytes, sha256 %s\n\n", len(m.Prompt.Sections), m.Prompt.Bytes, m.Prompt.SHA256)
	b.WriteString(p.Prompt)
	return b.String()
}

// shortSHA is a commit's first twelve characters.
func shortSHA(sha string) string {
	if len(sha) > 12 {
		return sha[:12]
	}
	return sha
}
