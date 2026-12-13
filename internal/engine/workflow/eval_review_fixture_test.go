package workflow_test

import (
	"path/filepath"
	"strings"
	"testing"
)

// reviewEval is a pure eval whose case is a review fixture: a repository
// with two stacked pull requests and the author's scripted pushes.
func reviewEval(fixture string) string {
	return `name: review-presets
kind: pure
subject:
  steps:
    - id: work
      title: Work
      type: agent.run
      with: {prompt: review}
cases:
  - name: seeded
    fixture:
` + fixture + `
scorers:
  - { name: operator, kind: human, at: run, type: label, labels: [good, bad], pass_labels: [good] }
`
}

const reviewFixture = `      repo: acme/widget
      ref: main
      pulls:
        - number: 7
          title: Parse the config
          body: Reads config.yaml.
          base_ref: main
          head_ref: fixture/parse
          comments:
            - { author: alice, association: MEMBER, body: "Why YAML?", path: config.go, line: 12 }
          checks:
            - { name: go, conclusion: failure }
        - { number: 8, title: Use the config, base_ref: fixture/parse, head_ref: fixture/use }
      pushes:
        - { after_pass: 1, pull: 7, head_ref: fixture/parse-2 }`

func TestAReviewFixtureNamesItsPullsInStackOrderAndTheAuthorsPushes(t *testing.T) {
	t.Parallel()
	home := newEvalHome(t)
	writeEvalFile(t, filepath.Join(home.evals, "review.eval.yaml"), reviewEval(reviewFixture))
	loaded := only(t, home.load(t))
	if !loaded.Valid {
		t.Fatalf("not valid: %v", errorsOf(loaded))
	}
	f := loaded.Eval.Cases[0].Fixture
	if len(f.Pulls) != 2 || f.Pulls[0].Number != 7 || f.Pulls[1].Number != 8 {
		t.Fatalf("pulls = %+v", f.Pulls)
	}
	first := f.Pulls[0]
	if first.Title != "Parse the config" || first.Body != "Reads config.yaml." || first.BaseRef != "main" || first.HeadRef != "fixture/parse" {
		t.Fatalf("first pull = %+v", first)
	}
	if len(first.Comments) != 1 || first.Comments[0].Author != "alice" || first.Comments[0].Association != "MEMBER" ||
		first.Comments[0].Path != "config.go" || first.Comments[0].Line != 12 || first.Comments[0].Body != "Why YAML?" {
		t.Fatalf("comments = %+v", first.Comments)
	}
	if len(first.Checks) != 1 || first.Checks[0].Name != "go" || first.Checks[0].Conclusion != "failure" {
		t.Fatalf("checks = %+v", first.Checks)
	}
	if len(f.Pushes) != 1 || f.Pushes[0].AfterPass != 1 || f.Pushes[0].Pull != 7 || f.Pushes[0].HeadRef != "fixture/parse-2" {
		t.Fatalf("pushes = %+v", f.Pushes)
	}
	if got := f.Refs(); strings.Join(got, " ") != "main fixture/parse fixture/use fixture/parse-2" {
		t.Fatalf("refs = %v", got)
	}
}

func TestAReviewFixtureIsARepositorysWithDistinctPullsThatPushesName(t *testing.T) {
	t.Parallel()
	for name, c := range map[string]struct{ fixture, path, words string }{
		"files fixture": {`      files: fixtures/small
      pulls: [{ number: 7, title: T, base_ref: main, head_ref: f }]`, "cases[0].fixture.pulls", "repo fixture"},
		"files fixture pushes": {`      files: fixtures/small
      pushes: [{ after_pass: 1, pull: 7, head_ref: f }]`, "cases[0].fixture.pushes", "repo fixture"},
		"number twice": {`      repo: acme/widget
      ref: main
      pulls:
        - { number: 7, title: T, base_ref: main, head_ref: a }
        - { number: 7, title: U, base_ref: a, head_ref: b }`, "cases[0].fixture.pulls[1].number", "twice"},
		"push to no pull": {`      repo: acme/widget
      ref: main
      pulls: [{ number: 7, title: T, base_ref: main, head_ref: a }]
      pushes: [{ after_pass: 1, pull: 9, head_ref: b }]`, "cases[0].fixture.pushes[0].pull", "not in pulls"},
		"no head": {`      repo: acme/widget
      ref: main
      pulls: [{ number: 7, title: T, base_ref: main }]`, "cases[0].fixture.pulls[0]", "base_ref and head_ref"},
		"push to a pull with no number": {`      repo: acme/widget
      ref: main
      pulls: [{ number: 0, title: T, base_ref: main, head_ref: a }]
      pushes: [{ after_pass: 1, pull: 0, head_ref: b }]`, "cases[0].fixture.pushes[0].pull", "not in pulls"},
		"no title": {`      repo: acme/widget
      ref: main
      pulls: [{ number: 7, base_ref: main, head_ref: a }]`, "cases[0].fixture.pulls[0]", "title"},
		"push before a pass": {`      repo: acme/widget
      ref: main
      pulls: [{ number: 7, title: T, base_ref: main, head_ref: a }]
      pushes: [{ after_pass: 0, pull: 7, head_ref: b }]`, "cases[0].fixture.pushes[0].after_pass", "at least 1"},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			home := newEvalHome(t)
			writeEvalFile(t, filepath.Join(home.evals, "fixtures", "small", "README.md"), "hi")
			writeEvalFile(t, filepath.Join(home.evals, "review.eval.yaml"), reviewEval(c.fixture))
			requireProblem(t, only(t, home.load(t)), c.path, c.words)
		})
	}
}

// A push may rebase its pull request (LEG-1102): with base_ref, the pull's
// base moves there too, and the trial's clone fetches it.
func TestAReviewFixturesPushMayMoveItsPullsBase(t *testing.T) {
	t.Parallel()
	home := newEvalHome(t)
	fixture := strings.Replace(reviewFixture, "{ after_pass: 1, pull: 7, head_ref: fixture/parse-2 }",
		"{ after_pass: 1, pull: 7, base_ref: main-2, head_ref: fixture/parse-2 }", 1)
	writeEvalFile(t, filepath.Join(home.evals, "review.eval.yaml"), reviewEval(fixture))
	loaded := only(t, home.load(t))
	if !loaded.Valid {
		t.Fatalf("not valid: %v", errorsOf(loaded))
	}
	f := loaded.Eval.Cases[0].Fixture
	if f.Pushes[0].BaseRef != "main-2" {
		t.Fatalf("pushes = %+v", f.Pushes)
	}
	if got := f.Refs(); strings.Join(got, " ") != "main fixture/parse fixture/use main-2 fixture/parse-2" {
		t.Fatalf("refs = %v", got)
	}
}
