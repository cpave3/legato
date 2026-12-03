package events

import (
	"go/ast"
	"go/parser"
	"go/token"
	"os"
	"strings"
	"testing"
)

// docs/ai/state-wiring.md says, for every event type, who publishes it,
// who acts on it and how a missed one is made up for (LEG-780). A type
// added without a row there fails here.
func TestEveryEventTypeIsInTheStateWiringDoc(t *testing.T) {
	t.Parallel()
	doc, err := os.ReadFile("../../../docs/ai/state-wiring.md")
	if err != nil {
		t.Fatal(err)
	}
	file, err := parser.ParseFile(token.NewFileSet(), "bus.go", nil, 0)
	if err != nil {
		t.Fatal(err)
	}
	var names []string
	for _, decl := range file.Decls {
		gen, ok := decl.(*ast.GenDecl)
		if !ok || gen.Tok != token.CONST {
			continue
		}
		for _, spec := range gen.Specs {
			for _, name := range spec.(*ast.ValueSpec).Names {
				if strings.HasPrefix(name.Name, "Event") {
					names = append(names, name.Name)
				}
			}
		}
	}
	if len(names) < 40 {
		t.Fatalf("found %d event types in bus.go: the parse is wrong", len(names))
	}
	for _, name := range names {
		if !strings.Contains(string(doc), "`"+name+"`") {
			t.Errorf("docs/ai/state-wiring.md has no row for `%s`", name)
		}
	}
}
