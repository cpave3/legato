package main

import (
	"context"
	"encoding/json"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/cpave3/legato/internal/engine/store"
)

// captureReviewCmd runs legato review with args and returns what it wrote to
// stdout and stderr, and its exit code.
func captureReviewCmd(t *testing.T, args ...string) (stdout, stderr string, code int) {
	t.Helper()
	oldOut, oldErr := os.Stdout, os.Stderr
	outR, outW, err := os.Pipe()
	if err != nil {
		t.Fatal(err)
	}
	errR, errW, err := os.Pipe()
	if err != nil {
		t.Fatal(err)
	}
	os.Stdout, os.Stderr = outW, errW
	outDone, errDone := make(chan string, 1), make(chan string, 1)
	go func() { data, _ := io.ReadAll(outR); outDone <- string(data) }()
	go func() { data, _ := io.ReadAll(errR); errDone <- string(data) }()
	code = runReviewCmd(args)
	outW.Close()
	errW.Close()
	os.Stdout, os.Stderr = oldOut, oldErr
	return <-outDone, <-errDone, code
}

const reviewUsageLine = "usage: legato review [chapter|chapters|annotate|annotation|answer|ready|show|sync|discard|restart] ...\n"

// TestReviewCommandRefusesWhatItCannotRun pins what legato review says, and
// the code it exits with, for each way a command is wrong.
func TestReviewCommandRefusesWhatItCannotRun(t *testing.T) {
	dbPath, s := reviewCLITestStore(t)
	if err := s.CreateTask(context.Background(), store.Task{ID: "task-1", Title: "Task", Status: "Doing"}); err != nil {
		t.Fatal(err)
	}
	s.Close()
	configureReviewCLITest(t, dbPath)
	blank := filepath.Join(t.TempDir(), "blank.md")
	if err := os.WriteFile(blank, []byte("  \n"), 0o600); err != nil {
		t.Fatal(err)
	}
	answerUsage := "usage: legato review answer <step-id|brief-item-id> --file <path|-> [--task <id>] [--name <name>]\n" +
		"safe stdin example: legato review answer <step-id> --file - <<'LEGATO_ANSWER'\n"

	for _, tc := range []struct {
		name       string
		args       []string
		wantCode   int
		wantStderr string
	}{
		{"no verb", nil, 1, reviewUsageLine},
		{"unknown flag", []string{"show", "--bogus"}, exitUsage, "error: unknown flag --bogus\n"},
		{"no task", []string{"show"}, 1, "error: no task — pass --task <id> or run inside a legato agent session (LEGATO_TASK_ID)\n"},
		{"unknown verb", []string{"frobnicate", "--task", "task-1"}, 1, "unknown review command: frobnicate\n" + reviewUsageLine},
		{"claim outside a session", []string{"claim", "--task", "task-1"}, 1, "error: usage: legato review claim --task <review-task-id> [--name <name>] (inside an agent session)\n"},
		{"inbox outside a session", []string{"inbox", "--task", "task-1"}, 1, "error: usage: legato review inbox [--json] (inside an agent session)\n"},
		{"chapters with a positional", []string{"chapters", "x", "--json", "--task", "task-1"}, 1, "usage: legato review chapters --json [--task <id>] [--name <name>]\n"},
		{"chapters without json", []string{"chapters", "--task", "task-1"}, 1, "error: review chapters requires --json\n"},
		{"chapter edit without a title", []string{"chapter", "edit", "c1", "--task", "task-1"}, 1, `usage: legato review chapter edit <chapter-id> "title" ["narration"] [--risk ...] [--order N] [--task <id>] [--name <name>]` + "\n"},
		{"chapter edit with a bad order", []string{"chapter", "edit", "c1", "Title", "--order", "x", "--task", "task-1"}, 1, "error: --order must be a number, got \"x\"\n"},
		{"chapter edit of no chapter", []string{"chapter", "edit", "nope", "Title", "--task", "task-1"}, 1, "error: not found\n"},
		{"chapter remove without an id", []string{"chapter", "remove", "--task", "task-1"}, 1, "usage: legato review chapter remove <chapter-id> [--task <id>] [--name <name>]\n"},
		{"chapter remove of no chapter", []string{"chapter", "remove", "nope", "--task", "task-1"}, 1, "error: not found\n"},
		{"chapter show without an id", []string{"chapter", "show", "--json", "--task", "task-1"}, 1, "usage: legato review chapter show <chapter-id> --json [--task <id>] [--name <name>]\n"},
		{"chapter show without json", []string{"chapter", "show", "c1", "--task", "task-1"}, 1, "error: review chapter show requires --json\n"},
		{"chapter without an include", []string{"chapter", "Title", "--task", "task-1"}, 1, "error: chapter requires at least one --include <path>:<1-based-hunk>\n" +
			`usage: legato review chapter "title" ["narration"] --include <path>:<1-based-hunk> [--include ...] [--risk high|medium|low|unsure] [--order N] [--task <id>] [--name <name>]` + "\n"},
		{"annotate without text", []string{"annotate", "--task", "task-1"}, 1, "error: expected text with an optional commit SHA\n" +
			`usage: legato review annotate [<sha>] "text" --file <path> [--hunk N] [--lines start-end] [--risk high|medium|low|unsure] [--order N] [--task <id>] [--name <name>]` + "\n"},
		{"annotation without an id", []string{"annotation", "edit", "--task", "task-1"}, 1, `usage: legato review annotation [edit <annotation-id> "text"|remove <annotation-id>] [--task <id>] [--name <name>]` + "\n"},
		{"annotation edit without text", []string{"annotation", "edit", "a1", "--task", "task-1"}, 1, `usage: legato review annotation edit <annotation-id> "text" [--task <id>] [--name <name>]` + "\n"},
		{"annotation remove with text", []string{"annotation", "remove", "a1", "x", "--task", "task-1"}, 1, "usage: legato review annotation remove <annotation-id> [--task <id>] [--name <name>]\n"},
		{"annotation of an unknown kind", []string{"annotation", "frob", "a1", "--task", "task-1"}, 1, "unknown review annotation command: frob\n"},
		{"ready without a repository", []string{"ready", "--task", "task-1"}, 1, "error: task has no recorded Git repository; launch an agent in a repository or link a worktree\n"},
		{"answer without a file", []string{"answer", "s1", "--task", "task-1"}, exitUsage, answerUsage},
		{"answer that is blank", []string{"answer", "s1", "--file", blank, "--task", "task-1"}, exitUsage, "error: answer must not be blank\n" + answerUsage},
	} {
		t.Run(tc.name, func(t *testing.T) {
			stdout, stderr, code := captureReviewCmd(t, tc.args...)
			if code != tc.wantCode || stderr != tc.wantStderr || stdout != "" {
				t.Fatalf("legato review %v = %d\nstdout %q\nstderr %q\nwant %d, stderr %q", tc.args, code, stdout, stderr, tc.wantCode, tc.wantStderr)
			}
		})
	}
}

