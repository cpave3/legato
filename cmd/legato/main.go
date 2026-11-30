package main

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log"
	"net"
	"os"
	"os/exec"
	"os/signal"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"sync/atomic"
	"syscall"
	"time"

	tea "github.com/charmbracelet/bubbletea"
	"github.com/cpave3/legato/config"
	"github.com/cpave3/legato/internal/cli"
	"github.com/cpave3/legato/internal/engine/attachments"
	"github.com/cpave3/legato/internal/engine/auth"
	"github.com/cpave3/legato/internal/engine/certs"
	"github.com/cpave3/legato/internal/engine/events"
	"github.com/cpave3/legato/internal/engine/gitrepo"
	"github.com/cpave3/legato/internal/engine/hooks"
	"github.com/cpave3/legato/internal/engine/hotreload"
	"github.com/cpave3/legato/internal/engine/ipc"
	"github.com/cpave3/legato/internal/engine/manticore"
	"github.com/cpave3/legato/internal/engine/planvalidate"
	"github.com/cpave3/legato/internal/engine/store"
	"github.com/cpave3/legato/internal/engine/swarm"
	"github.com/cpave3/legato/internal/engine/tmux"
	"github.com/cpave3/legato/internal/engine/worktree"
	"github.com/cpave3/legato/internal/server"
	"github.com/cpave3/legato/internal/service"
	"github.com/cpave3/legato/internal/setup"
	"github.com/cpave3/legato/internal/tui"
	"github.com/cpave3/legato/internal/tui/theme"
)

func main() {
	// git runs legato as its askpass helper when the repository cache
	// clones or fetches; nothing else may run first.
	if gitrepo.IsAskPass(os.Getenv) {
		os.Exit(gitrepo.AskPass(os.Args[1:], os.Stdout, os.Stderr))
	}
	// The Reeve's host commands run through this binary, which drops the
	// right to gain privileges before it starts the command.
	if isHostExec(os.Getenv) {
		os.Exit(hostExec(os.Args[1:]))
	}
	launch, err := parseLaunch(os.Args[1:], os.Getenv(hotReloadChildEnv) == "1")
	if err != nil {
		fmt.Fprintf(os.Stderr, "error: %v\n\n%s", err, helpText(nil))
		os.Exit(exitUsage)
	}
	if launch.HotReload {
		wd, wdErr := os.Getwd()
		if wdErr != nil {
			fmt.Fprintf(os.Stderr, "hot reload: working directory: %v\n", wdErr)
			os.Exit(1)
		}
		env := append(os.Environ(), hotReloadChildEnv+"=1")
		os.Exit(hotreload.Run(hotreload.Options{Args: launch.Args, Env: env, Dir: wd}))
	}
	code := runApplication(launch.Args)
	if !restartInPlace.Load() {
		// A start that failed after a restart rolls it back and starts
		// again on the old configuration.
		rollBackFailedStart(launch.Args, code, config.ResolveConfigPath(), reexec)
	}
	if restartInPlace.Load() {
		// Asked to restart: everything above has shut down; start again
		// in place.
		if err := reexec(); err != nil {
			fmt.Fprintln(os.Stderr, err)
			os.Exit(1)
		}
	}
	os.Exit(code)
}

func runApplication(args []string) int {
	if len(args) > 0 {
		return runCLI(args)
	}
	return runTUI()
}

func runCLI(args []string) int {
	if len(args) >= 1 && args[0] == "--json" {
		args = injectGlobalJSON(args[1:])
	} else if len(args) >= 2 && args[0] == "--format" && args[1] == "json" {
		args = injectGlobalJSON(args[2:])
	}
	if len(args) == 0 {
		return renderCommandError("legato", usageError("missing_argument", "command is required"), false)
	}
	if args[0] == "help" {
		fmt.Print(agentPrimer)
		return 0
	}
	if path, ok := helpRequest(args); ok {
		fmt.Print(helpText(path))
		return 0
	}
	// In Legato's sandbox an agent's own commands run on the host, for its
	// session, through the broker.
	if forwardsToHost(args) {
		return forwardToHost(args)
	}
	if sandboxed() && forwardable(args) && scratchInstance() {
		return renderCommandError(strings.Join(args[:2], "."), errScratchInSandbox(), slices.Contains(args, "--json"))
	}
	node, path, remaining, resolveErr := resolveCommand(commandTree(), args)
	if resolveErr != nil {
		return renderCommandError(strings.Join(path, "."), resolveErr, false)
	}
	return node.Run(remaining)
}

func injectGlobalJSON(args []string) []string {
	out := make([]string, 0, len(args)+1)
	out = append(out, args...)
	out = append(out, "--json")
	return out
}

func runPlanCmd(args []string) int {
	if len(args) == 0 {
		fmt.Fprintln(os.Stderr, "usage: legato plan [validate|submit|show|feedback|status|answer|complete|withdraw] ...")
		return 1
	}
	if args[0] == "validate" {
		if len(args) != 2 {
			fmt.Fprintln(os.Stderr, "usage: legato plan validate <markdown-file>")
			return exitUsage
		}
		markdown, err := os.ReadFile(args[1])
		if err != nil {
			fmt.Fprintf(os.Stderr, "error: read plan Markdown: %v\n", err)
			return exitUsage
		}
		if strings.TrimSpace(string(markdown)) == "" {
			fmt.Fprintln(os.Stderr, "error: plan Markdown must not be empty")
			return exitUsage
		}
		diagnostics, err := planvalidate.Validate(markdown, planvalidate.Options{})
		if err != nil {
			var dependency *planvalidate.DependencyError
			if errors.As(err, &dependency) {
				fmt.Fprintf(os.Stderr, "error: %v\n", err)
				return exitDependency
			}
			fmt.Fprintf(os.Stderr, "error: validate plan Markdown: %v\n", err)
			return exitInternal
		}
		// The image files the plan names are files of its bundle, which is
		// the folder the Markdown is in.
		diagnostics = append(diagnostics, service.PlanImageProblems(markdown, filepath.Dir(args[1]))...)
		if len(diagnostics) != 0 {
			for _, diagnostic := range diagnostics {
				fmt.Fprintf(os.Stderr, "error: %s\n", planvalidate.FormatDiagnostic(args[1], diagnostic))
			}
			return exitUsage
		}
		fmt.Fprintln(os.Stdout, "Plan is valid.")
		return 0
	}
	cfg, err := config.Load()
	if err != nil {
		fmt.Fprintf(os.Stderr, "config: %v\n", err)
		return 1
	}
	db, err := openStore(cfg)
	if err != nil {
		fmt.Fprintf(os.Stderr, "database: %v\n", err)
		return 1
	}
	defer db.Close()
	svc := newPlanService(cfg, db, nil, nil)
	verb := args[0]
	positional, flags, listFlags, parseErr := parseReviewArgs(args[1:])
	if parseErr != nil {
		fmt.Fprintf(os.Stderr, "error: %v\n", parseErr)
		return exitUsage
	}
	_, jsonMode := flags["json"]
	agentTaskID := os.Getenv("LEGATO_TASK_ID")
	taskID := flags["task"]
	if taskID == "" {
		taskID = agentTaskID
	}
	if taskID == "" {
		fmt.Fprintln(os.Stderr, "error: no task — pass --task <id> or run inside a legato agent session (LEGATO_TASK_ID)")
		return 1
	}
	name := flags["name"]
	if name == "" {
		name = os.Getenv("LEGATO_PLAN_NAME")
	}
	resolve := func() (string, error) {
		plan, err := svc.Resolve(context.Background(), taskID, name)
		if err != nil {
			return "", err
		}
		return plan.ID, nil
	}
	// A read with no --name finds the task's latest plan.
	resolveForRead := func() (string, error) {
		plan, err := svc.ResolveForRead(context.Background(), taskID, name)
		if err != nil {
			return "", err
		}
		return plan.ID, nil
	}
	fail := func(err error) int {
		fmt.Fprintf(os.Stderr, "error: %v\n", err)
		return 1
	}
	switch verb {
	case "submit":
		if len(positional) != 1 {
			fmt.Fprintln(os.Stderr, "usage: legato plan submit <bundle-dir> [--task <id>] [--name <name>]")
			return 1
		}
		reviewPassID := flags["review-pass"]
		if reviewPassID == "" {
			reviewPassID = os.Getenv("LEGATO_REVIEW_PASS_ID")
		}
		findingIDs := listFlags["finding"]
		if len(findingIDs) == 0 && os.Getenv("LEGATO_REVIEW_FINDING_IDS") != "" {
			findingIDs = strings.Split(os.Getenv("LEGATO_REVIEW_FINDING_IDS"), ",")
		}
		if err := cli.PlanSubmit(svc, taskID, name, positional[0], service.PlanOriginInput{ReviewPassID: reviewPassID, FindingIDs: findingIDs, ClaimantTaskID: agentTaskID}, os.Stdout); err != nil {
			return fail(err)
		}
	case "claim":
		if len(positional) != 0 || agentTaskID == "" {
			return fail(fmt.Errorf("usage: legato plan claim --task <plan-task-id> [--name <name>] (inside an agent session)"))
		}
		planID, err := resolve()
		if err != nil {
			return fail(err)
		}
		claim, previous, err := svc.Claim(context.Background(), planID, agentTaskID)
		if err != nil {
			return fail(err)
		}
		return writeClaimResult("plan.claim", claim, previous, jsonMode)
	case "inbox":
		if len(positional) != 0 || agentTaskID == "" {
			return fail(fmt.Errorf("usage: legato plan inbox [--json] (inside an agent session)"))
		}
		items, err := svc.Inbox(context.Background(), agentTaskID, false)
		if err != nil {
			return fail(err)
		}
		if err := json.NewEncoder(os.Stdout).Encode(items); err != nil {
			return fail(err)
		}
		if _, err := svc.Inbox(context.Background(), agentTaskID, true); err != nil {
			return fail(err)
		}
		return 0
	case "show", "feedback":
		if len(positional) != 0 {
			return fail(fmt.Errorf("usage: legato plan %s [--json] [--task <id>] [--name <name>]", verb))
		}
		planID, err := resolveForRead()
		if err != nil {
			return fail(err)
		}
		if err := cli.PlanShow(svc, planID, os.Stdout); err != nil {
			return fail(err)
		}
	case "status":
		planID, err := resolveForRead()
		if err != nil {
			return fail(err)
		}
		if err := cli.PlanStatus(svc, planID, os.Stdout); err != nil {
			return fail(err)
		}
	case "answer":
		answerUsage := `usage: legato plan answer <thread-id> ("<markdown>" | --file <path|->) [--task <id>] [--name <name>]`
		files := listFlags["file"]
		// The answer is an argument or a file, never both. A file keeps
		// Markdown from the shell, and names the folder its images are in.
		if len(positional) < 1 || len(positional)+len(files) != 2 {
			fmt.Fprintln(os.Stderr, answerUsage)
			return exitUsage
		}
		text, imageDir := "", ""
		if len(files) == 1 {
			var inputErr *commandError
			text, inputErr = readNamedTextInput("answer", "", "--file", "", false, files[0], true, os.Stdin)
			if inputErr != nil {
				fmt.Fprintf(os.Stderr, "error: %s\n%s\n", inputErr.Message, answerUsage)
				return inputErr.Exit
			}
			imageDir = markdownInputDir(files[0])
		} else {
			text = positional[1]
		}
		planID, err := resolve()
		if err != nil {
			return fail(err)
		}
		if err := cli.PlanAnswer(svc, planID, positional[0], text, imageDir); err != nil {
			return fail(err)
		}
		if jsonMode {
			return writeCommandSuccess("plan.answer", map[string]any{"plan_id": planID, "thread_id": positional[0]}, "", true)
		}
	case "complete":
		planID, err := resolve()
		if err != nil {
			return fail(err)
		}
		if err := cli.PlanComplete(svc, planID, os.Stdout); err != nil {
			return fail(err)
		}
	case "withdraw":
		planID, err := resolve()
		if err != nil {
			return fail(err)
		}
		if err := cli.PlanWithdraw(svc, planID); err != nil {
			return fail(err)
		}
		if jsonMode {
			return writeCommandSuccess("plan.withdraw", map[string]any{"plan_id": planID}, "", true)
		}
	default:
		fmt.Fprintf(os.Stderr, "unknown plan command: %s\n", verb)
		return 1
	}
	return 0
}

