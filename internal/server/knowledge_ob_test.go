package server

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/cpave3/legato/internal/service"
	"github.com/cpave3/legato/internal/storetest"
)

// obMachine is npm and node as shell scripts, in tools; npm installs ob into
// prefix/bin. state/node is node's version, state/fail makes npm install
// fail, and state/calls records npm's calls.
type obMachine struct {
	t                    *testing.T
	tools, prefix, state string
}

const obMachineNpm = `#!/bin/sh
PATH=/usr/bin:/bin
s="STATE"
echo "npm $*" >> "$s/calls"
case "$1 $2" in
"ls -g") if [ -f "$s/listed" ]; then printf '{"dependencies":{"obsidian-headless":{"version":"%s"}}}\n' "$(cat "$s/listed")"; else echo '{}'; exit 1; fi ;;
"prefix -g") echo "PREFIX" ;;
"install -g")
  if [ -f "$s/fail" ]; then echo "npm error code EACCES" >&2; echo "npm error path PREFIX/lib/node_modules" >&2; exit 243; fi
  mkdir -p "PREFIX/bin"; printf '#!/bin/sh\nexit 0\n' > "PREFIX/bin/ob"; chmod +x "PREFIX/bin/ob"
  echo "${3#obsidian-headless@}" > "$s/listed" ;;
*) exit 2 ;;
esac
`

func newObMachine(t *testing.T) *obMachine {
	t.Helper()
	root := t.TempDir()
	m := &obMachine{t: t, tools: filepath.Join(root, "tools"), prefix: filepath.Join(root, "prefix"), state: filepath.Join(root, "state")}
	for _, dir := range []string{m.tools, m.prefix, m.state} {
		if err := os.MkdirAll(dir, 0o755); err != nil {
			t.Fatal(err)
		}
	}
	r := strings.NewReplacer("STATE", m.state, "PREFIX", m.prefix)
	m.write(filepath.Join(m.tools, "npm"), r.Replace(obMachineNpm))
	m.write(filepath.Join(m.tools, "node"), r.Replace("#!/bin/sh\nPATH=/usr/bin:/bin\necho \"v$(cat STATE/node)\"\n"))
	m.set("node", "22.11.0")
	return m
}

func (m *obMachine) write(path, script string) {
	m.t.Helper()
	if err := os.WriteFile(path, []byte(script), 0o755); err != nil {
		m.t.Fatal(err)
	}
}

func (m *obMachine) set(name, value string) {
	m.t.Helper()
	if err := os.WriteFile(filepath.Join(m.state, name), []byte(value), 0o644); err != nil {
		m.t.Fatal(err)
	}
}

func (m *obMachine) npmCalls() string {
	data, _ := os.ReadFile(filepath.Join(m.state, "calls"))
	return string(data)
}

// withBin is the search path with npm's bin folder on it.
func (m *obMachine) withBin() string { return m.tools + ":" + filepath.Join(m.prefix, "bin") }

// obServer serves a knowledge base whose ob is found on path, with
// run_sync as given.
func obServer(t *testing.T, path string, runSync bool) *Server {
	t.Helper()
	db, err := storetest.Open(t, storetest.Path(t))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { db.Close() })
	k := obsidian(t.TempDir(), "")
	k.Obsidian.RunSync = runSync
	svc := service.NewKnowledgeService(db, knowledgeConfig(k), service.KnowledgeOptions{
		DataDir: t.TempDir(), Ob: service.NewObsidianHeadless(service.ObOptions{Path: path}),
	})
	srv := New(nil, nil, nil, ":0")
	srv.SetAuthToken("secret")
	srv.SetKnowledge(svc)
	return srv
}

func installOb(t *testing.T, srv *Server) (int, map[string]any) {
	t.Helper()
	rec := callAs(srv, "secret", http.MethodPost, "/api/knowledge/ob/install", "")
	var body map[string]any
	if err := json.Unmarshal(rec.Body.Bytes(), &body); err != nil {
		t.Fatalf("install: %d %s", rec.Code, rec.Body)
	}
	return rec.Code, body
}

