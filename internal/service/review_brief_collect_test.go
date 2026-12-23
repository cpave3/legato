package service

import (
	"context"
	"encoding/json"
	"reflect"
	"strings"
	"testing"

	"github.com/cpave3/legato/internal/engine/store"
)

func TestBriefSignalsHoldDisputedAndWaivedFindingsButNotFixedOnes(t *testing.T) {
	findings := []store.ReviewLoopFinding{
		{ID: "f-disputed", Severity: SeverityBlocking, Status: "resolved", Ruling: "accepted the answer", PR: 12},
		{ID: "f-fixed", Severity: SeverityBlocking, Status: "resolved", Ruling: "fixed", PR: 12},
		{ID: "f-skipped", Severity: SeverityBlocking, Status: "resolved", Ruling: "fine", PR: 12},
		{ID: "f-waived-nit", Severity: SeverityNit, Status: "resolved", PR: 12},
	}
	items := []store.ReviewLoopItem{
		{ID: "i1", SourceID: "f-disputed", Answer: AnswerReplied, AnswerNote: "by design"},
		{ID: "i2", SourceID: "f-fixed", Answer: AnswerFixed},
		{ID: "i3", SourceID: "f-skipped", Answer: AnswerSkipped},
		{ID: "i4", SourceID: "f-waived-nit", Answer: AnswerSkipped},
	}
	got := collectBriefSignals(briefInputs{Findings: findings, Items: items}).Findings
	reasons := map[string]string{}
	for _, f := range got {
		reasons[f.ID] = f.Reason
	}
	want := map[string]string{"f-disputed": briefFindingDisputed, "f-skipped": briefFindingDisputed, "f-waived-nit": briefFindingWaived}
	if len(reasons) != len(want) {
		t.Fatalf("findings %v, want %v", reasons, want)
	}
	for id, reason := range want {
		if reasons[id] != reason {
			t.Fatalf("findings %v, want %v", reasons, want)
		}
	}
	if got[0].AnswerNote != "by design" || got[0].Ruling != "accepted the answer" {
		t.Fatalf("disputed finding %+v", got[0])
	}
}

func TestBriefSignalsHoldOpenNits(t *testing.T) {
	findings := []store.ReviewLoopFinding{
		{ID: "f-nit", Severity: SeverityNit, Status: "open", Title: "naming"},
		{ID: "f-fixed-nit", Severity: SeverityNit, Status: "open"},
		{ID: "f-resolved-nit", Severity: SeverityNit, Status: "resolved"},
	}
	items := []store.ReviewLoopItem{{ID: "i1", SourceID: "f-fixed-nit", Answer: AnswerFixed}}
	got := collectBriefSignals(briefInputs{Findings: findings, Items: items}).Findings
	if len(got) != 1 || got[0].ID != "f-nit" || got[0].Reason != briefFindingOpenNit {
		t.Fatalf("findings %+v", got)
	}
}

func TestBriefSignalsCarryApprovalWithheld(t *testing.T) {
	if !collectBriefSignals(briefInputs{ApprovalWithheld: true}).ApprovalWithheld {
		t.Fatal("approval_withheld lost")
	}
	if collectBriefSignals(briefInputs{}).ApprovalWithheld {
		t.Fatal("approval_withheld without a withheld approval")
	}
}

const triageDoc = `# Triage: Something

## Order

1. one

## Open questions

- Should a brief be allowed on a closed loop?
  Recommended: yes.
- Should the briefer get Bash?

## Size

XL`

func taskWithMetadata(meta string) *store.Task {
	return &store.Task{ID: "card", Metadata: &meta}
}

func TestBriefSignalsReadTheTriageOpenQuestionsFromMetadataThenANote(t *testing.T) {
	fromMeta := collectBriefSignals(briefInputs{Task: taskWithMetadata(`{"triage": ` + quoteJSON(triageDoc) + `}`)}).Triage
	if len(fromMeta) != 2 || !strings.Contains(fromMeta[0].Text, "closed loop?\n  Recommended: yes.") || fromMeta[1].Text != "Should the briefer get Bash?" {
		t.Fatalf("from metadata %+v", fromMeta)
	}
	notes := []store.TaskNote{{Body: "# Triage: older\n\n## Open questions\n\n- old one"}, {Body: "just a note"}, {Body: triageDoc}, {Body: "a later note"}}
	fromNote := collectBriefSignals(briefInputs{Task: taskWithMetadata(`{"triaged": true}`), Notes: notes}).Triage
	if len(fromNote) != 2 || fromNote[1].Text != "Should the briefer get Bash?" {
		t.Fatalf("from a note %+v", fromNote)
	}
	none := collectBriefSignals(briefInputs{Task: &store.Task{ID: "card"}, Notes: []store.TaskNote{{Body: "no triage"}}}).Triage
	if len(none) != 0 {
		t.Fatalf("without a triage %+v", none)
	}
	noQuestions := collectBriefSignals(briefInputs{Task: taskWithMetadata(`{"triage": "# Triage\n\n## Order\n\n1. one"}`)}).Triage
	if len(noQuestions) != 0 {
		t.Fatalf("a triage without open questions %+v", noQuestions)
	}
}