func runReviewCmd(args []string) int {
	if len(args) == 0 {
		fmt.Fprintln(os.Stderr, "usage: legato review [chapter|chapters|annotate|annotation|answer|ready|show|sync|discard|restart] ...")
		return 1
	}

	cfg, err := config.Load()
	if err != nil {
		fmt.Fprintf(os.Stderr, "config: %v\n", err)
		return 1
	}
	db, err := openStore(cfg)
	if err != nil {
		fmt.Fprintf(os.Stderr, "database: %v\n", err)
		return 1
	}
	defer db.Close()
	svc := newReviewService(cfg, db, nil, nil)

	verb := args[0]
	positional, flags, listFlags, parseErr := parseReviewArgs(args[1:])
	if parseErr != nil {
		fmt.Fprintf(os.Stderr, "error: %v\n", parseErr)
		return exitUsage
	}
	_, jsonMode := flags["json"]

	agentTaskID := os.Getenv("LEGATO_TASK_ID")
	taskID := flags["task"]
	if taskID == "" {
		taskID = agentTaskID
	}
	if taskID == "" {
		fmt.Fprintln(os.Stderr, "error: no task — pass --task <id> or run inside a legato agent session (LEGATO_TASK_ID)")
		return 1
	}
	name := flags["name"]
	if name == "" {
		name = os.Getenv("LEGATO_REVIEW_NAME")
	}
	resolveTourID := func() (string, error) {
		tour, err := svc.EnsureReviewTour(context.Background(), taskID, name)
		if err != nil {
			return "", err
		}
		return tour.ID, nil
	}

	switch verb {
	case "claim":
		if len(positional) != 0 || agentTaskID == "" {
			fmt.Fprintln(os.Stderr, "error: usage: legato review claim --task <review-task-id> [--name <name>] (inside an agent session)")
			return 1
		}
		tour, err := svc.ResolveReviewTour(context.Background(), taskID, name)
		if err != nil {
			fmt.Fprintf(os.Stderr, "error: %v\n", err)
			return 1
		}
		claim, previous, err := svc.Claim(context.Background(), tour.ID, agentTaskID)
		if err != nil {
			fmt.Fprintf(os.Stderr, "error: %v\n", err)
			return 1
		}
		return writeClaimResult("review.claim", claim, previous, jsonMode)
	case "inbox":
		if len(positional) != 0 || agentTaskID == "" {
			fmt.Fprintln(os.Stderr, "error: usage: legato review inbox [--json] (inside an agent session)")
			return 1
		}
		items, err := svc.Inbox(context.Background(), agentTaskID, false)
		if err != nil {
			fmt.Fprintf(os.Stderr, "error: %v\n", err)
			return 1
		}
		if err := json.NewEncoder(os.Stdout).Encode(items); err != nil {
			fmt.Fprintf(os.Stderr, "error: %v\n", err)
			return 1
		}
		if _, err := svc.Inbox(context.Background(), agentTaskID, true); err != nil {
			fmt.Fprintf(os.Stderr, "error: %v\n", err)
			return 1
		}
		return 0
	case "chapters":
		if len(positional) != 0 {
			fmt.Fprintln(os.Stderr, `usage: legato review chapters --json [--task <id>] [--name <name>]`)
			return 1
		}
		if _, ok := flags["json"]; !ok {
			fmt.Fprintln(os.Stderr, "error: review chapters requires --json")
			return 1
		}
		tourID, err := resolveTourID()
		if err != nil {
			fmt.Fprintf(os.Stderr, "error: %v\n", err)
			return 1
		}
		if err := cli.ReviewChapters(svc, tourID, os.Stdout); err != nil {
			fmt.Fprintf(os.Stderr, "error: %v\n", err)
			return 1
		}
		return 0
	case "chapter":
		if len(positional) > 0 && positional[0] == "edit" {
			if len(positional) < 3 || len(positional) > 4 {
				fmt.Fprintln(os.Stderr, `usage: legato review chapter edit <chapter-id> "title" ["narration"] [--risk ...] [--order N] [--task <id>] [--name <name>]`)
				return 1
			}
			var order *int
			if value, ok := flags["order"]; ok {
				n, parseErr := strconv.Atoi(value)
				if parseErr != nil {
					fmt.Fprintf(os.Stderr, "error: --order must be a number, got %q\n", value)
					return 1
				}
				order = &n
			}
			narration := ""
			if len(positional) == 4 {
				narration = positional[3]
			}
			tourID, err := resolveTourID()
			if err == nil {
				title, risk := positional[2], flags["risk"]
				var narrationPatch, riskPatch *string
				if len(positional) == 4 {
					narrationPatch = &narration
				}
				if _, ok := flags["risk"]; ok {
					riskPatch = &risk
				}
				_, err = cli.ReviewChapterEdit(svc, tourID, positional[1], service.ChapterEditArgs{Title: &title, Narration: narrationPatch, Risk: riskPatch, OrderHint: order})
			}
			if err != nil {
				fmt.Fprintf(os.Stderr, "error: %v\n", err)
				return 1
			}
			if jsonMode {
				return writeCommandSuccess("review.chapter.edit", map[string]any{"chapter_id": positional[1]}, "", true)
			}
			return 0
		}
		if len(positional) > 0 && positional[0] == "remove" {
			if len(positional) != 2 {
				fmt.Fprintln(os.Stderr, `usage: legato review chapter remove <chapter-id> [--task <id>] [--name <name>]`)
				return 1
			}
			tourID, err := resolveTourID()
			if err == nil {
				_, err = cli.ReviewChapterRemove(svc, tourID, positional[1])
			}
			if err != nil {
				fmt.Fprintf(os.Stderr, "error: %v\n", err)
				return 1
			}
			if jsonMode {
				return writeCommandSuccess("review.chapter.remove", map[string]any{"chapter_id": positional[1]}, "", true)
			}
			return 0
		}
		if len(positional) > 0 && positional[0] == "show" {
			if len(positional) != 2 {
				fmt.Fprintln(os.Stderr, `usage: legato review chapter show <chapter-id> --json [--task <id>] [--name <name>]`)
				return 1
			}
			if _, ok := flags["json"]; !ok {
				fmt.Fprintln(os.Stderr, "error: review chapter show requires --json")
				return 1
			}
			tourID, err := resolveTourID()
			if err != nil {
				fmt.Fprintf(os.Stderr, "error: %v\n", err)
				return 1
			}
			if err := cli.ReviewChapterShow(svc, tourID, positional[1], os.Stdout); err != nil {
				fmt.Fprintf(os.Stderr, "error: %v\n", err)
				return 1
			}
			return 0
		}
		a, err := parseReviewChapterArgs(positional, flags, listFlags)
		if err != nil {
			fmt.Fprintf(os.Stderr, "error: %v\n", err)
			fmt.Fprintln(os.Stderr, `usage: legato review chapter "title" ["narration"] --include <path>:<1-based-hunk> [--include ...] [--risk high|medium|low|unsure] [--order N] [--task <id>] [--name <name>]`)
			return 1
		}
		tourID, err := resolveTourID()
		if err != nil {
			fmt.Fprintf(os.Stderr, "error: %v\n", err)
			return 1
		}
		stepID, err := cli.ReviewChapter(svc, tourID, a)
		if err != nil {
			fmt.Fprintf(os.Stderr, "error: %v\n", err)
			return 1
		}
		if jsonMode {
			return writeCommandSuccess("review.chapter", map[string]any{"chapter_id": stepID}, "", true)
		}
		fmt.Println(stepID)
		return 0
	case "annotate":
		a, err := parseReviewAnnotateArgs(positional, flags, listFlags)
		if err != nil {
			fmt.Fprintf(os.Stderr, "error: %v\n", err)
			fmt.Fprintln(os.Stderr, `usage: legato review annotate [<sha>] "text" --file <path> [--hunk N] [--lines start-end] [--risk high|medium|low|unsure] [--order N] [--task <id>] [--name <name>]`)
			return 1
		}
		a.SubtaskID = os.Getenv("LEGATO_SUBTASK_ID")
		tourID, err := resolveTourID()
		if err != nil {
			fmt.Fprintf(os.Stderr, "error: %v\n", err)
			return 1
		}
		stepID, err := cli.ReviewAnnotate(svc, tourID, a)
		if err != nil {
			fmt.Fprintf(os.Stderr, "error: %v\n", err)
			return 1
		}
		if jsonMode {
			return writeCommandSuccess("review.annotate", map[string]any{"annotation_id": stepID}, "", true)
		}
		fmt.Println(stepID)
		return 0
	case "annotation":
		if len(positional) < 2 {
			fmt.Fprintln(os.Stderr, `usage: legato review annotation [edit <annotation-id> "text"|remove <annotation-id>] [--task <id>] [--name <name>]`)
			return 1
		}
		tourID, err := resolveTourID()
		if err == nil {
			switch positional[0] {
			case "edit":
				if len(positional) != 3 {
					fmt.Fprintln(os.Stderr, `usage: legato review annotation edit <annotation-id> "text" [--task <id>] [--name <name>]`)
					return 1
				}
				body := positional[2]
				_, err = cli.ReviewAnnotationEdit(svc, tourID, positional[1], service.AnnotationEditArgs{Text: &body})
			case "remove":
				if len(positional) != 2 {
					fmt.Fprintln(os.Stderr, `usage: legato review annotation remove <annotation-id> [--task <id>] [--name <name>]`)
					return 1
				}
				_, err = cli.ReviewAnnotationRemove(svc, tourID, positional[1])
			default:
				fmt.Fprintf(os.Stderr, "unknown review annotation command: %s\n", positional[0])
				return 1
			}
		}
		if err != nil {
			fmt.Fprintf(os.Stderr, "error: %v\n", err)
			return 1
		}
		if jsonMode {
			return writeCommandSuccess("review.annotation."+positional[0], map[string]any{"annotation_id": positional[1]}, "", true)
		}
		return 0
	case "answer":
		answerUsage := "usage: legato review answer <step-id|brief-item-id> --file <path|-> [--task <id>] [--name <name>]\n" +
			"safe stdin example: legato review answer <step-id> --file - <<'LEGATO_ANSWER'"
		if len(positional) != 1 || len(listFlags["file"]) != 1 {
			fmt.Fprintln(os.Stderr, answerUsage)
			return exitUsage
		}
		text, inputErr := readNamedTextInput("answer", "", "--file", "", false, listFlags["file"][0], true, os.Stdin)
		if inputErr != nil {
			fmt.Fprintf(os.Stderr, "error: %s\n%s\n", inputErr.Message, answerUsage)
			return inputErr.Exit
		}
		if strings.TrimSpace(text) == "" {
			fmt.Fprintf(os.Stderr, "error: answer must not be blank\n%s\n", answerUsage)
			return exitUsage
		}
		if service.IsBriefItemID(positional[0]) {
			// A question about a review brief's item: answered by the
			// item, with no tour.
			if err := cli.ReviewBriefAnswer(svc, positional[0], text); err != nil {
				fmt.Fprintf(os.Stderr, "error: %v\n", err)
				return 1
			}
			if jsonMode {
				return writeCommandSuccess("review.answer", map[string]any{"brief_item_id": positional[0]}, "", true)
			}
			return 0
		}
		tourID, err := resolveTourID()
		if err != nil {
			fmt.Fprintf(os.Stderr, "error: %v\n", err)
			return 1
		}
		if err := cli.ReviewAnswer(svc, tourID, positional[0], text, markdownInputDir(listFlags["file"][0])); err != nil {
			fmt.Fprintf(os.Stderr, "error: %v\n", err)
			return 1
		}
		if jsonMode {
			return writeCommandSuccess("review.answer", map[string]any{"tour_id": tourID, "step_id": positional[0]}, "", true)
		}
		return 0
	case "ready":
		summary := ""
		if len(positional) > 0 {
			summary = positional[0]
		}
		tourID, err := resolveTourID()
		if err != nil {
			fmt.Fprintf(os.Stderr, "error: %v\n", err)
			return 1
		}
		if err := cli.ReviewReady(svc, tourID, summary); err != nil {
			fmt.Fprintf(os.Stderr, "error: %v\n", err)
			return 1
		}
		if jsonMode {
			return writeCommandSuccess("review.ready", map[string]any{"tour_id": tourID, "summary": summary}, "", true)
		}
		return 0
	case "show":
		_, asJSON := flags["json"]
		tourID, err := resolveTourID()
		if err != nil {
			fmt.Fprintf(os.Stderr, "error: %v\n", err)
			return 1
		}
		if err := cli.ReviewShow(svc, tourID, asJSON, os.Stdout); err != nil {
			fmt.Fprintf(os.Stderr, "error: %v\n", err)
			return 1
		}
		return 0
	case "sync":
		tourID, err := resolveTourID()
		if err != nil {
			fmt.Fprintf(os.Stderr, "error: %v\n", err)
			return 1
		}
		if err := cli.ReviewSync(svc, tourID); err != nil {
			fmt.Fprintf(os.Stderr, "error: %v\n", err)
			return 1
		}
		if jsonMode {
			return writeCommandSuccess("review.sync", map[string]any{"tour_id": tourID}, "", true)
		}
		return 0
	case "discard", "restart":
		tourID, err := resolveTourID()
		if err != nil {
			fmt.Fprintf(os.Stderr, "error: %v\n", err)
			return 1
		}
		if verb == "discard" {
			err = cli.ReviewDiscard(svc, tourID)
		} else {
			err = cli.ReviewRestart(svc, tourID, flags["feedback"])
		}
		if err != nil {
			fmt.Fprintf(os.Stderr, "error: %v\n", err)
			return 1
		}
		if jsonMode {
			return writeCommandSuccess("review."+verb, map[string]any{"tour_id": tourID}, "", true)
		}
		return 0
	default:
		fmt.Fprintf(os.Stderr, "unknown review command: %s\n", verb)
		fmt.Fprintln(os.Stderr, "usage: legato review [chapter|chapters|annotate|annotation|answer|ready|show|sync|discard|restart] ...")
		return 1
	}
}

func parseReviewAnnotateArgs(positional []string, flags map[string]string, listFlags map[string][]string) (service.AnnotateArgs, error) {
	a := service.AnnotateArgs{Risk: flags["risk"], Files: listFlags["file"]}
	if v, ok := flags["order"]; ok {
		n, err := strconv.Atoi(v)
		if err != nil {
			return a, fmt.Errorf("--order must be a number, got %q", v)
		}
		a.OrderHint = &n
	}
	if v, ok := flags["hunk"]; ok {
		n, err := strconv.Atoi(v)
		if err != nil || n < 1 {
			return a, fmt.Errorf("--hunk must be a 1-based number, got %q", v)
		}
		a.Hunk = &n
		if len(a.Files) != 1 {
			return a, fmt.Errorf("--hunk requires exactly one --file path")
		}
	}
	if v, ok := flags["lines"]; ok {
		if a.Hunk == nil {
			return a, fmt.Errorf("--lines requires --hunk")
		}
		startText, endText, found := strings.Cut(v, "-")
		start, startErr := strconv.Atoi(startText)
		end, endErr := strconv.Atoi(endText)
		if !found || startErr != nil || endErr != nil || start < 1 || end < start {
			return a, fmt.Errorf("--lines must be a 1-based range such as 4-9, got %q", v)
		}
		a.LineStart, a.LineEnd = &start, &end
	}
	switch len(positional) {
	case 1:
		a.Text = positional[0]
	case 2:
		a.SHA, a.Text = positional[0], positional[1]
	default:
		return a, fmt.Errorf("expected text with an optional commit SHA")
	}
	return a, nil
}

