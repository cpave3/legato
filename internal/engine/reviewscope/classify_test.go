package reviewscope

import (
	"reflect"
	"testing"
)

func TestSkimRulesMatchEveryListEntry(t *testing.T) {
	t.Parallel()
	tests := []struct {
		path   string
		reason string
	}{
		{"go.sum", "lockfile"},
		{"pnpm-lock.yaml", "lockfile"},
		{"web/package-lock.json", "lockfile"},
		{"yarn.lock", "lockfile"},
		{"crates/x/Cargo.lock", "lockfile"},
		{"poetry.lock", "lockfile"},
		{"uv.lock", "lockfile"},
		{"Gemfile.lock", "lockfile"},
		{"php/composer.lock", "lockfile"},
		{"api/v1/user.pb.go", "generated"},
		{"py/user_pb2.py", "generated"},
		{"web/src/api.gen.ts", "generated"},
		{"schema.generated.json", "generated"},
		{"static/app.min.js", "generated"},
		{"static/app.min.css", "generated"},
		{"web/src/__snapshots__/card.test.tsx.snap", "generated"},
		{"vendor/github.com/x/y.go", "vendored"},
		{"node_modules/react/index.js", "vendored"},
		{"packages/app/node_modules/x/index.js", "vendored"},
		{"dist/app.js", "built"},
		{"internal/server/static/dist/index.html", "built"},
		{"build/out.bin", "built"},
	}
	for _, tt := range tests {
		t.Run(tt.path, func(t *testing.T) {
			t.Parallel()
			got := Classify(SkimRules(), tt.path)
			if len(got) == 0 {
				t.Fatalf("Classify(%q) matched nothing; want reason %q", tt.path, tt.reason)
			}
			if got[0].Reason != tt.reason {
				t.Fatalf("Classify(%q)[0].Reason = %q; want %q (all: %v)", tt.path, got[0].Reason, tt.reason, got)
			}
		})
	}
}

func TestSkimRulesLeaveSourceAlone(t *testing.T) {
	t.Parallel()
	for _, path := range []string{
		"main.go",
		"go.mod",
		"package.json",
		"internal/service/review_pass.go",
		"web/src/lib/build.ts",
		"docs/dist.md",
		"go.sum.bak",
		"lockfile.go",
		"app.min.go.txt/real.go",
	} {
		if got := Classify(SkimRules(), path); len(got) != 0 {
			t.Errorf("Classify(%q) = %v; want no match", path, got)
		}
	}
}

func TestClassifyReturnsEveryMatchInRuleOrder(t *testing.T) {
	t.Parallel()
	rules := []Rule{
		{Glob: "*.go", Reason: "go"},
		{Glob: "vendor/**", Reason: "vendored"},
		{Glob: "**/*.pb.go", Reason: "generated"},
		{Glob: "*.ts", Reason: "ts"},
	}
	got := Classify(rules, "vendor/x/y.pb.go")
	want := []Match{
		{Glob: "*.go", Reason: "go"},
		{Glob: "vendor/**", Reason: "vendored"},
		{Glob: "**/*.pb.go", Reason: "generated"},
	}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("Classify = %v; want %v", got, want)
	}
}

func TestAGlobWithASlashIsAnchoredAtTheRoot(t *testing.T) {
	t.Parallel()
	rules := []Rule{{Glob: "vendor/**", Reason: "vendored"}}
	if got := Classify(rules, "web/vendor/x.js"); len(got) != 0 {
		t.Fatalf("Classify = %v; want no match", got)
	}
}

func TestCheckRulesRefusesABadGlob(t *testing.T) {
	t.Parallel()
	if err := CheckRules([]Rule{{Glob: "a[", Reason: "x"}}); err == nil {
		t.Fatal("CheckRules accepted a[")
	}
	if err := CheckRules([]Rule{{Glob: "", Reason: "x"}}); err == nil {
		t.Fatal("CheckRules accepted an empty glob")
	}
	if err := CheckRules([]Rule{{Glob: "*.go"}}); err == nil {
		t.Fatal("CheckRules accepted a rule with no reason")
	}
	if err := CheckRules(SkimRules()); err != nil {
		t.Fatalf("CheckRules(SkimRules()) = %v", err)
	}
}

func TestSkimRulesIsACopy(t *testing.T) {
	t.Parallel()
	rules := SkimRules()
	rules[0].Glob = "changed"
	if SkimRules()[0].Glob == "changed" {
		t.Fatal("SkimRules returned the package's own slice")
	}
}