func quoteJSON(s string) string {
	b := strings.Builder{}
	b.WriteByte('"')
	for _, r := range s {
		switch r {
		case '\n':
			b.WriteString(`\n`)
		case '"':
			b.WriteString(`\"`)
		case '\\':
			b.WriteString(`\\`)
		default:
			b.WriteRune(r)
		}
	}
	b.WriteByte('"')
	return b.String()
}

func TestBriefSignalsIncludeAnApprovedPlanCappedInSize(t *testing.T) {
	plan := &briefPlan{ID: "plan-1", Title: "The plan", Summary: "Short", Body: strings.Repeat("x", briefPlanLimit+100)}
	got := collectBriefSignals(briefInputs{Plan: plan}).Plan
	if len(got) != 1 || got[0].Ref != "plan-1" || !strings.HasPrefix(got[0].Text, "The plan\n\nShort") || !strings.HasSuffix(got[0].Text, "…(cut)") {
		t.Fatalf("plan %+v", got)
	}
	if len(collectBriefSignals(briefInputs{}).Plan) != 0 {
		t.Fatal("a plan without one")
	}
}

func TestEveryBriefPathRuleMatchesAndOtherPathsDoNot(t *testing.T) {
	legato := map[string]string{
		"internal/engine/store/migrations/168_review_briefs.sql": "migration",
		"config/review_passes.go":                                "config default or setting",
		"internal/engine/credential/sealed.go":                   "credentials and auth",
		"internal/engine/broker/broker.go":                       "credentials and auth",
		"internal/service/credential_broker.go":                  "credentials and auth",
		"internal/engine/auth/token.go":                          "credentials and auth",
		"internal/server/route_class_table.go":                   "public API",
		"site/src/content/docs/using/workflows.md":               "docs claims",
		"docs/ai/reviews.md":                                     "docs claims",
		"GLOSSARY.md":                                            "docs claims",
	}
	for path, label := range legato {
		rule, ok := matchBriefPathRule(briefPathRulesFor("cpave3/legato"), path)
		if !ok || rule.Label != label {
			t.Errorf("%s: %v %+v, want %s", path, ok, rule, label)
		}
	}
	for _, path := range []string{"internal/service/review_brief.go", "web/src/pages/Board.tsx", "cmd/legato/main.go"} {
		if rule, ok := matchBriefPathRule(briefPathRulesFor("cpave3/legato"), path); ok {
			t.Errorf("%s matched %+v", path, rule)
		}
	}
	generic := map[string]string{"db/migrations/001.go": "migration", "schema/x.sql": "migration", "app/config.yaml": "config default or setting",
		"src/credentials.ts": "credentials and auth", "lib/auth.py": "credentials and auth", "README.md": "docs claims"}
	for path, label := range generic {
		rule, ok := matchBriefPathRule(briefPathRulesFor("acme/widget"), path)
		if !ok || rule.Label != label {
			t.Errorf("acme %s: %v %+v, want %s", path, ok, rule, label)
		}
	}
	if _, ok := matchBriefPathRule(briefPathRulesFor("acme/widget"), "internal/server/route_class_table.go"); ok {
		t.Error("Legato's own rules applied to another repository")
	}
	// A test under a sensitive path is a test, not the path's change.
	in := briefInputs{Repo: "cpave3/legato", Layers: []briefLayer{{PR: 12, Head: "h", Stats: []FileStat{
		{Path: "config/review_passes.go", Added: 3}, {Path: "config/review_passes_test.go", Added: 9}, {Path: "web/x.ts", Added: 1}}}}}
	got := collectBriefSignals(in)
	if len(got.Paths) != 1 || got.Paths[0].Path != "config/review_passes.go" || got.Paths[0].Kind != BriefKindIrreversible || got.Heads[12] != "h" {
		t.Fatalf("paths %+v, heads %v", got.Paths, got.Heads)
	}
}

func TestBriefSignalsHoldADeletedAndAWeakenedTest(t *testing.T) {
	in := briefInputs{Layers: []briefLayer{{PR: 12, Stats: []FileStat{
		{Path: "a/gone_test.go", Deleted: 40, Removed: true},
		{Path: "web/src/x.test.tsx", Added: 2, Deleted: 10},
		{Path: "py/test_thing.py", Added: 10, Deleted: 2},
		{Path: "b/grown_test.go", Added: 30, Deleted: 3},
	}}}}
	got := collectBriefSignals(in).Tests
	if len(got) != 2 || got[0].Path != "a/gone_test.go" || got[0].Label != "test deleted" || got[1].Path != "web/src/x.test.tsx" || !strings.HasPrefix(got[1].Label, "test weakened") {
		t.Fatalf("tests %+v", got)
	}
}