func parseReviewChapterArgs(positional []string, flags map[string]string, listFlags map[string][]string) (service.ChapterArgs, error) {
	a := service.ChapterArgs{Risk: flags["risk"]}
	if len(positional) < 1 || len(positional) > 2 {
		return a, fmt.Errorf("expected a title and optional narration")
	}
	a.Title = positional[0]
	if len(positional) == 2 {
		a.Narration = positional[1]
	}
	if file, ok := flags["narration-file"]; ok {
		if len(positional) == 2 {
			return a, fmt.Errorf("give the narration as an argument or with --narration-file, not both")
		}
		narration, inputErr := readNamedTextInput("narration", "", "--narration-file", "", false, file, true, os.Stdin)
		if inputErr != nil {
			return a, errors.New(inputErr.Message)
		}
		a.Narration, a.NarrationDir = narration, markdownInputDir(file)
	}
	if v, ok := flags["order"]; ok {
		n, err := strconv.Atoi(v)
		if err != nil {
			return a, fmt.Errorf("--order must be a number, got %q", v)
		}
		a.OrderHint = &n
	}
	includes := listFlags["include"]
	if len(includes) == 0 {
		return a, fmt.Errorf("chapter requires at least one --include <path>:<1-based-hunk>")
	}
	for _, value := range includes {
		colon := strings.LastIndex(value, ":")
		if colon < 0 {
			return a, fmt.Errorf("--include %q must use <path>:<1-based-hunk>", value)
		}
		path, hunkText := value[:colon], value[colon+1:]
		if path == "" {
			return a, fmt.Errorf("--include %q path cannot be empty", value)
		}
		hunk, err := strconv.Atoi(hunkText)
		if err != nil || hunk < 1 {
			return a, fmt.Errorf("--include %q must end with a 1-based hunk number", value)
		}
		a.Includes = append(a.Includes, service.ChapterInclude{FilePath: path, Hunk: hunk})
	}
	return a, nil
}

// parseReviewArgs splits args into positionals, single-value flags, and
// repeatable list flags (--file and --include). Boolean flags (--json) map to "".
func parseReviewArgs(args []string) (positional []string, flags map[string]string, listFlags map[string][]string, parseErr error) {
	flags = map[string]string{}
	listFlags = map[string][]string{}
	scalar := map[string]bool{
		"task": true, "name": true, "review-pass": true, "risk": true,
		"order": true, "hunk": true, "lines": true, "feedback": true,
		"narration-file": true,
	}
	repeatable := map[string]bool{"file": true, "include": true, "finding": true}
	for i := 0; i < len(args); i++ {
		arg := args[i]
		if !strings.HasPrefix(arg, "--") {
			positional = append(positional, arg)
			continue
		}
		name := strings.TrimPrefix(arg, "--")
		if flagName, value, ok := strings.Cut(name, "="); ok {
			if scalar[flagName] {
				if _, exists := flags[flagName]; exists {
					return positional, flags, listFlags, fmt.Errorf("flag --%s may only be specified once", flagName)
				}
				flags[flagName] = value
				continue
			}
			if repeatable[flagName] {
				listFlags[flagName] = append(listFlags[flagName], value)
				continue
			}
			return positional, flags, listFlags, fmt.Errorf("unknown flag --%s", flagName)
		}
		switch name {
		case "json":
			if _, exists := flags[name]; exists {
				return positional, flags, listFlags, fmt.Errorf("flag --json may only be specified once")
			}
			flags[name] = ""
		case "file", "include", "finding":
			if i+1 >= len(args) {
				return positional, flags, listFlags, fmt.Errorf("missing value for --%s", name)
			}
			listFlags[name] = append(listFlags[name], args[i+1])
			i++
		default:
			if !scalar[name] && !repeatable[name] {
				return positional, flags, listFlags, fmt.Errorf("unknown flag --%s", name)
			}
			if _, exists := flags[name]; exists {
				return positional, flags, listFlags, fmt.Errorf("flag --%s may only be specified once", name)
			}
			if i+1 >= len(args) {
				return positional, flags, listFlags, fmt.Errorf("missing value for --%s", name)
			}
			flags[name] = args[i+1]
			i++
		}
	}
	return positional, flags, listFlags, nil
}

// wireTaskAgents makes deleting or archiving a task stop its agents, in
// every slot.
func wireTaskAgents(board service.BoardService, agents service.AgentService) {
	holder, ok := board.(service.TaskAgentsHolder)
	stopper, stops := agents.(service.TaskAgentsStopper)
	if ok && stops {
		holder.SetTaskAgents(stopper)
	}
}

// servePort is the port `legato serve` listens on: --port, else web.port,
// else 3080. It writes the choice to cfg.Web.Port, because the links the
// server hands out (to agents, in notifications) read web.port and must name
// the port it listens on.
func servePort(flag string, cfg *config.Config) string {
	port := flag
	if port == "" {
		port = cfg.Web.Port
	}
	if port == "" {
		port = "3080"
	}
	cfg.Web.Port = port
	return port
}