// TestReviewCommandsAnswerInJSON pins the JSON a tour's verbs answer with.
func TestReviewCommandsAnswerInJSON(t *testing.T) {
	dbPath, s := reviewCLITestStore(t)
	if err := s.CreateTask(context.Background(), store.Task{ID: "task-1", Title: "Task", Status: "Doing"}); err != nil {
		t.Fatal(err)
	}
	s.Close()
	configureReviewCLITest(t, dbPath)

	for _, tc := range []struct {
		args    []string
		command string
		data    []string
	}{
		{[]string{"restart", "--json", "--task", "task-1"}, "review.restart", []string{"tour_id"}},
		{[]string{"discard", "--json", "--task", "task-1"}, "review.discard", []string{"tour_id"}},
	} {
		stdout, stderr, code := captureReviewCmd(t, tc.args...)
		if code != 0 || stderr != "" {
			t.Fatalf("legato review %v = %d, stderr %q", tc.args, code, stderr)
		}
		var envelope struct {
			OK      bool           `json:"ok"`
			Command string         `json:"command"`
			Data    map[string]any `json:"data"`
		}
		if err := json.Unmarshal([]byte(stdout), &envelope); err != nil {
			t.Fatalf("legato review %v stdout %q: %v", tc.args, stdout, err)
		}
		if !envelope.OK || envelope.Command != tc.command || len(envelope.Data) != len(tc.data) {
			t.Fatalf("legato review %v = %+v, want command %s with %v", tc.args, envelope, tc.command, tc.data)
		}
		for _, key := range tc.data {
			if _, ok := envelope.Data[key]; !ok {
				t.Fatalf("legato review %v data %v lacks %s", tc.args, envelope.Data, key)
			}
		}
	}
	if stdout, _, code := captureReviewCmd(t, "restart", "--task", "task-1"); code != 0 || stdout != "" {
		t.Fatalf("legato review restart without --json = %d, stdout %q, want 0 and nothing", code, stdout)
	}
}

// TestReviewInboxListsAnAgentsItems pins the inbox: JSON on stdout, inside an
// agent session only.
func TestReviewInboxListsAnAgentsItems(t *testing.T) {
	dbPath, s := reviewCLITestStore(t)
	s.Close()
	configureReviewCLITest(t, dbPath)
	t.Setenv("LEGATO_TASK_ID", "agent-1")
	stdout, stderr, code := captureReviewCmd(t, "inbox")
	if code != 0 || stderr != "" || strings.TrimSpace(stdout) == "" {
		t.Fatalf("legato review inbox = %d, stdout %q, stderr %q", code, stdout, stderr)
	}
	var items []any
	if err := json.Unmarshal([]byte(stdout), &items); err != nil {
		t.Fatalf("inbox stdout %q: %v", stdout, err)
	}
}