func TestAFailingReadIsRecordedAsAnErrorNotAFailure(t *testing.T) {
	in := briefInputs{Errors: []string{"the task: gone"}, Layers: []briefLayer{{PR: 12, StatsErr: "git said no"}}}
	got := collectBriefSignals(in)
	joined := strings.Join(got.Errors, "|")
	if len(got.Errors) != 2 || !strings.Contains(joined, "the task: gone") || !strings.Contains(joined, "#12's diff: git said no") {
		t.Fatalf("errors %v", got.Errors)
	}
}

func TestABriefItemKeyIsStable(t *testing.T) {
	a := briefItemKey(BriefKindIrreversible, BriefSource{Type: BriefSourcePathRule, Ref: "migration", Text: "one text"}, []BriefAnchor{{Path: "x.sql", StartLine: 1}})
	b := briefItemKey(BriefKindIrreversible, BriefSource{Type: BriefSourcePathRule, Ref: "migration", Text: "other text"}, []BriefAnchor{{Path: "x.sql", StartLine: 9}})
	if a != b || len(a) != 40 {
		t.Fatalf("keys %s, %s", a, b)
	}
	if a == briefItemKey(BriefKindIrreversible, BriefSource{Type: BriefSourcePathRule, Ref: "migration"}, []BriefAnchor{{Path: "y.sql"}}) {
		t.Fatal("another file has the same key")
	}
	if a == briefItemKey(BriefKindDecision, BriefSource{Type: BriefSourcePathRule, Ref: "migration"}, []BriefAnchor{{Path: "x.sql"}}) {
		t.Fatal("another kind has the same key")
	}
}

// The plan the brief checks the change against is the newest approved one,
// completed included: an agent completes its plan before review approves.
func TestTheBriefsPlanIsTheNewestApprovedOrCompletedOne(t *testing.T) {
	db := newServiceTestStore(t)
	ctx := context.Background()
	createTask(t, db, "card-1")
	insert := func(id, name, status, markdown string) {
		t.Helper()
		if err := db.InsertPlanRevision(ctx, store.Plan{ID: id, TaskID: "card-1", Name: name, Title: "Plan " + name, Status: status, LatestRevision: 1},
			store.PlanRevision{ID: id + "-r1", PlanID: id, Revision: 1, Markdown: markdown}, nil); err != nil {
			t.Fatal(err)
		}
	}
	c := &ReviewRunCaller{engine: &ReviewPassService{db: db}}
	note := func(what string, err error) { t.Fatalf("%s: %v", what, err) }
	insert("pl-draft", "draft", "draft", "a draft")
	if got := c.approvedPlan(ctx, "card-1", note); got != nil {
		t.Fatalf("a draft plan was taken: %+v", got)
	}
	insert("pl-done", "done", "completed", "the agreed scope")
	got := c.approvedPlan(ctx, "card-1", note)
	if got == nil || got.ID != "pl-done" || got.Body != "the agreed scope" {
		t.Fatalf("a completed plan: %+v", got)
	}
}

// The brief is told of each pass that saw the requirements change or could
// not read them, and of no other.
func TestBriefSignalsHoldTheRequirementsChangesThePassesSaw(t *testing.T) {
	t.Parallel()
	manifest := func(r *ReviewRequirements) *string {
		m, _ := json.Marshal(ReviewPassManifest{Digest: "sha256:x", Requirements: r})
		s := string(m)
		return &s
	}
	passes := []store.ReviewLoopPass{
		{Pass: 1, Manifest: manifest(&ReviewRequirements{TaskID: "AG-1", Source: "jira", Key: "AG-1", Since: "the build started", Diff: "-old\n+new\n"})},
		{Pass: 2, Manifest: manifest(&ReviewRequirements{TaskID: "AG-1", Source: "jira", Key: "AG-1", Since: "pass 1"})},
		{Pass: 3, Manifest: manifest(&ReviewRequirements{TaskID: "AG-1", Source: "jira", Key: "AG-1", Since: "pass 2", Unread: "Jira answered 503"})},
		{Pass: 4},
	}
	got := collectBriefSignals(briefInputs{Requirements: briefRequirements(passes)}).Requirements
	want := []BriefRequirementsSignal{
		{Pass: 1, Key: "AG-1", Source: "Jira", Text: "The ticket changed since the build started.", Diff: "-old\n+new\n"},
		{Pass: 3, Key: "AG-1", Source: "Jira", Text: "Legato could not read AG-1 from Jira (Jira answered 503), so pass 3 used the last version it knew."},
	}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("signals %+v\nwant %+v", got, want)
	}
	if signals := collectBriefSignals(briefInputs{}); signals.Requirements != nil {
		t.Errorf("no passes: %+v", signals.Requirements)
	}
}