func runServeCmd(args []string) int {
	parsed, parseErr := parseCommandArgs(args, commandFlagSpecs("serve"))
	if parseErr != nil || len(parsed.Positionals) != 0 {
		if parseErr != nil {
			fmt.Fprintf(os.Stderr, "error: %v\n", parseErr)
		}
		return exitUsage
	}
	cfg, err := loadConfig()
	if err != nil {
		fmt.Fprintf(os.Stderr, "config: %v\n", err)
		return 1
	}
	port := servePort(parsed.Values["port"], cfg)
	defer startLogFile(cfg, stderrLog)()
	// Before anything else: a session started from here on, or by another
	// process reacting to this one's restart, loads this binary's hooks.
	installAgentMods(cfg, legatoBinary())

	db, err := openStore(cfg)
	if err != nil {
		fmt.Fprintf(os.Stderr, "database: %v\n", err)
		return 1
	}
	defer db.Close()
	// While serve runs, an upgrade waits for it to exit (upgrade_restart.go).
	defer holdLegatoProcess(config.ResolveDataDir(cfg))()
	// A first start with no terminal to run the wizard in, such as a
	// headless worker's, still gets the default columns: a board without
	// them refuses every handoff.
	firstStart, err := setup.SeedColumnsIfEmpty(context.Background(), &setup.StoreAdapter{S: db}, cfg.Board.Columns)
	if err != nil {
		fmt.Fprintf(os.Stderr, "columns: %v\n", err)
		return 1
	} else if firstStart {
		log.Printf("serve: the board had no columns; seeded %d", len(cfg.Board.Columns))
	}
	workspaceDefaults, err := service.SeedAndResolveWorkspaceDefaults(context.Background(), db, cfg)
	if err != nil {
		fmt.Fprintf(os.Stderr, "workspaces: %v\n", err)
		return 1
	}

	bus := events.New()
	defer startServerThemeIPC(bus)()
	attachmentCache := attachments.NewCache(attachmentRoot(cfg), cfg.Jira.AttachmentMaxSizeBytes)
	boardSvc := service.NewBoardService(db, bus, attachmentCache)
	wd, _ := os.Getwd()

	// Set up remote sync so web card moves use the same conflict-aware path as
	// the TUI and can transition provider-backed tasks when configured.
	syncSvc := newTicketSync(cfg, db, bus, attachmentCache)
	if syncSvc != nil {
		go syncSvc.Sync(context.Background())
		stopSync := syncSvc.StartScheduler(context.Background())
		defer stopSync()
	}

	// Set up read-only GitHub PR tracking when authentication is available.
	prSvc, stopPR, _ := startPRTrackingRuntime(context.Background(), cfg, db, bus)
	if prSvc != nil {
		defer stopPR()
	}
	// This Legato as a main: its workers and the live connection to each
	// one holding away tasks; a manual sync pulls them too.
	mainSide := startMainHandoffs(cfg, db, bus)
	defer mainSide.stop()
	mainSide.trackAwayPRs(prSvc)
	providerSync := service.NewProviderSyncService(syncSvc, prSvc, service.SyncWorkersToo(mainSide.connections))

	// Set up agent service (tmux may not be installed).
	var agentSvc service.AgentService
	var tmuxMgr service.TmuxManager
	if mgr, tmuxErr := tmux.New(tmux.Options{}); tmuxErr == nil {
		tmuxMgr = mgr
		legatoBin, binErr := os.Executable()
		if binErr != nil {
			legatoBin = "legato"
		}
		defaultAdapter, adapters := configuredAdapters(cfg, legatoBin)
		var notifier service.Notifier
		if cfg.Notifications.Ntfy.Topic != "" {
			notifier = service.NewNtfyNotifier(cfg.Notifications.Ntfy.URL, cfg.Notifications.Ntfy.Topic, cfg.Notifications.Ntfy.Token)
		}
		var osNotifier service.Notifier
		if cfg.Notifications.OS.Enabled {
			osNotifier = service.NewOSNotifier()
		}
		agentSvc = service.NewAgentService(db, mgr, wd, withUsageNewWork(service.AgentServiceOptions{
			ToolCheck:      processDoctor(cfg).SpawnCheck,
			Sandbox:        sandboxSettings(cfg),
			SandboxScratch: sandboxScratch(cfg),
			Adapter:        defaultAdapter, Adapters: adapters,
			ClaudeAccounts: cfg.ClaudeAccounts, AccountDataDir: config.ResolveDataDir(cfg), ClaudeManagedSettingsDir: claudeManagedSettingsDir(),
			Notifier: notifier, OSNotifier: osNotifier,
			// Agents starting and ending reach the swarm, attention and
			// workflow loops of this process, as they do in the TUI's.
			EventBus:               service.AgentDiedPublisher{Bus: bus},
			LearningPromptProvider: learningPromptProvider(cfg, db, bus),
			LearningPromptMaxItems: cfg.Learning.PromptMaxItems, LearningPromptMaxBytes: cfg.Learning.PromptMaxBytes,
			DisablePeerAwareness: !cfg.Agents.PeerAwareness,
			PeerMessageSent:      peerMessageSent,
			ReeveWakes:           cfg.Reeve.Watch.Wake,
			ReviewsOff:           !cfg.Agents.Reviews,
			BriefDefault:         cfg.ReviewPasses.Brief,
			HasSkill:             agentHasSkill(cfg, db),
			RepositoryGuidance:   repositoryGuidance(cfg, db),
			PullRequestModes:     pullRequestModes(cfg, db),
			ReeveName:            reeveNameFor(db),
			RepositoryResources:  repositoryResources(cfg),
			Capabilities:         skillService(cfg, db),
			ManagedHooks:         managedHookService(cfg, db),
			CapabilityFolders:    capabilityFolders(cfg),
		}, db))
		sweepInterruptedAgents(agentSvc, configuredResourceService(cfg, db))
		recoverNativeEndpoints(agentSvc)
		wireTaskAgents(boardSvc, agentSvc)
		giveAgentsEngrams(agentSvc, db)
		giveAgentsWorkStages(agentSvc, db, bus)
	}
	// Without tmux nothing refuses to start: agents are off, and every
	// surface says why with the fix.
	agentsOff := ""
	if agentSvc == nil {
		agentsOff = agentsOffReason(context.Background(), cfg)
		log.Printf("%s", agentsOff)
	}

	// Swarm service for HTTP endpoints.
	var swarmSvc service.SwarmService
	if agentSvc != nil && cfg.Swarm.Enabled {
		swarmCfg := service.SwarmConfig{
			MaxConcurrentAgents: cfg.Swarm.MaxConcurrentAgents,
			MaxSubtasksPerPlan:  cfg.Swarm.MaxSubtasksPerPlan,
			MaxStepsPerPlan:     cfg.Swarm.MaxStepsPerPlan,
			StrictScope:         cfg.Swarm.StrictScope,
			Conductor:           service.SwarmParticipantConfig{Agent: cfg.Swarm.Conductor.Agent, Model: cfg.Swarm.Conductor.Model, Account: cfg.Swarm.Conductor.Account},
			Worker:              service.SwarmParticipantConfig{Agent: cfg.Swarm.Worker.Agent, Model: cfg.Swarm.Worker.Model, Account: cfg.Swarm.Worker.Account},
			TierCatalog:         tierCatalog(cfg.Adapters),
			ValidateOptions:     buildValidateOptions(cfg),
		}
		swarmSvc = service.NewSwarmService(db, agentSvc, bus, swarmCfg, wd, attachmentCache)
	}

	reviewSvc := newReviewService(cfg, db, tmuxMgr, bus)
	planSvc := newPlanService(cfg, db, tmuxMgr, bus)
	if agentSvc != nil {
		planSvc.SetAgentService(agentSvc)
		reviewSvc.SetAgentService(agentSvc)
	}
	stopInteractionDelivery := planSvc.StartInteractionDelivery(context.Background(), 5*time.Second)
	defer stopInteractionDelivery()
	artifactSvc := service.NewArtifactService(db, planSvc, reviewSvc)
	addr := ":" + port
	srv := server.NewWithSwarm(boardSvc, agentSvc, tmuxMgr, addr, swarmSvc, bus, wd)
	srv.SetAgentsOff(agentsOff)
	doctorReports := startDoctorReports(cfg)
	srv.SetDoctor(doctorReports)
	srv.SetWorkspaceDefaults(workspaceDefaults.Task, workspaceDefaults.Import)
	srv.SetHotReloadBuildTrigger(configuredHotReloadBuildTrigger())
	srv.SetReportService(service.NewReportService(db))
	srv.SetLearningService(configuredLearningService(cfg, db, bus, service.NewProjectIdentityResolver(checkoutInspector())))
	if cfg.Worktrees.Yggdrasil.Enabled {
		srv.SetWorktreeService(service.NewWorktreeWorkflow(db, worktree.NewRunner("yg"), checkoutInspector()))
	}
	srv.SetSyncService(syncSvc)
	srv.SetPRTrackingService(prSvc)
	srv.SetProviderSyncService(providerSync)
	srv.SetReviewService(reviewSvc)
	srv.SetPlanService(planSvc)
	sweepDocumentImages(planSvc, reviewSvc)
	srv.SetArtifactService(artifactSvc)
	var workflowSvc *service.WorkflowService
	var triggerCoordinator *service.WorkflowTriggerCoordinator
	repos := newRepositoryService(cfg, db)
	giveAgentsRepositories(agentSvc, repos)
	repoPresets := newRepositoryPresetService(cfg, db, repos)
	provisioner := newCloneProvisioner(cfg, db, repoPresets)
	giveAgentsProvisioning(agentSvc, provisioner)
	srv.SetRepositoryPresetService(repoPresets)
	srv.SetRepositoryGuidanceService(repositoryGuidance(cfg, db))
	srv.SetSkillService(skillService(cfg, db))
	srv.SetManagedHookService(managedHookService(cfg, db))
	srv.SetTintService(service.NewTintService(service.StringSetting{Settings: settingsFor(db)}))
	defer wireServerTheme(srv, db, bus)()
	usage := subscriptionUsageFor(cfg, db, bus)
	if usage != nil {
		srv.SetSubscriptionUsage(usage)
	}
	defer srv.StartSubscriptionUsageEvents(bus)()
	defer startSubscriptionUsage(cfg, usage, bus)()
	srv.SetTokenUsage(service.NewTokenUsageReports(db))
	defer startTokenUsageCapture(cfg, db)()
	defer startManagedHooksBackstop(cfg, db)()
	srv.SetEngramService(engramsFor(db))
	srv.SetJobCloneService(repos)
	srv.SetCloneProvisionService(provisioner)
	srv.SetTaskStackService(wireTaskStacks(db, bus, repos))
	srv.SetRelatedAgentsService(service.NewRelatedAgentsService(db))
	srv.SetReviewLoops(service.NewReviewLoopLookup(db))
	repos.SetCacheListener(srv.BroadcastRepositoryCache)
	if built, workflowErr := buildWorkflowService(db, cfg, workflowRuntimeOptions{Bus: bus, Board: boardSvc, Sync: syncSvc, Agents: agentSvc, WorkDir: wd, Repos: repos, Presets: repoPresets}); workflowErr == nil {
		workflowSvc = built
		globalWorkflows, projectWorkflows := workflowDirs()
		srv.SetWorkflowService(workflowSvc, globalWorkflows, projectWorkflows, workflowRepositoryPresets(cfg)...)
		srv.SetReviewMaxReentries(func() int { return cfg.ReviewPasses.MaxReentries })
		srv.SetBuiltInWorkflows(service.BuiltInWorkflows()...)
		srv.SetReflectionWorkflowService(workflowSvc)
		triggerCoordinator = buildWorkflowTriggerCoordinator(db, workflowSvc, cfg, bus)
		startLearningMigration(cfg, db, triggerCoordinator)
		srv.SetWorkflowTriggerCoordinator(triggerCoordinator)
	} else {
		log.Printf("workflows: %v", workflowErr)
	}
	approvalsRT := startApprovals(context.Background(), cfg, db, bus, agentSvc)
	approvalsRT.giveRepositories(repos, repoPresets)
	sessionHistory := newSessionHistory(cfg, db)
	srv.SetReviewAuthors(reviewAuthors(cfg, db))
	grantWorkflowBranches(workflowSvc, approvalsRT)
	approvalsRT.compareRuns(workflowSvc)
	approvalsRT.sweepSessionHistory(sessionHistory)
	approvalsRT.recoverSessionHistory(sessionHistory, bus)
	approvalsRT.captureConversationText(db, bus, agentSvc)
	approvalsRT.trackAgentBranches(db, prSvc)
	defer approvalsRT.stop()
	// Only now can workflows launch agents: they have the broker, the
	// credential channels and their branch grants (LEG-668).
	defer startWorkflowLoops(triggerCoordinator, workflowSvc, bus)()
	if graph := agentGraphFor(db, agentSvc, workflowSvc); graph != nil {
		srv.SetAgentGraphService(graph)
	}
	srv.SetAgentLoadService(service.NewAgentLoadService(service.AgentLoadOptions{Store: db}))
	defer approvalsRT.compactWaits(workflowSvc)()
	approvalsRT.attach(srv)
	updates := newUpdateService(cfg, db, bus, agentSvc, serveRestarter())
	serveReviewPrompt := newReviewPrompt(cfg, db, workflowSvc)
	serveAttention := wireAttention(context.Background(), db, bus, srv, planSvc, reviewSvc, agentSvc, workflowSvc, approvalsRT, updates, mainSide, serveReviewPrompt, triggerCoordinator)
	defer startMQTT(cfg, db, bus, agentSvc, serveAttention, approvalsRT)()
	defer startChatBots(cfg, db, triggerCoordinator)()
	srv.SetSettingsService(wireSettings(db, bus, serveAttention))
	srv.SetSettingsMover(settingsMover(db), restartAll)
	serveReeve := wireReeve(srv, db, agentSvc, bus, approvalsRT.approvals)
	wireReeveVoice(srv, cfg, db, serveReeve, agentSvc, newVoiceService(cfg, tmuxMgr, agentSvc))
	wireReevePeers(srv, cfg, db, serveReeve, serveAttention)
	srv.SetReeveRules(reeveRules(db, approvalsRT.approvals))
	wireReeveEngram(srv, db, approvalsRT.approvals)
	srv.SetReeveChangeSets(processChangeSets)
	wireReeveWatches(srv)
	srv.SetReeveSecrets(processSecrets)
	srv.SetSettingsImporter(processChangeSets)
	wireUpdates(srv, updates)
	srv.SetRestarter(restartAll)
	srv.SetMacros(cfg.Macros)
	srv.SetReviewEngine(reviewEngineStatus(cfg))
	srv.SetMacroService(macrosFor(db, agentSvc))
	srv.SetGroupDefaults(cfg.Groups.Defaults)
	srv.SetTerminalAttacher(terminalAttacher(tmuxMgr))
	srv.SetSandboxEnabled(cfg.Agents.Sandbox.Enabled)
	srv.SetSandboxDockerEnabled(cfg.Agents.Sandbox.Docker.Enabled)
	srv.SetFreshClonesEnabled(cfg.RepositoryCache.Enabled)
	srv.SetNtfyConfigured(cfg.Notifications.Ntfy.Topic != "")
	srvWindow, srvBuckets := resolveSparklineWindow(cfg)
	srv.SetSparklineWindow(srvWindow, srvBuckets)

	// Configure TLS.
	certFile, keyFile, caCertFile := resolveTLS(cfg)
	if certFile != "" && keyFile != "" {
		srv.SetTLS(certFile, keyFile)
	}
	if caCertFile != "" {
		srv.SetCACertPath(caCertFile)
	}

	// Auth token — auto-generated on first run.
	dataDir := config.ResolveDataDir(cfg)
	if token, err := auth.EnsureToken(dataDir); err != nil {
		log.Printf("auth: %v (web UI will run without auth)", err)
	} else {
		srv.SetAuthToken(token)
	}
	pairing := wirePairing(srv, cfg, db, caCertFile, port, mainSide)
	wireSetupChecklist(srv, cfg, db, doctorReports, repoPresets, pairing)

	// IPC server for receiving CLI→web updates.
	socketPath := ipc.SocketPath()
	// A newer Legato about to migrate the database asks serve to exit.
	upgradeExit := onUpgradeExit(dataDir, os.Getpid(), store.SupportedSchema(), serveExitForUpgrade(func() { _ = syscall.Kill(os.Getpid(), syscall.SIGTERM) }, &restartRequested))
	hearWorkItems := workItemsHearer(db, bus)
	ipcSrv, ipcErr := ipc.NewServer(socketPath, func(msg ipc.Message) {
		if upgradeExit(msg) || hearWorkItems(msg) {
			return
		}
		if isRestartFor(msg, config.ResolveConfigPath()) {
			prepareRestart(restartRollback(cfg, db), "restart")
			requestRestart()
			return
		}
		handleServeIPCMessage(msg, bus, srv)
	})
	if ipcErr == nil {
		defer ipcSrv.Close()
	}

	// Handle SIGINT/SIGTERM with a bounded graceful HTTP shutdown.
	sigCh := make(chan os.Signal, 1)
	signal.Notify(sigCh, syscall.SIGINT, syscall.SIGTERM)
	defer signal.Stop(sigCh)
	go func() {
		<-sigCh
		fmt.Println("\nShutting down...")
		if err := stopWithTimeout(applicationShutdownTimeout, srv.Stop); err != nil {
			fmt.Fprintf(os.Stderr, "server shutdown: %v\n", err)
		}
	}()

	if swarmSvc != nil {
		swarmStop := swarmSvc.StartEventLoop(context.Background())
		defer swarmStop()
	}
	srv.StartSwarmEvents()
	srv.StartAgentLifecycleEvents()
	srv.StartChimeraDiscoveryEvents()
	srv.StartReviewEvents()
	srv.StartWorkflowEvents()
	srv.StartPlanEvents()
	srv.StartBoardEvents()
	srv.StartLearningEvents()
	defer wireAgentUI(srv, cfg, db, bus)()
	wireWorkStages(srv, db, bus)
	wireSessionHistory(srv, cfg, db, agentSvc, boardSvc, serveReeve)
	serveIntegrations := integrationDeps{cfg: cfg, db: db, bus: bus, agents: agentSvc, board: boardSvc, approvals: approvalsRT, repos: repos, workflows: workflowSvc, reviewPrompt: serveReviewPrompt, prs: prSvc}
	serveIntegrations.engine = startReviewEngine(serveIntegrations)
	defer serveIntegrations.engine.stop()
	defer wireIntegrations(srv, serveIntegrations)()
	srv.SetDirectoryService(configuredDirectoryService(cfg, db, repoPresets))
	srv.SetResourceService(wiredResourceService(cfg, db, agentSvc))

	scheme := "http"
	if certFile != "" {
		scheme = "https"
	}
	approvalsRT.SetServerURL(scheme, port)
	go settleRestart(context.Background(), restartRollback(cfg, db), scheme+"://127.0.0.1:"+port+"/health")
	fmt.Printf("Legato web UI: %s://localhost:%s\n", scheme, port)
	if firstStart {
		// No prompts on a headless machine: the checks and a pairing
		// phrase, and the rest is finished in the web UI.
		report := processDoctor(cfg).Check(context.Background(), doctorConfigFor(cfg), false)
		_, address := webPairingAddress(cfg)
		headlessWelcome(os.Stdout, report, pairing.Open, address)
	}
	defer announceWebServer(cfg, port)()
	if err := srv.Start(); err != nil && err.Error() != "http: Server closed" {
		fmt.Fprintf(os.Stderr, "server: %v\n", err)
		return 1
	}
	if restartRequested.Load() {
		fmt.Println("Restarting on the update.")
		return exitRestart
	}
	return 0
}

