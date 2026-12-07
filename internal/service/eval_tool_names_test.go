package service

import (
	"go/scanner"
	"go/token"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// The eval engine never names an agent tool (spec LEG-905, AC 48): what an
// agent tool can do (report its tool calls, judge, run blind) is read from
// its adapter's capabilities, so a new tool joins by reporting them. This
// guard reads the code of every eval file, its comments left out, and fails
// on a tool's name in an identifier or a string.

// evalEngineFiles are the eval engine's code, by package. A pattern that
// matches nothing fails, so a renamed file is not left unguarded: put each
// new eval file where a pattern reaches it, or add a pattern.
var evalEngineFiles = []string{
	"internal/engine/workflow/eval*.go",
	"internal/engine/store/eval*.go",
	"internal/service/eval*.go",
	"internal/server/eval*.go",
	"internal/cli/eval*.go",
	"cmd/legato/eval*.go",
}

// agentToolNames are the agent tools' names, and the parts of them that
// would name one (an identifier such as claudeCode, a string such as
// "claude-code").
var agentToolNames = []string{"claude", "chimera", "codex", "antigravity", "opencode", "gemini"}

func TestTheEvalEngineNamesNoAgentTool(t *testing.T) {
	t.Parallel()
	root := filepath.Join("..", "..")
	for _, pattern := range evalEngineFiles {
		files, err := filepath.Glob(filepath.Join(root, pattern))
		if err != nil {
			t.Fatal(err)
		}
		checked := 0
		for _, file := range files {
			if strings.HasSuffix(file, "_test.go") {
				continue // tests may name tools as data
			}
			checked++
			for _, found := range agentToolNamesIn(t, file) {
				t.Errorf("%s names an agent tool: %s; read an adapter capability instead", found.position, found.text)
			}
		}
		if checked == 0 {
			t.Errorf("no eval engine file matches %s", pattern)
		}
	}
}

type toolNameUse struct {
	position token.Position
	text     string
}

// agentToolNamesIn finds an agent tool's name in a Go file's identifiers
// and literals, comments left out.
func agentToolNamesIn(t *testing.T, path string) []toolNameUse {
	t.Helper()
	src, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	fset := token.NewFileSet()
	file := fset.AddFile(path, fset.Base(), len(src))
	var s scanner.Scanner
	s.Init(file, src, func(pos token.Position, msg string) { t.Errorf("%s: %s", pos, msg) }, 0)
	var found []toolNameUse
	for {
		pos, tok, lit := s.Scan()
		if tok == token.EOF {
			return found
		}
		if tok != token.IDENT && tok != token.STRING && tok != token.CHAR {
			continue
		}
		lower := strings.ToLower(lit)
		for _, name := range agentToolNames {
			if strings.Contains(lower, name) {
				found = append(found, toolNameUse{position: fset.Position(pos), text: lit})
			}
		}
	}
}

func TestTheToolNameGuardFindsANameInCodeAndNotInComments(t *testing.T) {
	t.Parallel()
	path := filepath.Join(t.TempDir(), "eval_planted.go")
	if err := os.WriteFile(path, []byte("package x\n\n// Claude Code is fine in a comment.\nvar kind = \"claude-code\"\n\nfunc isChimera() bool { return false }\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	found := agentToolNamesIn(t, path)
	if len(found) != 2 || found[0].text != `"claude-code"` || found[1].text != "isChimera" {
		t.Fatalf("found = %+v; want the string and the identifier only", found)
	}
}