func TestTheKnowledgeHealthSaysWhetherObIsInstalled(t *testing.T) {
	t.Parallel()
	m := newObMachine(t)
	srv := obServer(t, m.withBin(), true)
	got, ok := knowledgeHealthOf(t, srv)["ob"].(map[string]any)
	if !ok || got["found"] != false || got["path"] != "" || got["version"] != "" || got["tested"] != "0.0.14" ||
		got["npm_found"] != true || got["node_ok"] != true {
		t.Fatalf("ob = %v", got)
	}

	if code, body := installOb(t, srv); code != http.StatusOK {
		t.Fatalf("install: %d %v", code, body)
	}
	got = knowledgeHealthOf(t, srv)["ob"].(map[string]any)
	if got["found"] != true || got["version"] != "0.0.14" || got["path"] != filepath.Join(m.prefix, "bin", "ob") {
		t.Fatalf("ob once installed = %v", got)
	}
}

func TestTheKnowledgeHealthLeavesObOutWhileLegatoDoesNotRunObsidianSync(t *testing.T) {
	t.Parallel()
	m := newObMachine(t)
	srv := obServer(t, m.withBin(), false)
	if got, ok := knowledgeHealthOf(t, srv)["ob"]; !ok || got != nil {
		t.Fatalf("ob = %v (present %v)", got, ok)
	}
	if calls := m.npmCalls(); calls != "" {
		t.Fatalf("npm was asked %q", calls)
	}
}

func TestInstallingObRunsTheTestedNpmInstall(t *testing.T) {
	t.Parallel()
	m := newObMachine(t)
	srv := obServer(t, m.withBin(), true)
	code, body := installOb(t, srv)
	if code != http.StatusOK || body["installed"] != true || body["on_path"] != true || body["version"] != "0.0.14" {
		t.Fatalf("install: %d %v", code, body)
	}
	if !strings.Contains(m.npmCalls(), "npm install -g obsidian-headless@0.0.14\n") {
		t.Fatalf("npm was asked %q", m.npmCalls())
	}
	if code, body := installOb(t, srv); code != http.StatusConflict || body["error"] == "" {
		t.Fatalf("a second install: %d %v", code, body)
	}
}

func TestInstallingObSaysWhenNpmsBinFolderIsNotOnLegatosPath(t *testing.T) {
	t.Parallel()
	m := newObMachine(t)
	srv := obServer(t, m.tools, true)
	code, body := installOb(t, srv)
	bin := filepath.Join(m.prefix, "bin")
	if code != http.StatusOK || body["installed"] != true || body["on_path"] != false || body["bin_dir"] != bin ||
		body["message"] != "installed, but "+bin+" is not on Legato's PATH: add it and restart Legato" {
		t.Fatalf("install: %d %v", code, body)
	}
}

func TestInstallingObNeedsNpmAndNode22(t *testing.T) {
	t.Parallel()
	noNpm := newObMachine(t)
	if err := os.Remove(filepath.Join(noNpm.tools, "npm")); err != nil {
		t.Fatal(err)
	}
	oldNode := newObMachine(t)
	oldNode.set("node", "20.11.1")
	for name, m := range map[string]*obMachine{"no npm": noNpm, "node 20": oldNode} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			code, body := installOb(t, obServer(t, m.withBin(), true))
			if code != http.StatusUnprocessableEntity || body["command"] != service.ObInstallCommand ||
				!strings.Contains(body["error"].(string), "Node 22 or newer") {
				t.Fatalf("install: %d %v", code, body)
			}
			if strings.Contains(m.npmCalls(), "install") {
				t.Fatalf("npm was asked %q", m.npmCalls())
			}
		})
	}
}

func TestAFailedObInstallSaysWhatNpmSaid(t *testing.T) {
	t.Parallel()
	m := newObMachine(t)
	m.set("fail", "")
	code, body := installOb(t, obServer(t, m.withBin(), true))
	if code != http.StatusBadGateway || body["command"] != service.ObInstallCommand ||
		body["npm_error"] != "npm error path "+m.prefix+"/lib/node_modules" || body["error"] == "" {
		t.Fatalf("install: %d %v", code, body)
	}
}

func TestObIsInstalledOnlyWhileLegatoRunsObsidianSync(t *testing.T) {
	t.Parallel()
	m := newObMachine(t)
	code, body := installOb(t, obServer(t, m.withBin(), false))
	if code != http.StatusConflict || body["error"] != "turn on Legato runs Obsidian Sync first" {
		t.Fatalf("install: %d %v", code, body)
	}
	if calls := m.npmCalls(); calls != "" {
		t.Fatalf("npm was asked %q", calls)
	}
}

func TestTheReeveCanNeverInstallOb(t *testing.T) {
	t.Parallel()
	if got := ClassifyRequest(httptest.NewRequest(http.MethodPost, "/api/knowledge/ob/install", nil)); got.Class != ClassNever {
		t.Fatalf("class = %+v", got)
	}
}