func runTUI() int {
	cfg, err := loadConfig()
	if err != nil {
		fmt.Fprintf(os.Stderr, "config: %v\n", err)
		return 1
	}
	// The TUI owns its terminal: its log goes only to the log file.
	defer startLogFile(cfg, nil)()
	// Before anything else: a session started from here on, or by another
	// process reacting to this one's restart, loads this binary's hooks.
	installAgentMods(cfg, legatoBinary())

	db, err := openStore(cfg)
	if err != nil {
		fmt.Fprintf(os.Stderr, "database: %v\n", err)
		return 1
	}
	defer db.Close()
	// While the TUI runs, an upgrade waits for it to exit
	// (upgrade_restart.go).
	defer holdLegatoProcess(config.ResolveDataDir(cfg))()

	// First-run setup: seed columns if none exist
	mappings, err := db.ListColumnMappings(context.Background())
	if err != nil {
		fmt.Fprintf(os.Stderr, "checking columns: %v\n", err)
		return 1
	}
	// pairOnStart: setup was asked to pair a phone, which happens once the
	// web server below has started, before the TUI takes the terminal.
	pairOnStart := false
	// starterTask is the task setup made, which the board opens on.
	starterTask := ""
	if len(mappings) == 0 {
		// The guided setup. It never ends Legato: stopped at a failed
		// check, or failed, the board still opens.
		flow := setupFlow(cfg, db, os.Stdin, os.Stdout, true)
		if err := flow.Run(context.Background()); err != nil && !errors.Is(err, setup.ErrSetupStopped) {
			fmt.Fprintf(os.Stderr, "setup: %v\n", err)
		}
		pairOnStart = flow.PairOnStart
		starterTask = flow.StarterTask
		// Read the configuration again: setup saved settings in the
		// database.
		cfg, err = config.Load()
		if err != nil {
			fmt.Fprintf(os.Stderr, "config reload: %v\n", err)
			return 1
		}
		if err := service.ApplySettings(context.Background(), db, cfg, settingSecrets(cfg, db)); err != nil {
			log.Printf("settings: %v", err)
		}
	}

	workspaceDefaults, err := service.SeedAndResolveWorkspaceDefaults(context.Background(), db, cfg)
	if err != nil {
		fmt.Fprintf(os.Stderr, "workspaces: %v\n", err)
		return 1
	}

	bus := events.New()
	defer startServerThemeIPC(bus)()
	attachmentCache := attachments.NewCache(attachmentRoot(cfg), cfg.Jira.AttachmentMaxSizeBytes)
	boardSvc := service.NewBoardService(db, bus, attachmentCache)
	// The subscriptions' usage: served by the web server and the agents
	// view, read here only while this process holds usage.lock.
	subscriptionUsage := subscriptionUsageFor(cfg, db, bus)
	defer startSubscriptionUsage(cfg, subscriptionUsage, bus)()
	defer startTokenUsageCapture(cfg, db)()
	defer startManagedHooksBackstop(cfg, db)()

	// Start IPC server for CLI→TUI communication.
	// webSrv is set later if web.enabled — the closure captures the pointer.
	var webSrv *server.Server
	// stopAgentUI stops what the web server's agent UI started; nothing
	// until there is a web server.
	stopAgentUI := func() {}
	stopIntegrations := func() {}
	socketPath := ipc.SocketPath()
	// A newer Legato about to migrate the database asks the TUI to exit:
	// it says so and quits, once its program runs (below).
	var legatoUpdated atomic.Bool
	legatoUpdatedCh := make(chan struct{}, 1)
	upgradeExit := onUpgradeExit(config.ResolveDataDir(cfg), os.Getpid(), store.SupportedSchema(), func() {
		legatoUpdated.Store(true)
		legatoUpdatedCh <- struct{}{}
	})
	hearWorkItems := workItemsHearer(db, bus)
	ipcServer, ipcErr := ipc.NewServer(socketPath, func(msg ipc.Message) {
		if upgradeExit(msg) || hearWorkItems(msg) {
			return
		}
		if isRestartFor(msg, config.ResolveConfigPath()) {
			prepareRestart(restartRollback(cfg, db), "restart")
			requestRestart()
			return
		}
		var wn webNotifier
		if webSrv != nil {
			wn = webSrv
		}
		handleIPCMessage(msg, bus, wn)
	})
	if ipcErr == nil {
		defer ipcServer.Close()
	}

	// Set up ticket sync if a provider is configured: an initial sync, then
	// the periodic scheduler.
	syncSvc := newTicketSync(cfg, db, bus, attachmentCache)
	if syncSvc != nil {
		go syncSvc.Sync(context.Background())
		stopSync := syncSvc.StartScheduler(context.Background())
		defer stopSync()
	}

	// Set up read-only GitHub PR tracking when authentication is available.
	prSvc, stopPR, ghErr := startPRTrackingRuntime(context.Background(), cfg, db, bus)
	if ghErr == nil {
		defer stopPR()
	}

	// This Legato as a main: its workers and the live connection to each
	// one holding away tasks; a manual sync pulls them too.
	mainSide := startMainHandoffs(cfg, db, bus)
	defer mainSide.stop()
	mainSide.trackAwayPRs(prSvc)
	providerSync := service.NewProviderSyncService(syncSvc, prSvc, service.SyncWorkersToo(mainSide.connections))

	// Set up agent service (tmux may not be installed — that's OK, agent features just won't work)
	var agentSvc service.AgentService
	var tmuxMgr service.TmuxManager
	wd, _ := os.Getwd()
	escapeKey := cfg.Agents.EscapeKey
	if escapeKey == "" {
		escapeKey = "ctrl+]"
	}
	if mgr, tmuxErr := tmux.New(tmux.Options{EscapeKey: tmuxEscapeKey(escapeKey)}); tmuxErr == nil {
		tmuxMgr = mgr

		legatoBin, binErr := os.Executable()
		if binErr != nil {
			legatoBin = "legato"
		}
		defaultAdapter, adapters := configuredAdapters(cfg, legatoBin)
		var notifier service.Notifier
		if cfg.Notifications.Ntfy.Topic != "" {
			notifier = service.NewNtfyNotifier(cfg.Notifications.Ntfy.URL, cfg.Notifications.Ntfy.Topic, cfg.Notifications.Ntfy.Token)
		}
		var osNotifier service.Notifier
		if cfg.Notifications.OS.Enabled {
			osNotifier = service.NewOSNotifier()
		}
		agentSvc = service.NewAgentService(db, tmuxMgr, wd, withUsageNewWork(service.AgentServiceOptions{
			ClaudeAccounts: cfg.ClaudeAccounts, AccountDataDir: config.ResolveDataDir(cfg), ClaudeManagedSettingsDir: claudeManagedSettingsDir(),
			ToolCheck:         processDoctor(cfg).SpawnCheck,
			Sandbox:           sandboxSettings(cfg),
			SandboxScratch:    sandboxScratch(cfg),
			Adapter:           defaultAdapter,
			Adapters:          adapters,
			SocketPath:        socketPath,
			TmuxOptions:       cfg.Agents.TmuxOptions,
			PRService:         prSvc,
			CheckoutInspector: checkoutInspector(),
			BinaryPath:        legatoBin,
			EventBus:          service.AgentDiedPublisher{Bus: bus},
			BriefKickoffDelay: time.Duration(cfg.Swarm.BriefKickoffDelayMs) * time.Millisecond,
			Notifier:          notifier, OSNotifier: osNotifier,
			LearningPromptProvider: learningPromptProvider(cfg, db, bus),
			LearningPromptMaxItems: cfg.Learning.PromptMaxItems, LearningPromptMaxBytes: cfg.Learning.PromptMaxBytes,
			DisablePeerAwareness: !cfg.Agents.PeerAwareness,
			PeerMessageSent:      peerMessageSent,
			ReeveWakes:           cfg.Reeve.Watch.Wake,
			ReviewsOff:           !cfg.Agents.Reviews,
			BriefDefault:         cfg.ReviewPasses.Brief,
			HasSkill:             agentHasSkill(cfg, db),
			RepositoryGuidance:   repositoryGuidance(cfg, db),
			PullRequestModes:     pullRequestModes(cfg, db),
			ReeveName:            reeveNameFor(db),
			RepositoryResources:  repositoryResources(cfg),
			Capabilities:         skillService(cfg, db),
			ManagedHooks:         managedHookService(cfg, db),
			CapabilityFolders:    capabilityFolders(cfg),
		}, db))
		sweepInterruptedAgents(agentSvc, configuredResourceService(cfg, db))
		recoverNativeEndpoints(agentSvc)
		wireTaskAgents(boardSvc, agentSvc)
		giveAgentsEngrams(agentSvc, db)
		giveAgentsWorkStages(agentSvc, db, bus)
	}
	// Without tmux nothing refuses to start: agents are off, and every
	// surface says why with the fix.
	agentsOff := ""
	if agentSvc == nil {
		agentsOff = agentsOffReason(context.Background(), cfg)
		log.Printf("%s", agentsOff)
	}

	// Transcription, shared by the TUI and its web server.
	voiceSvc := newVoiceService(cfg, tmuxMgr, agentSvc)

	icons := theme.NewIcons(cfg.Icons)
	editor := config.ResolveEditor(cfg)

	// Construct SwarmService before the optional web server.
	swarmCfg := service.SwarmConfig{
		MaxConcurrentAgents: cfg.Swarm.MaxConcurrentAgents,
		MaxSubtasksPerPlan:  cfg.Swarm.MaxSubtasksPerPlan,
		MaxStepsPerPlan:     cfg.Swarm.MaxStepsPerPlan,
		StrictScope:         cfg.Swarm.StrictScope,
		Conductor:           service.SwarmParticipantConfig{Agent: cfg.Swarm.Conductor.Agent, Model: cfg.Swarm.Conductor.Model, Account: cfg.Swarm.Conductor.Account},
		Worker:              service.SwarmParticipantConfig{Agent: cfg.Swarm.Worker.Agent, Model: cfg.Swarm.Worker.Model, Account: cfg.Swarm.Worker.Account},
		TierCatalog:         tierCatalog(cfg.Adapters),
		ValidateOptions:     buildValidateOptions(cfg),
	}
	// Without swarm.enabled there is no swarm service: the TUI hides the swarm
	// controls and the web server answers its swarm endpoints with 503.
	var swarmSvc service.SwarmService
	if cfg.Swarm.Enabled {
		swarmSvc = service.NewSwarmService(db, agentSvc, bus, swarmCfg, wd, attachmentCache)
		swarmStop := swarmSvc.StartEventLoop(context.Background())
		defer swarmStop()
	}

	reviewSvc := newReviewService(cfg, db, tmuxMgr, bus)
	planSvc := newPlanService(cfg, db, tmuxMgr, bus)
	if agentSvc != nil {
		planSvc.SetAgentService(agentSvc)
		reviewSvc.SetAgentService(agentSvc)
	}
	stopInteractionDelivery := planSvc.StartInteractionDelivery(context.Background(), 5*time.Second)
	defer stopInteractionDelivery()
	artifactSvc := service.NewArtifactService(db, planSvc, reviewSvc)

	// Build workflow service for both web and TUI attention producers.
	var tuiWorkflowSvc *service.WorkflowService
	var triggerCoordinator *service.WorkflowTriggerCoordinator
	repos := newRepositoryService(cfg, db)
	taskStacks := wireTaskStacks(db, bus, repos)
	giveAgentsRepositories(agentSvc, repos)
	repoPresets := newRepositoryPresetService(cfg, db, repos)
	provisioner := newCloneProvisioner(cfg, db, repoPresets)
	giveAgentsProvisioning(agentSvc, provisioner)
	if built, workflowErr := buildWorkflowService(db, cfg, workflowRuntimeOptions{Bus: bus, Board: boardSvc, Sync: syncSvc, Agents: agentSvc, PR: prSvc, PRErr: ghErr, WorkDir: wd, Repos: repos, Presets: repoPresets}); workflowErr == nil {
		tuiWorkflowSvc = built
		// A `legato serve` on the same database hosts the web UI while
		// the TUI runs: it hears of the TUI's own run changes by IPC.
		tuiWorkflowSvc.SetChangeListener(workflowChangeBroadcaster(func(msg ipc.Message) { go ipc.Broadcast(msg) }))
		triggerCoordinator = buildWorkflowTriggerCoordinator(db, tuiWorkflowSvc, cfg, bus)
		startLearningMigration(cfg, db, triggerCoordinator)
	} else {
		log.Printf("workflows: %v", workflowErr)
	}
	// One review prompt for the web server's Attention and the TUI's; the
	// web server's integrations give it the review-pass engine.
	reviewPrompt := newReviewPrompt(cfg, db, tuiWorkflowSvc)

	reportSvc := service.NewReportService(db)
	var worktreeSvc *service.WorktreeWorkflow
	if cfg.Worktrees.Yggdrasil.Enabled {
		worktreeSvc = service.NewWorktreeWorkflow(db, worktree.NewRunner("yg"), checkoutInspector())
	}

	// Approval requests, and the watcher that turns native agents' own
	// requests into them, whether or not the web server runs.
	approvalsRT := startApprovals(context.Background(), cfg, db, bus, agentSvc)
	approvalsRT.giveRepositories(repos, repoPresets)
	sessionHistory := newSessionHistory(cfg, db)
	tuiReviewAuthors := reviewAuthors(cfg, db)
	grantWorkflowBranches(tuiWorkflowSvc, approvalsRT)
	approvalsRT.compareRuns(tuiWorkflowSvc)
	approvalsRT.sweepSessionHistory(sessionHistory)
	approvalsRT.recoverSessionHistory(sessionHistory, bus)
	approvalsRT.captureConversationText(db, bus, agentSvc)
	approvalsRT.trackAgentBranches(db, prSvc)
	defer approvalsRT.stop()
	// Only now can workflows launch agents: they have the broker, the
	// credential channels and their branch grants (LEG-668).
	defer startWorkflowLoops(triggerCoordinator, tuiWorkflowSvc, bus)()
	defer approvalsRT.compactWaits(tuiWorkflowSvc)()
	// The review-pass engine, whether or not this TUI serves the web UI: it
	// ticks while the TUI serves the broker (spec LEG-559 D9).
	tuiReviewEngine := startReviewEngine(integrationDeps{cfg: cfg, db: db, bus: bus, agents: agentSvc, board: boardSvc, approvals: approvalsRT, repos: repos, workflows: tuiWorkflowSvc, reviewPrompt: reviewPrompt, prs: prSvc})
	defer tuiReviewEngine.stop()

	// Auto-start web server if configured and port is free.
	stopAnnouncing := func() {}
	if cfg.Web.Enabled {
		addr := ":" + cfg.Web.Port
		ln, listenErr := net.Listen("tcp", addr)
		if listenErr != nil {
			log.Printf("web: port %s unavailable: %v", cfg.Web.Port, listenErr)
		} else {
			webSrv = server.NewWithSwarm(boardSvc, agentSvc, tmuxMgr, ln.Addr().String(), swarmSvc, bus, wd)
			webSrv.SetAgentsOff(agentsOff)
			webDoctor := startDoctorReports(cfg)
			webSrv.SetDoctor(webDoctor)
			webSrv.SetWorkspaceDefaults(workspaceDefaults.Task, workspaceDefaults.Import)
			webSrv.SetHotReloadBuildTrigger(configuredHotReloadBuildTrigger())
			webSrv.SetReportService(reportSvc)
			webSrv.SetLearningService(configuredLearningService(cfg, db, bus, service.NewProjectIdentityResolver(checkoutInspector())))
			if worktreeSvc != nil {
				webSrv.SetWorktreeService(worktreeSvc)
			}
			webSrv.SetReviewService(reviewSvc)
			webSrv.SetPlanService(planSvc)
			sweepDocumentImages(planSvc, reviewSvc)
			webSrv.SetArtifactService(artifactSvc)
			if tuiWorkflowSvc != nil {
				globalWorkflows, projectWorkflows := workflowDirs()
				webSrv.SetWorkflowService(tuiWorkflowSvc, globalWorkflows, projectWorkflows, workflowRepositoryPresets(cfg)...)
				webSrv.SetReviewMaxReentries(func() int { return cfg.ReviewPasses.MaxReentries })
				webSrv.SetBuiltInWorkflows(service.BuiltInWorkflows()...)
				webSrv.SetReflectionWorkflowService(tuiWorkflowSvc)
				webSrv.SetWorkflowTriggerCoordinator(triggerCoordinator)
			}
			approvalsRT.attach(webSrv)
			updates := newUpdateService(cfg, db, bus, agentSvc, tuiRestarter())
			webReviewPrompt := reviewPrompt
			webAttention := wireAttention(context.Background(), db, bus, webSrv, planSvc, reviewSvc, agentSvc, tuiWorkflowSvc, approvalsRT, updates, mainSide, webReviewPrompt, triggerCoordinator)
			webSrv.SetSettingsService(wireSettings(db, bus, webAttention))
			webSrv.SetSettingsMover(settingsMover(db), restartAll)
			webReeve := wireReeve(webSrv, db, agentSvc, bus, approvalsRT.approvals)
			wireReeveVoice(webSrv, cfg, db, webReeve, agentSvc, voiceSvc)
			wireReevePeers(webSrv, cfg, db, webReeve, webAttention)
			webSrv.SetReeveRules(reeveRules(db, approvalsRT.approvals))
			wireReeveEngram(webSrv, db, approvalsRT.approvals)
			webSrv.SetReeveChangeSets(processChangeSets)
			wireReeveWatches(webSrv)
			webSrv.SetReeveSecrets(processSecrets)
			webSrv.SetSettingsImporter(processChangeSets)
			wireUpdates(webSrv, updates)
			webSrv.SetRestarter(restartAll)
			webSrv.SetMacros(cfg.Macros)
			webSrv.SetReviewEngine(reviewEngineStatus(cfg))
			webSrv.SetMacroService(macrosFor(db, agentSvc))
			webSrv.SetGroupDefaults(cfg.Groups.Defaults)
			webSrv.SetTerminalAttacher(terminalAttacher(tmuxMgr))
			webSrv.SetSandboxEnabled(cfg.Agents.Sandbox.Enabled)
			webSrv.SetSandboxDockerEnabled(cfg.Agents.Sandbox.Docker.Enabled)
			webSrv.SetFreshClonesEnabled(cfg.RepositoryCache.Enabled)
			webSrv.SetRepositoryPresetService(repoPresets)
			webSrv.SetRepositoryGuidanceService(repositoryGuidance(cfg, db))
			webSrv.SetSkillService(skillService(cfg, db))
			webSrv.SetManagedHookService(managedHookService(cfg, db))
			webSrv.SetTintService(service.NewTintService(service.StringSetting{Settings: settingsFor(db)}))
			defer wireServerTheme(webSrv, db, bus)()
			if subscriptionUsage != nil {
				webSrv.SetSubscriptionUsage(subscriptionUsage)
			}
			defer webSrv.StartSubscriptionUsageEvents(bus)()
			webSrv.SetTokenUsage(service.NewTokenUsageReports(db))
			webSrv.SetEngramService(engramsFor(db))
			webSrv.SetJobCloneService(repos)
			webSrv.SetCloneProvisionService(provisioner)
			webSrv.SetTaskStackService(taskStacks)
			webSrv.SetRelatedAgentsService(service.NewRelatedAgentsService(db))
			webSrv.SetReviewLoops(service.NewReviewLoopLookup(db))
			webSrv.SetReviewAuthors(tuiReviewAuthors)
			if graph := agentGraphFor(db, agentSvc, tuiWorkflowSvc); graph != nil {
				webSrv.SetAgentGraphService(graph)
			}
			webSrv.SetAgentLoadService(service.NewAgentLoadService(service.AgentLoadOptions{Store: db}))
			repos.SetCacheListener(webSrv.BroadcastRepositoryCache)
			webSrv.SetSyncService(syncSvc)
			webSrv.SetPRTrackingService(prSvc)
			webSrv.SetProviderSyncService(providerSync)
			webSrv.SetNtfyConfigured(cfg.Notifications.Ntfy.Topic != "")
			webWindow, webBuckets := resolveSparklineWindow(cfg)
			webSrv.SetSparklineWindow(webWindow, webBuckets)
			certFile, keyFile, caCertFile := resolveTLS(cfg)
			if certFile != "" && keyFile != "" {
				webSrv.SetTLS(certFile, keyFile)
			}
			if caCertFile != "" {
				webSrv.SetCACertPath(caCertFile)
			}
			if token, err := auth.EnsureToken(config.ResolveDataDir(cfg)); err == nil {
				webSrv.SetAuthToken(token)
			}
			if tcp, ok := ln.Addr().(*net.TCPAddr); ok {
				webPairing := wirePairing(webSrv, cfg, db, caCertFile, strconv.Itoa(tcp.Port), mainSide)
				wireSetupChecklist(webSrv, cfg, db, webDoctor, repoPresets, webPairing)
				scheme := "http"
				if certFile != "" {
					scheme = "https"
				}
				approvalsRT.SetServerURL(scheme, strconv.Itoa(tcp.Port))
			}
			webSrv.StartSwarmEvents()
			webSrv.StartAgentLifecycleEvents()
			webSrv.StartChimeraDiscoveryEvents()
			webSrv.StartReviewEvents()
			webSrv.StartWorkflowEvents()
			webSrv.StartPlanEvents()
			webSrv.StartBoardEvents()
			webSrv.StartLearningEvents()
			stopAgentUI = wireAgentUI(webSrv, cfg, db, bus)
			wireWorkStages(webSrv, db, bus)
			wireSessionHistory(webSrv, cfg, db, agentSvc, boardSvc, webReeve)
			stopIntegrations = wireIntegrations(webSrv, integrationDeps{cfg: cfg, db: db, bus: bus, agents: agentSvc, board: boardSvc, approvals: approvalsRT, repos: repos, workflows: tuiWorkflowSvc, reviewPrompt: webReviewPrompt, prs: prSvc, engine: tuiReviewEngine})
			webSrv.SetDirectoryService(configuredDirectoryService(cfg, db, repoPresets))
			webSrv.SetResourceService(wiredResourceService(cfg, db, agentSvc))
			go func() {
				if err := webSrv.Serve(ln); err != nil && err.Error() != "http: Server closed" {
					log.Printf("web server: %v", err)
				}
			}()
			if tcp, ok := ln.Addr().(*net.TCPAddr); ok {
				stopAnnouncing = announceWebServer(cfg, strconv.Itoa(tcp.Port))
			}
		}
	}

	// A restart that is pending is settled once this process is up: the web
	// server (when it runs) and the broker answering.
	tuiHealthURL := ""
	if webSrv != nil {
		scheme := "http"
		if tlsEnabled(cfg) {
			scheme = "https"
		}
		tuiHealthURL = scheme + "://127.0.0.1:" + cfg.Web.Port + "/health"
	}
	go settleRestart(context.Background(), restartRollback(cfg, db), tuiHealthURL)

	// Load workspaces for TUI
	workspaces, _ := boardSvc.ListWorkspaces(context.Background())

	app := tui.NewApp(boardSvc, syncSvc, agentSvc, prSvc, reportSvc, icons, bus, editor, workspaces, tmuxMgr, wd, swarmSvc, cfg.Macros, reviewSvc)
	app.SetClaudeAccounts(cfg.ClaudeAccounts)
	app.SetAgentsOff(agentsOff)
	app.SetStarterTask(starterTask)
	app.SetDirectoryService(configuredDirectoryService(cfg, db, repoPresets))
	tuiMacros := macrosFor(db, agentSvc)
	app.SetMacroSource(tuiMacros.Macros)
	app.SetMacroStarter(tuiMacros)
	app.SetEngramService(engramsFor(db))
	app.SetSandboxEnabled(cfg.Agents.Sandbox.Enabled)
	app.SetSandboxDockerEnabled(cfg.Agents.Sandbox.Docker.Enabled)
	app.SetResourceService(configuredResourceService(cfg, db))
	app.SetProviderSyncService(providerSync)
	app.SetWorkspaceDefaults(workspaceDefaults.Task, workspaceDefaults.Import)
	app.SetPlanService(planSvc)
	attentionSvc := service.NewAttentionService(db, bus)
	registerNativeSecurityAttention(attentionSvc, db)
	registerUsageAttention(attentionSvc, db)
	if planSvc != nil {
		planAdapter := service.NewPlanAttentionAdapter(planSvc)
		_ = attentionSvc.RegisterProducerWithEvents(planAdapter, events.EventPlanChanged)
		_ = attentionSvc.RegisterHandler(planAdapter.Producer(), planAdapter)
	}
	if reviewSvc != nil {
		reviewAdapter := service.NewReviewAttentionAdapter(reviewSvc)
		_ = attentionSvc.RegisterProducerWithEvents(reviewAdapter, events.EventReviewChanged)
	}
	prAttentionAdapter := service.NewPRAttentionAdapter(db)
	_ = attentionSvc.RegisterProducerWithEvents(prAttentionAdapter, events.EventPRStatusUpdated)
	registerInterruptedAttention(attentionSvc, agentSvc)
	if agentSvc != nil {
		agentAttentionAdapter := service.NewAgentAttentionAdapter(agentSvc)
		_ = attentionSvc.RegisterProducerWithEvents(agentAttentionAdapter, events.EventAgentActivityChanged, events.EventAgentStarted, events.EventAgentDied, events.EventAgentCompleted)
	}
	if tuiWorkflowSvc != nil {
		workflowAdapter := service.NewWorkflowAttentionAdapter(tuiWorkflowSvc)
		_ = attentionSvc.RegisterProducerWithEvents(workflowAdapter, service.WorkflowAttentionEvents...)
		_ = attentionSvc.RegisterHandler(workflowAdapter.Producer(), workflowAdapter)
	}
	if tuiWorkflowSvc != nil {
		launcher := service.NewTaskWorkflowLauncher(db, tuiWorkflowSvc, workflowDiscoveryProvider(cfg, db))
		// Review passes are offered only while a Legato on the data folder
		// runs the review engine.
		launcher.SetReviewEngine(reviewEngineStatus(cfg))
		launcher.SetReviewAuthors(tuiReviewAuthors)
		app.SetTaskWorkflowLauncher(launcher)
		// A card's running review loop opens in the web UI.
		app.SetWebURL(localWebURL(cfg))
	}
	if triggerCoordinator != nil {
		triggerAdapter := service.NewWorkflowTriggerAttentionAdapter(triggerCoordinator, db)
		_ = attentionSvc.RegisterProducerWithEvents(triggerAdapter, events.EventWorkflowTriggerChanged)
		_ = attentionSvc.RegisterHandler(triggerAdapter.Producer(), triggerAdapter)
		app.SetWorkflowTriggerCoordinator(triggerCoordinator, workflowRepositoryPresets(cfg))
	}
	registerApprovalAttention(attentionSvc, approvalsRT)
	registerReviewPrompt(attentionSvc, reviewPrompt)
	_ = attentionSvc.RegisterProducer(service.NewRestartAttentionAdapter(db))
	_ = attentionSvc.RegisterProducerWithEvents(engramAttention(db), events.EventAgentStarted, events.EventAgentDied, events.EventAgentCompleted)
	_ = attentionSvc.RegisterProducerWithEvents(managedHookAttention(cfg, db), service.ManagedHookAttentionEvents...)
	_ = attentionSvc.RegisterProducerWithEvents(service.NewCredentialSocketAttentionAdapter(db), credentialSocketAttentionEvents...)
	_ = registerOperatorItemsAttention(attentionSvc, db, agentSvc)
	if webSrv == nil {
		wireSettings(db, bus, nil)
	}
	registerSettingsAttention(attentionSvc, settingsFor(db))
	// Away tasks and workers that need this main; their actions are the
	// web UI's.
	mainSide.registerAttention(attentionSvc, cfg, approvalsRT.serverURL())
	attentionSvc.StartEventReconciliation(context.Background())
	attentionSvc.StartSweep(context.Background(), service.AttentionSweepInterval)
	if err := attentionSvc.ReconcileAll(context.Background()); err != nil {
		log.Printf("attention: startup reconciliation: %v", err)
	} else if counts, err := attentionSvc.CountsBySignal(context.Background()); err != nil {
		log.Printf("attention: startup signal counts: %v", err)
	} else {
		log.Printf("attention: startup signal counts: %v", counts)
	}
	app.SetAttentionService(attentionSvc)
	defer startMQTT(cfg, db, bus, agentSvc, attentionSvc, approvalsRT)()
	defer startChatBots(cfg, db, triggerCoordinator)()
	app.SetApprovalService(approvalsRT.approvals)
	// The TUI cannot draw what agents show through their Legato tools; it
	// counts it and links to the web UI.
	app.SetAgentUIService(service.NewAgentUIService(db, bus, service.AgentUIOptions{}), localWebURL(cfg))
	app.SetGroupDefaults(cfg.Groups.Defaults)
	app.SetTaskChangedNotifier(func(taskID string) {
		ipc.Broadcast(ipc.Message{Type: "task_update", TaskID: taskID})
	})
	// R opens the Reeve; a in the agents view asks it about an agent.
	reeve := newReeveService(db, agentSvc, webSrv, approvalsRT.approvals)
	if reeve != nil {
		app.SetReeve(reeve)
	}
	// H in the agents view lists the session history and restores from it.
	app.SetSessionHistory(restorableSessionHistory(cfg, db, agentSvc, boardSvc, reeve))
	if cfg.Manticore.URL != "" {
		// The instance that records the agents' usage can also say how much
		// it has recorded.
		app.SetUsageService(service.NewUsageService(manticore.New(cfg.Manticore.URL)))
	}
	if subscriptionUsage != nil {
		// The subscriptions' usage, as the process that polls last kept it.
		app.SetSubscriptionUsage(subscriptionUsage)
	}
	if worktreeSvc != nil {
		app.SetWorktreeService(worktreeSvc)
	}
	appWindow, appBuckets := resolveSparklineWindow(cfg)
	app.SetSparklineWindow(appWindow, appBuckets)
	app.SetNtfyConfigured(cfg.Notifications.Ntfy.Topic != "")

	// Voice dictation: the same service (made with the web server above)
	// serves the TUI (recorder-based) and web (PCM-based) paths.
	if voiceSvc != nil {
		app.SetVoiceService(voiceSvc, cfg.Voice.AutoSend, cfg.Voice.MicDevice)
	}

	// If the web server was auto-started, tell the TUI to show the indicator.
	if webSrv != nil {
		app.SetWebServerRunning(cfg.Web.Port)
	}
	if pairOnStart {
		if webSrv == nil {
			fmt.Fprintln(os.Stdout, "The web server did not start, so no phone was paired. Later: legato pair.")
		} else if err := pairPhoneHere(context.Background(), cfg, os.Stdout); err != nil {
			fmt.Fprintf(os.Stdout, "Pairing: %v\n", err)
		}
	}

	p := tea.NewProgram(app, tea.WithAltScreen(), tea.WithoutSignalHandler())
	programDone := make(chan struct{})
	go func() {
		select {
		case <-legatoUpdatedCh:
			p.Send(tui.LegatoUpdatedMsg{})
		case <-programDone:
		}
	}()
	err = runProgram(p, nil)
	close(programDone)
	if legatoUpdated.Load() {
		// The alt screen is gone: say it again where the operator sees it.
		fmt.Println(tui.LegatoUpdatedNotice)
	}
	if err != nil {
		fmt.Fprintf(os.Stderr, "error: %v\n", err)
		return 1
	}

	// Shut down the web server so the process can exit cleanly.
	stopAnnouncing()
	stopAgentUI()
	stopIntegrations()
	if webSrv != nil {
		if err := stopWithTimeout(applicationShutdownTimeout, webSrv.Stop); err != nil {
			fmt.Fprintf(os.Stderr, "web server shutdown: %v\n", err)
		}
	}

	return 0
}

