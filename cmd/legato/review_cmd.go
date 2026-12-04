package main

import (
	"cmp"
	"context"
	"encoding/json"
	"fmt"
	"os"
	"strconv"
	"strings"

	"github.com/cpave3/legato/config"
	"github.com/cpave3/legato/internal/cli"
	"github.com/cpave3/legato/internal/service"
)

const reviewUsage = "usage: legato review [chapter|chapters|annotate|annotation|answer|ready|show|sync|discard|restart] ..."

func runReviewCmd(args []string) int {
	if len(args) == 0 {
		fmt.Fprintln(os.Stderr, reviewUsage)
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
	cmd := reviewCommand{ctx: context.Background(), svc: newReviewService(cfg, db, nil, nil), verb: args[0]}
	cmd.positional, cmd.flags, cmd.listFlags, err = parseReviewArgs(args[1:])
	if err != nil {
		fmt.Fprintf(os.Stderr, "error: %v\n", err)
		return exitUsage
	}
	_, cmd.json = cmd.flags["json"]
	cmd.agentTaskID = os.Getenv("LEGATO_TASK_ID")
	cmd.taskID = cmp.Or(cmd.flags["task"], cmd.agentTaskID)
	if cmd.taskID == "" {
		fmt.Fprintln(os.Stderr, "error: no task — pass --task <id> or run inside a legato agent session (LEGATO_TASK_ID)")
		return 1
	}
	cmd.name = cmp.Or(cmd.flags["name"], os.Getenv("LEGATO_REVIEW_NAME"))
	return cmd.run()
}

// reviewCommand is one review verb, its task, tour name and flags resolved.
type reviewCommand struct {
	ctx         context.Context
	svc         *service.ReviewService
	verb        string
	positional  []string
	flags       map[string]string
	listFlags   map[string][]string
	json        bool
	agentTaskID string // the agent session's task, "" outside one
	taskID      string
	name        string
}

func (c reviewCommand) run() int {
	switch c.verb {
	case "claim":
		return c.claim()
	case "inbox":
		return c.inbox()
	case "chapters":
		return c.chapters()
	case "chapter":
		return c.chapter()
	case "annotate":
		return c.annotate()
	case "annotation":
		return c.annotation()
	case "answer":
		return c.answer()
	case "ready":
		return c.ready()
	case "show":
		return c.show()
	case "sync":
		return c.sync()
	case "discard", "restart":
		return c.discardOrRestart()
	}
	fmt.Fprintf(os.Stderr, "unknown review command: %s\n", c.verb)
	fmt.Fprintln(os.Stderr, reviewUsage)
	return 1
}

// fail reports err and exits 1.
func (c reviewCommand) fail(err error) int {
	fmt.Fprintf(os.Stderr, "error: %v\n", err)
	return 1
}

// usage prints a verb's usage and exits 1.
func (c reviewCommand) usage(line string) int {
	fmt.Fprintln(os.Stderr, line)
	return 1
}

// done ends a verb that changed something: the success envelope with --json,
// else nothing.
func (c reviewCommand) done(command string, data map[string]any) int {
	if c.json {
		return writeCommandSuccess(command, data, "", true)
	}
	return 0
}

// tourID is the task's review tour, made when it has none.
func (c reviewCommand) tourID() (string, error) {
	tour, err := c.svc.EnsureReviewTour(c.ctx, c.taskID, c.name)
	if err != nil {
		return "", err
	}
	return tour.ID, nil
}

// withTour runs do on the task's tour, failing when either fails.
func (c reviewCommand) withTour(do func(tourID string) error) (string, bool) {
	tourID, err := c.tourID()
	if err == nil {
		err = do(tourID)
	}
	if err != nil {
		c.fail(err)
		return "", false
	}
	return tourID, true
}

func (c reviewCommand) claim() int {
	if len(c.positional) != 0 || c.agentTaskID == "" {
		return c.usage("error: usage: legato review claim --task <review-task-id> [--name <name>] (inside an agent session)")
	}
	tour, err := c.svc.ResolveReviewTour(c.ctx, c.taskID, c.name)
	if err != nil {
		return c.fail(err)
	}
	claim, previous, err := c.svc.Claim(c.ctx, tour.ID, c.agentTaskID)
	if err != nil {
		return c.fail(err)
	}
	return writeClaimResult("review.claim", claim, previous, c.json)
}

// inbox prints the agent's inbox, then marks it read.
func (c reviewCommand) inbox() int {
	if len(c.positional) != 0 || c.agentTaskID == "" {
		return c.usage("error: usage: legato review inbox [--json] (inside an agent session)")
	}
	items, err := c.svc.Inbox(c.ctx, c.agentTaskID, false)
	if err != nil {
		return c.fail(err)
	}
	if err := json.NewEncoder(os.Stdout).Encode(items); err != nil {
		return c.fail(err)
	}
	if _, err := c.svc.Inbox(c.ctx, c.agentTaskID, true); err != nil {
		return c.fail(err)
	}
	return 0
}

func (c reviewCommand) chapters() int {
	if len(c.positional) != 0 {
		return c.usage(`usage: legato review chapters --json [--task <id>] [--name <name>]`)
	}
	if !c.json {
		return c.usage("error: review chapters requires --json")
	}
	if _, ok := c.withTour(func(tourID string) error { return cli.ReviewChapters(c.svc, tourID, os.Stdout) }); !ok {
		return 1
	}
	return 0
}

func (c reviewCommand) chapter() int {
	sub := ""
	if len(c.positional) > 0 {
		sub = c.positional[0]
	}
	switch sub {
	case "edit":
		return c.chapterEdit()
	case "remove":
		return c.chapterRemove()
	case "show":
		return c.chapterShow()
	}
	return c.chapterAdd()
}

func (c reviewCommand) chapterEdit() int {
	p := c.positional
	if len(p) < 3 || len(p) > 4 {
		return c.usage(`usage: legato review chapter edit <chapter-id> "title" ["narration"] [--risk ...] [--order N] [--task <id>] [--name <name>]`)
	}
	edit := service.ChapterEditArgs{}
	if value, ok := c.flags["order"]; ok {
		n, err := strconv.Atoi(value)
		if err != nil {
			fmt.Fprintf(os.Stderr, "error: --order must be a number, got %q\n", value)
			return 1
		}
		edit.OrderHint = &n
	}
	title := p[2]
	edit.Title = &title
	if len(p) == 4 {
		narration := p[3]
		edit.Narration = &narration
	}
	if risk, ok := c.flags["risk"]; ok {
		edit.Risk = &risk
	}
	_, ok := c.withTour(func(tourID string) error {
		_, err := cli.ReviewChapterEdit(c.svc, tourID, p[1], edit)
		return err
	})
	if !ok {
		return 1
	}
	return c.done("review.chapter.edit", map[string]any{"chapter_id": p[1]})
}

func (c reviewCommand) chapterRemove() int {
	if len(c.positional) != 2 {
		return c.usage(`usage: legato review chapter remove <chapter-id> [--task <id>] [--name <name>]`)
	}
	chapterID := c.positional[1]
	_, ok := c.withTour(func(tourID string) error {
		_, err := cli.ReviewChapterRemove(c.svc, tourID, chapterID)
		return err
	})
	if !ok {
		return 1
	}
	return c.done("review.chapter.remove", map[string]any{"chapter_id": chapterID})
}

func (c reviewCommand) chapterShow() int {
	if len(c.positional) != 2 {
		return c.usage(`usage: legato review chapter show <chapter-id> --json [--task <id>] [--name <name>]`)
	}
	if !c.json {
		return c.usage("error: review chapter show requires --json")
	}
	if _, ok := c.withTour(func(tourID string) error { return cli.ReviewChapterShow(c.svc, tourID, c.positional[1], os.Stdout) }); !ok {
		return 1
	}
	return 0
}

// chapterAdd adds a chapter and prints its ID.
func (c reviewCommand) chapterAdd() int {
	a, err := parseReviewChapterArgs(c.positional, c.flags, c.listFlags)
	if err != nil {
		c.fail(err)
		return c.usage(`usage: legato review chapter "title" ["narration"] --include <path>:<1-based-hunk> [--include ...] [--risk high|medium|low|unsure] [--order N] [--task <id>] [--name <name>]`)
	}
	var stepID string
	if _, ok := c.withTour(func(tourID string) (err error) { stepID, err = cli.ReviewChapter(c.svc, tourID, a); return err }); !ok {
		return 1
	}
	return c.printID("review.chapter", "chapter_id", stepID)
}

// printID ends a verb that made something: the success envelope with
// --json, else its ID on a line.
func (c reviewCommand) printID(command, key, id string) int {
	if c.json {
		return writeCommandSuccess(command, map[string]any{key: id}, "", true)
	}
	fmt.Println(id)
	return 0
}

// annotate adds an annotation and prints its ID.
func (c reviewCommand) annotate() int {
	a, err := parseReviewAnnotateArgs(c.positional, c.flags, c.listFlags)
	if err != nil {
		c.fail(err)
		return c.usage(`usage: legato review annotate [<sha>] "text" --file <path> [--hunk N] [--lines start-end] [--risk high|medium|low|unsure] [--order N] [--task <id>] [--name <name>]`)
	}
	a.SubtaskID = os.Getenv("LEGATO_SUBTASK_ID")
	var stepID string
	if _, ok := c.withTour(func(tourID string) (err error) { stepID, err = cli.ReviewAnnotate(c.svc, tourID, a); return err }); !ok {
		return 1
	}
	return c.printID("review.annotate", "annotation_id", stepID)
}

// annotation edits or removes an annotation. The tour is resolved before the
// arguments of either are checked.
func (c reviewCommand) annotation() int {
	p := c.positional
	if len(p) < 2 {
		return c.usage(`usage: legato review annotation [edit <annotation-id> "text"|remove <annotation-id>] [--task <id>] [--name <name>]`)
	}
	tourID, err := c.tourID()
	if err != nil {
		return c.fail(err)
	}
	switch p[0] {
	case "edit":
		if len(p) != 3 {
			return c.usage(`usage: legato review annotation edit <annotation-id> "text" [--task <id>] [--name <name>]`)
		}
		body := p[2]
		_, err = cli.ReviewAnnotationEdit(c.svc, tourID, p[1], service.AnnotationEditArgs{Text: &body})
	case "remove":
		if len(p) != 2 {
			return c.usage(`usage: legato review annotation remove <annotation-id> [--task <id>] [--name <name>]`)
		}
		_, err = cli.ReviewAnnotationRemove(c.svc, tourID, p[1])
	default:
		fmt.Fprintf(os.Stderr, "unknown review annotation command: %s\n", p[0])
		return 1
	}
	if err != nil {
		return c.fail(err)
	}
	return c.done("review.annotation."+p[0], map[string]any{"annotation_id": p[1]})
}

const reviewAnswerUsage = "usage: legato review answer <step-id|brief-item-id> --file <path|-> [--task <id>] [--name <name>]\n" +
	"safe stdin example: legato review answer <step-id> --file - <<'LEGATO_ANSWER'"

// answer answers a question about a tour's step, or a review brief's item.
func (c reviewCommand) answer() int {
	if len(c.positional) != 1 || len(c.listFlags["file"]) != 1 {
		fmt.Fprintln(os.Stderr, reviewAnswerUsage)
		return exitUsage
	}
	file := c.listFlags["file"][0]
	text, inputErr := readNamedTextInput("answer", "", "--file", "", false, file, true, os.Stdin)
	if inputErr != nil {
		fmt.Fprintf(os.Stderr, "error: %s\n%s\n", inputErr.Message, reviewAnswerUsage)
		return inputErr.Exit
	}
	if strings.TrimSpace(text) == "" {
		fmt.Fprintf(os.Stderr, "error: answer must not be blank\n%s\n", reviewAnswerUsage)
		return exitUsage
	}
	id := c.positional[0]
	if service.IsBriefItemID(id) {
		// A question about a review brief's item: answered by the item,
		// with no tour.
		if err := cli.ReviewBriefAnswer(c.svc, id, text); err != nil {
			return c.fail(err)
		}
		return c.done("review.answer", map[string]any{"brief_item_id": id})
	}
	tourID, ok := c.withTour(func(tourID string) error {
		return cli.ReviewAnswer(c.svc, tourID, id, text, markdownInputDir(file))
	})
	if !ok {
		return 1
	}
	return c.done("review.answer", map[string]any{"tour_id": tourID, "step_id": id})
}

func (c reviewCommand) ready() int {
	summary := ""
	if len(c.positional) > 0 {
		summary = c.positional[0]
	}
	tourID, ok := c.withTour(func(tourID string) error { return cli.ReviewReady(c.svc, tourID, summary) })
	if !ok {
		return 1
	}
	return c.done("review.ready", map[string]any{"tour_id": tourID, "summary": summary})
}

func (c reviewCommand) show() int {
	if _, ok := c.withTour(func(tourID string) error { return cli.ReviewShow(c.svc, tourID, c.json, os.Stdout) }); !ok {
		return 1
	}
	return 0
}

func (c reviewCommand) sync() int {
	tourID, ok := c.withTour(func(tourID string) error { return cli.ReviewSync(c.svc, tourID) })
	if !ok {
		return 1
	}
	return c.done("review.sync", map[string]any{"tour_id": tourID})
}

func (c reviewCommand) discardOrRestart() int {
	tourID, ok := c.withTour(func(tourID string) error {
		if c.verb == "discard" {
			return cli.ReviewDiscard(c.svc, tourID)
		}
		return cli.ReviewRestart(c.svc, tourID, c.flags["feedback"])
	})
	if !ok {
		return 1
	}
	return c.done("review."+c.verb, map[string]any{"tour_id": tourID})
}