// tmuxEscapeKey converts config format "ctrl+]" to tmux format "C-]".
func tmuxEscapeKey(key string) string {
	if len(key) > 5 && key[:5] == "ctrl+" {
		return "C-" + key[5:]
	}
	return key
}

// resolveSparklineWindow parses cfg.Agents.SparklineWindow. Invalid or empty
// values fall back to 10 minutes / 10 buckets.
func resolveSparklineWindow(cfg *config.Config) (time.Duration, int) {
	window := 10 * time.Minute
	if cfg.Agents.SparklineWindow != "" {
		if d, err := time.ParseDuration(cfg.Agents.SparklineWindow); err == nil && d > 0 {
			window = d
		}
	}
	return window, 10
}

// resolveTLS returns cert/key/CA paths. Explicit config takes priority;
// otherwise auto-generates self-signed certs in the data directory.
func resolveTLS(cfg *config.Config) (certFile, keyFile, caCertFile string) {
	if cfg.Web.TLS.Cert != "" && cfg.Web.TLS.Key != "" {
		return cfg.Web.TLS.Cert, cfg.Web.TLS.Key, ""
	}
	if !tlsEnabled(cfg) {
		return "", "", ""
	}

	// Auto-generate self-signed certs.
	dataDir := resolveDataDir(cfg)
	var extraDNS []string
	if cfg.Web.TLS.Hostname != "" {
		extraDNS = append(extraDNS, cfg.Web.TLS.Hostname)
	}
	paths, err := certs.EnsureCerts(dataDir, extraDNS...)
	if err != nil {
		log.Printf("tls: auto-cert generation failed: %v", err)
		return "", "", ""
	}
	log.Printf("tls: using auto-generated certs (install CA on devices: %s)", paths.CACert)
	return paths.ServerCert, paths.ServerKey, paths.CACert
}

func tlsEnabled(cfg *config.Config) bool {
	return cfg.Web.TLS.Enabled || (cfg.Web.TLS.Cert != "" && cfg.Web.TLS.Key != "")
}

func resolveDataDir(cfg *config.Config) string {
	return config.ResolveDataDir(cfg)
}

// buildAdapterRoleOverrides extracts the role overrides for a specific adapter
// from cfg.Swarm.Prompts. Returns nil when no overrides apply.
//
// Config layout: swarm.prompts.<role>.<adapter> = "<prompt text>".
func buildAdapterRoleOverrides(cfg *config.Config, adapterName string) hooks.RolePromptOverrides {
	if cfg == nil || len(cfg.Swarm.Prompts) == 0 {
		return nil
	}
	out := hooks.RolePromptOverrides{}
	for role, byAdapter := range cfg.Swarm.Prompts {
		if prompt, ok := byAdapter[adapterName]; ok && prompt != "" {
			out[role] = prompt
		}
	}
	if len(out) == 0 {
		return nil
	}
	return out
}

// adapterTiersRegistry projects the user's adapter tier config into the
// name-set form ValidatePlan expects. Returns nil when no adapter has any
// tiers configured (signals "tier check disabled" to the validator).
func adapterTiersRegistry(adapters map[string]config.AdapterConfig) map[string]map[string]struct{} {
	if len(adapters) == 0 {
		return nil
	}
	out := make(map[string]map[string]struct{}, len(adapters))
	for name, ac := range adapters {
		if len(ac.Tiers) == 0 {
			continue
		}
		set := make(map[string]struct{}, len(ac.Tiers))
		for tier := range ac.Tiers {
			set[tier] = struct{}{}
		}
		out[name] = set
	}
	if len(out) == 0 {
		return nil
	}
	return out
}

// adapterTierLaunchArgs extracts the per-tier launch_args slices for one
// adapter, formatted for hooks.{ClaudeCode,Chimera}Adapter.SetTiers.
func adapterTierLaunchArgs(ac config.AdapterConfig) map[string][]string {
	if len(ac.Tiers) == 0 {
		return nil
	}
	out := make(map[string][]string, len(ac.Tiers))
	for name, tier := range ac.Tiers {
		out[name] = append([]string(nil), tier.LaunchArgs...)
	}
	return out
}

// buildValidateOptions assembles the swarm.ValidateOptions used by both
// `legato swarm propose-plan` (CLI guard) and `SwarmService.ApplyApprovedPlan`
// (defensive re-validation for the TUI/web edit-and-approve path). Reuses
// the same registered-adapter list legato exposes elsewhere so the two paths
// can never disagree about which agent names are valid.
func buildValidateOptions(cfg *config.Config) swarm.ValidateOptions {
	opts := swarm.ValidateOptions{
		RegisteredAdapters: []string{"claude-code", "chimera", "codex"},
	}
	if cfg == nil {
		return opts
	}
	opts.AdapterTiers = adapterTiersRegistry(cfg.Adapters)
	opts.DefaultAgent = cfg.Swarm.Worker.Agent
	if opts.DefaultAgent == "" {
		opts.DefaultAgent = "claude-code"
	}
	if cfg.Swarm.MaxSubtasksPerPlan > 0 {
		opts.MaxSubtasks = cfg.Swarm.MaxSubtasksPerPlan
	} else {
		opts.MaxSubtasks = 10
	}
	if cfg.Swarm.MaxStepsPerPlan > 0 {
		opts.MaxSteps = cfg.Swarm.MaxStepsPerPlan
	} else {
		opts.MaxSteps = 10
	}
	return opts
}

// tierCatalog projects the user's tier config into the adapter→tier→description
// shape SwarmService uses to render the conductor brief.
func tierCatalog(adapters map[string]config.AdapterConfig) map[string]map[string]string {
	if len(adapters) == 0 {
		return nil
	}
	out := make(map[string]map[string]string, len(adapters))
	for name, ac := range adapters {
		if len(ac.Tiers) == 0 {
			continue
		}
		descs := make(map[string]string, len(ac.Tiers))
		for tier, tc := range ac.Tiers {
			descs[tier] = tc.Description
		}
		out[name] = descs
	}
	if len(out) == 0 {
		return nil
	}
	return out
}

// runSwarmCmd dispatches to the conductor and worker swarm subcommands.
func runSwarmCmd(args []string) int {
	if len(args) == 0 {
		swarmUsage()
		return 1
	}
	jsonMode := false
	filtered := make([]string, 0, len(args))
	for _, arg := range args {
		if arg == "--json" {
			if jsonMode {
				return renderCommandError("swarm."+args[0], usageError("duplicate_flag", "flag --json may only be specified once"), true)
			}
			jsonMode = true
			continue
		}
		filtered = append(filtered, arg)
	}
	args = filtered
	if len(args) == 0 {
		return renderCommandError("swarm", usageError("missing_argument", "swarm command is required"), jsonMode)
	}
	swarmJSONMode = jsonMode
	defer func() { swarmJSONMode = false }()
	verb := args[0]
	code := runSwarmVerb(verb, args[1:])
	if code == 0 && jsonMode && verb != "validate-plan" && verb != "status" && verb != "inbox" {
		return writeCommandSuccess("swarm."+verb, map[string]any{"status": "ok"}, "", true)
	}
	return code
}

var swarmJSONMode bool

func runSwarmVerb(verb string, args []string) int {
	switch verb {
	// Conductor verbs (callable from any context, but conventionally the
	// conductor is the only delegator).
	case "validate-plan":
		return runSwarmValidatePlan(args)
	case "create":
		return runSwarmCreate(args)
	case "propose-plan":
		return runSwarmProposePlan(args)
	case "cancel":
		return runSwarmCancel(args)
	case "extend-plan":
		return runSwarmExtendPlan(args)
	case "dispatch":
		return runSwarmDispatch(args)
	case "message":
		return runSwarmMessage(args)
	case "broadcast":
		return runSwarmBroadcast(args)
	case "close":
		return runSwarmClose(args)
	case "finish":
		return runSwarmFinish(args)
	// Worker verbs (callable from any context — workers self-identify by
	case "next-step":
		return runSwarmNextStep(args)
	// LEGATO_AGENT_ROLE; the verb itself doesn't enforce caller identity).
	case "progress":
		return runSwarmProgress(args)
	case "question":
		return runSwarmQuestion(args)
	case "built":
		return runSwarmBuilt(args)
	// Read-only.
	case "status":
		return runSwarmStatus(args)
	case "inbox":
		return runSwarmInbox(args)
	default:
		fmt.Fprintf(os.Stderr, "unknown swarm subcommand: %s\n", verb)
		swarmUsage()
		return 1
	}
}

func swarmUsage() {
	fmt.Fprintln(os.Stderr, `usage: legato swarm <verb> [args]

Conductor verbs:
  create "<goal>" [--working-dir DIR]
  validate-plan <plan-file>
  propose-plan <plan-file> [--auto-approve] [--timeout 5m]
  extend-plan <plan-file> [--auto-approve] [--timeout 5m]
  cancel <parent-id>
  dispatch <subtask-id>
  message <subtask-id> "<text>" [--urgent]
  broadcast <parent-id> "<text>" [--urgent]
  close <subtask-id>
  finish <parent-id> "<summary>"
  next-step <parent-id>

Worker verbs:
  progress <subtask-id> "<text>"
  question <subtask-id> "<text>"
  built <subtask-id>

Read-only:
  status <parent-id>
  inbox <parent-id>`)
}

// loadSwarmServiceForCLI builds a SwarmService backed by a real tmux Manager.
// CLI swarm verbs need a real tmux because they may dispatch agents (which
// requires creating sessions) or send-keys to live workers/conductor.
func loadSwarmServiceForCLI() (service.SwarmService, *store.Store, int) {
	cfg, err := config.Load()
	if err != nil {
		fmt.Fprintf(os.Stderr, "config: %v\n", err)
		return nil, nil, 1
	}
	if !cfg.Swarm.Enabled {
		fmt.Fprintln(os.Stderr, "error: swarm is disabled; set swarm.enabled: true in config.yaml to use it")
		return nil, nil, 1
	}
	db, err := openStore(cfg)
	if err != nil {
		fmt.Fprintf(os.Stderr, "database: %v\n", err)
		return nil, nil, 1
	}
	wd, _ := os.Getwd()

	// Real tmux required for swarm CLI ops. If unavailable, error fast.
	tmuxMgr, tmuxErr := tmux.New(tmux.Options{})
	if tmuxErr != nil {
		fmt.Fprintf(os.Stderr, "tmux: %v\n", tmuxErr)
		db.Close()
		return nil, nil, 1
	}

	bus := events.New()
	legatoBin, _ := os.Executable()
	if legatoBin == "" {
		legatoBin = "legato"
	}
	defaultAdapter, adapters := configuredAdapters(cfg, legatoBin)
	agents := service.NewAgentService(db, tmuxMgr, wd, service.AgentServiceOptions{
		ClaudeAccounts: cfg.ClaudeAccounts, AccountDataDir: config.ResolveDataDir(cfg), ClaudeManagedSettingsDir: claudeManagedSettingsDir(),
		ToolCheck:              processDoctor(cfg).SpawnCheck,
		Sandbox:                sandboxSettings(cfg),
		SandboxScratch:         sandboxScratch(cfg),
		Adapter:                defaultAdapter,
		Adapters:               adapters,
		EventBus:               service.AgentDiedPublisher{Bus: bus},
		BriefKickoffDelay:      time.Duration(cfg.Swarm.BriefKickoffDelayMs) * time.Millisecond,
		LearningPromptProvider: learningPromptProvider(cfg, db, bus),
		LearningPromptMaxItems: cfg.Learning.PromptMaxItems, LearningPromptMaxBytes: cfg.Learning.PromptMaxBytes,
		DisablePeerAwareness: !cfg.Agents.PeerAwareness,
		PeerMessageSent:      peerMessageSent,
		ReeveWakes:           cfg.Reeve.Watch.Wake,
		ReviewsOff:           !cfg.Agents.Reviews,
		BriefDefault:         cfg.ReviewPasses.Brief,
		HasSkill:             agentHasSkill(cfg, db),
		RepositoryGuidance:   repositoryGuidance(cfg, db),
		PullRequestModes:     pullRequestModes(cfg, db),
		RepositoryResources:  repositoryResources(cfg),
		Capabilities:         skillService(cfg, db),
		ManagedHooks:         managedHookService(cfg, db),
		CapabilityFolders:    capabilityFolders(cfg),
	})
	attachCredentialChannels(cfg, db, agents)
	giveSessionsHostBroker(agents, db)

	swCfg := service.SwarmConfig{
		MaxConcurrentAgents: cfg.Swarm.MaxConcurrentAgents,
		MaxSubtasksPerPlan:  cfg.Swarm.MaxSubtasksPerPlan,
		MaxStepsPerPlan:     cfg.Swarm.MaxStepsPerPlan,
		StrictScope:         cfg.Swarm.StrictScope,
		Conductor:           service.SwarmParticipantConfig{Agent: cfg.Swarm.Conductor.Agent, Model: cfg.Swarm.Conductor.Model, Account: cfg.Swarm.Conductor.Account},
		Worker:              service.SwarmParticipantConfig{Agent: cfg.Swarm.Worker.Agent, Model: cfg.Swarm.Worker.Model, Account: cfg.Swarm.Worker.Account},
		TierCatalog:         tierCatalog(cfg.Adapters),
		ValidateOptions:     buildValidateOptions(cfg),
	}
	sw := service.NewSwarmService(db, agents, bus, swCfg, wd)
	return sw, db, 0
}

func runSwarmValidatePlan(args []string) int {
	if len(args) != 1 {
		fmt.Fprintln(os.Stderr, "usage: legato swarm validate-plan <plan-file>")
		return 1
	}
	cfg, err := config.Load()
	if err != nil {
		fmt.Fprintf(os.Stderr, "config: %v\n", err)
		return 1
	}
	result, err := cli.SwarmValidatePlan(args[0], buildValidateOptions(cfg))
	if err != nil {
		fmt.Fprintf(os.Stderr, "error: %v\n", err)
		return 1
	}
	data, merr := json.Marshal(result)
	if merr != nil {
		fmt.Fprintf(os.Stderr, "marshal result: %v\n", merr)
		return 1
	}
	fmt.Println(string(data))
	if !result.Valid {
		return 2
	}
	return 0
}

func runSwarmCreate(args []string) int {
	goal, workingDir, err := parseSwarmCreateArgs(args)
	if err != nil {
		fmt.Fprintln(os.Stderr, "usage: legato swarm create \"<goal>\" [--working-dir DIR]")
		fmt.Fprintf(os.Stderr, "error: %v\n", err)
		return 1
	}
	taskID := os.Getenv("LEGATO_TASK_ID")
	if taskID == "" {
		fmt.Fprintln(os.Stderr, "error: legato swarm create must be run from an existing Legato agent session (LEGATO_TASK_ID is not set)")
		return 1
	}
	if workingDir == "" {
		wd, err := os.Getwd()
		if err != nil {
			fmt.Fprintf(os.Stderr, "working directory: %v\n", err)
			return 1
		}
		workingDir = wd
	}

	sw, db, code := loadSwarmServiceForCLI()
	if code != 0 {
		return code
	}
	defer db.Close()
	if err := cli.SwarmCreate(sw, taskID, goal, workingDir); err != nil {
		fmt.Fprintf(os.Stderr, "error: %v\n", err)
		return 1
	}
	if !swarmJSONMode {
		fmt.Printf("created adhoc swarm %s\n", taskID)
	}
	return 0
}

func runSwarmProposePlan(args []string) int {
	parsed, parseErr := parseCommandArgs(args, commandFlagSpecs("swarm", "propose-plan"))
	if parseErr != nil || len(parsed.Positionals) != 1 {
		fmt.Fprintln(os.Stderr, "usage: legato swarm propose-plan <plan-file> [--auto-approve] [--timeout 5m]")
		if parseErr != nil {
			fmt.Fprintf(os.Stderr, "error: %v\n", parseErr)
		}
		return exitUsage
	}
	planPath := parsed.Positionals[0]
	autoApprove := parsed.Present["auto-approve"]
	var timeout time.Duration
	if parsed.Present["timeout"] {
		var err error
		timeout, err = time.ParseDuration(parsed.Values["timeout"])
		if err != nil {
			fmt.Fprintf(os.Stderr, "error: invalid timeout: %v\n", err)
			return exitUsage
		}
	}
	sw, db, code := loadSwarmServiceForCLI()
	if code != 0 {
		return code
	}
	defer db.Close()

	cfg, _ := config.Load()
	if err := cli.SwarmProposePlan(sw, planPath, autoApprove, timeout, buildValidateOptions(cfg)); err != nil {
		fmt.Fprintf(os.Stderr, "error: %v\n", err)
		return 1
	}
	return 0
}

func runSwarmCancel(args []string) int {
	if len(args) != 1 {
		fmt.Fprintln(os.Stderr, "usage: legato swarm cancel <parent-id>")
		return 1
	}
	sw, db, code := loadSwarmServiceForCLI()
	if code != 0 {
		return code
	}
	defer db.Close()
	if err := cli.SwarmCancel(sw, args[0]); err != nil {
		fmt.Fprintf(os.Stderr, "error: %v\n", err)
		return 1
	}
	return 0
}

func runSwarmExtendPlan(args []string) int {
	parsed, parseErr := parseCommandArgs(args, commandFlagSpecs("swarm", "extend-plan"))
	if parseErr != nil || len(parsed.Positionals) != 1 {
		fmt.Fprintln(os.Stderr, "usage: legato swarm extend-plan <plan-file> [--auto-approve] [--timeout 5m]")
		if parseErr != nil {
			fmt.Fprintf(os.Stderr, "error: %v\n", parseErr)
		}
		return exitUsage
	}
	planPath := parsed.Positionals[0]
	autoApprove := parsed.Present["auto-approve"]
	var timeout time.Duration
	if parsed.Present["timeout"] {
		var err error
		timeout, err = time.ParseDuration(parsed.Values["timeout"])
		if err != nil {
			fmt.Fprintf(os.Stderr, "error: invalid timeout: %v\n", err)
			return exitUsage
		}
	}
	sw, db, code := loadSwarmServiceForCLI()
	if code != 0 {
		return code
	}
	defer db.Close()

	cfg, _ := config.Load()

	// Auto-detect the existing swarm's working directory from the plan's parent
	// so extension plans can omit working_dir.
	plan, perr := swarm.LoadPlan(planPath)
	if perr != nil {
		fmt.Fprintf(os.Stderr, "load plan: %v\n", perr)
		return 1
	}
	fallbackWD := ""
	if parent, err := db.GetTask(context.Background(), plan.Swarm.ParentTaskID); err == nil && parent.SwarmWorkingDir != nil {
		fallbackWD = *parent.SwarmWorkingDir
	}

	if err := cli.SwarmExtendPlan(sw, planPath, fallbackWD, autoApprove, timeout, buildValidateOptions(cfg)); err != nil {
		fmt.Fprintf(os.Stderr, "error: %v\n", err)
		return 1
	}
	return 0
}

func runSwarmDispatch(args []string) int {
	if len(args) != 1 {
		fmt.Fprintln(os.Stderr, "usage: legato swarm dispatch <subtask-id>")
		return 1
	}
	sw, db, code := loadSwarmServiceForCLI()
	if code != 0 {
		return code
	}
	defer db.Close()
	if err := cli.SwarmDispatch(sw, args[0]); err != nil {
		fmt.Fprintf(os.Stderr, "error: %v\n", err)
		return 1
	}
	if !swarmJSONMode {
		fmt.Printf("dispatched %s\n", args[0])
	}
	return 0
}

func runSwarmMessage(args []string) int {
	subtaskID, text, urgent, err := parseMessageArgs(args)
	if err != nil {
		fmt.Fprintln(os.Stderr, `usage: legato swarm message <subtask-id> "<text>" [--urgent]`)
		return 1
	}
	sw, db, code := loadSwarmServiceForCLI()
	if code != 0 {
		return code
	}
	defer db.Close()
	if err := cli.SwarmMessage(sw, subtaskID, text, urgent); err != nil {
		fmt.Fprintf(os.Stderr, "error: %v\n", err)
		return 1
	}
	return 0
}

func runSwarmBroadcast(args []string) int {
	parentID, text, urgent, err := parseMessageArgs(args)
	if err != nil {
		fmt.Fprintln(os.Stderr, `usage: legato swarm broadcast <parent-id> "<text>" [--urgent]`)
		return 1
	}
	sw, db, code := loadSwarmServiceForCLI()
	if code != 0 {
		return code
	}
	defer db.Close()
	if err := cli.SwarmBroadcast(sw, parentID, text, urgent); err != nil {
		fmt.Fprintf(os.Stderr, "error: %v\n", err)
		return 1
	}
	return 0
}

func runSwarmClose(args []string) int {
	if len(args) != 1 {
		fmt.Fprintln(os.Stderr, "usage: legato swarm close <subtask-id>")
		return 1
	}
	sw, db, code := loadSwarmServiceForCLI()
	if code != 0 {
		return code
	}
	defer db.Close()
	if err := cli.SwarmClose(sw, args[0]); err != nil {
		fmt.Fprintf(os.Stderr, "error: %v\n", err)
		return 1
	}
	if !swarmJSONMode {
		fmt.Printf("closed %s\n", args[0])
	}
	return 0
}

func runSwarmFinish(args []string) int {
	if len(args) != 2 {
		fmt.Fprintln(os.Stderr, `usage: legato swarm finish <parent-id> "<summary>"`)
		return 1
	}
	sw, db, code := loadSwarmServiceForCLI()
	if code != 0 {
		return code
	}
	defer db.Close()
	if err := cli.SwarmFinish(sw, args[0], args[1]); err != nil {
		fmt.Fprintf(os.Stderr, "error: %v\n", err)
		return 1
	}
	if !swarmJSONMode {
		fmt.Printf("swarm %s finished\n", args[0])
	}
	return 0
}

func runSwarmNextStep(args []string) int {
	if len(args) != 1 {
		fmt.Fprintln(os.Stderr, "usage: legato swarm next-step <parent-id>")
		return 1
	}
	sw, db, code := loadSwarmServiceForCLI()
	if code != 0 {
		return code
	}
	defer db.Close()
	if err := cli.SwarmNextStep(sw, args[0]); err != nil {
		fmt.Fprintf(os.Stderr, "error: %v\n", err)
		return 1
	}
	if !swarmJSONMode {
		fmt.Println("advanced to next step")
	}
	return 0
}
func runSwarmStatus(args []string) int {
	if len(args) != 1 {
		fmt.Fprintln(os.Stderr, "usage: legato swarm status <parent-id>")
		return 1
	}
	sw, db, code := loadSwarmServiceForCLI()
	if code != 0 {
		return code
	}
	defer db.Close()
	if err := cli.SwarmStatus(sw, args[0]); err != nil {
		fmt.Fprintf(os.Stderr, "error: %v\n", err)
		return 1
	}
	return 0
}

func runSwarmInbox(args []string) int {
	if len(args) != 1 {
		fmt.Fprintln(os.Stderr, "usage: legato swarm inbox <parent-id>")
		return 1
	}
	sw, db, code := loadSwarmServiceForCLI()
	if code != 0 {
		return code
	}
	defer db.Close()
	if err := cli.SwarmInbox(sw, args[0]); err != nil {
		fmt.Fprintf(os.Stderr, "error: %v\n", err)
		return 1
	}
	return 0
}

func runSwarmProgress(args []string) int {
	if len(args) != 2 {
		fmt.Fprintln(os.Stderr, `usage: legato swarm progress <subtask-id> "<text>"`)
		return 1
	}
	sw, db, code := loadSwarmServiceForCLI()
	if code != 0 {
		return code
	}
	defer db.Close()
	if err := cli.SwarmProgress(sw, args[0], args[1]); err != nil {
		fmt.Fprintf(os.Stderr, "error: %v\n", err)
		return 1
	}
	return 0
}

func runSwarmQuestion(args []string) int {
	if len(args) != 2 {
		fmt.Fprintln(os.Stderr, `usage: legato swarm question <subtask-id> "<text>"`)
		return 1
	}
	sw, db, code := loadSwarmServiceForCLI()
	if code != 0 {
		return code
	}
	defer db.Close()
	if err := cli.SwarmQuestion(sw, args[0], args[1]); err != nil {
		fmt.Fprintf(os.Stderr, "error: %v\n", err)
		return 1
	}
	return 0
}

func runSwarmBuilt(args []string) int {
	if len(args) != 1 {
		fmt.Fprintln(os.Stderr, "usage: legato swarm built <subtask-id>")
		return 1
	}
	sw, db, code := loadSwarmServiceForCLI()
	if code != 0 {
		return code
	}
	defer db.Close()
	if err := cli.SwarmBuilt(sw, args[0]); err != nil {
		fmt.Fprintf(os.Stderr, "error: %v\n", err)
		return 1
	}
	fmt.Printf("sub-task %s marked built\n", args[0])
	return 0
}

// cliNoopTmux is a minimal TmuxManager used in CLI mode. CLI commands never
// spawn agents — sub-task assignment that requires spawning is delegated to
// running TUI/server instances via IPC broadcast. If AssignNext attempts to
// spawn here, it fails fast with a clear error.
type cliNoopTmux struct{}

func (c *cliNoopTmux) Spawn(name, workDir string, width, height int, envVars ...string) error {
	return fmt.Errorf("cli mode cannot spawn agents — start legato TUI to materialize this sub-task")
}
func (c *cliNoopTmux) Kill(name string) error                            { return nil }
func (c *cliNoopTmux) Capture(name string) (string, error)               { return "", nil }
func (c *cliNoopTmux) CaptureWithEscapes(name string) (string, error)    { return "", nil }
func (c *cliNoopTmux) Attach(name string) *exec.Cmd                      { return exec.Command("true") }
func (c *cliNoopTmux) ListSessions() ([]string, error)                   { return nil, nil }
func (c *cliNoopTmux) IsAlive(name string) (bool, error)                 { return false, nil }
func (c *cliNoopTmux) SendKeys(name, keys string) error                  { return nil }
func (c *cliNoopTmux) SendKey(name, key string) error                    { return nil }
func (c *cliNoopTmux) SendKeysLine(name, line string) error              { return nil }
func (c *cliNoopTmux) SendKeysMultiline(name, payload string) error      { return nil }
func (c *cliNoopTmux) RunInPane(string, []string, ...string) error       { return nil }
func (c *cliNoopTmux) PipeOutput(name string) (io.Reader, func(), error) { return nil, func() {}, nil }
func (c *cliNoopTmux) SetEnv(sessionName, key, value string) error       { return nil }
func (c *cliNoopTmux) SetOption(sessionName, key, value string) error    { return nil }
func (c *cliNoopTmux) PaneCommands() (map[string]string, error)          { return nil, nil }
func (c *cliNoopTmux) ShellReturned(string) (bool, error)                { return false, nil }
