package service

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/cpave3/legato/internal/engine/credential"
)

func shipped(t *testing.T) map[string]CredentialProfile {
	t.Helper()
	profiles, err := LoadCredentialProfiles()
	if err != nil {
		t.Fatal(err)
	}
	return profiles
}

func TestLegatoShipsTheFourProfiles(t *testing.T) {
	t.Parallel()
	profiles := shipped(t)
	for _, name := range []string{"secret", "elevenlabs", "api-key", "ssh"} {
		if _, ok := profiles[name]; !ok {
			t.Errorf("no shipped profile %s", name)
		}
	}
	eleven := profiles["elevenlabs"]
	if eleven.Upstream != "https://api.elevenlabs.io" || eleven.Key.Header != "xi-api-key" || !listHas(eleven.Channels, ChannelHTTPProxy) || eleven.Inspector != "rest" {
		t.Fatalf("elevenlabs = %+v", eleven)
	}
	if eleven.Env["ELEVENLABS_API_KEY"] != "{placeholder}" || eleven.Env["ELEVENLABS_BASE_URL"] != "{base_url}" {
		t.Fatalf("elevenlabs env = %v", eleven.Env)
	}
	ssh := profiles["ssh"]
	if !listHas(ssh.Channels, ChannelSSHAgent) || ssh.Inspector != "ssh" || strings.Join(ssh.Accepts, ",") != "keypair" {
		t.Fatalf("ssh = %+v", ssh)
	}
}

func TestEveryElevenLabsRouteIsClassified(t *testing.T) {
	t.Parallel()
	eleven := shipped(t)["elevenlabs"]
	inspector := credential.RestInspector{Host: "api.elevenlabs.io", Routes: eleven.Routes}
	for _, tc := range []struct{ method, path, operation, resource string }{
		{"POST", "/v1/text-to-speech/JBFq", "tts.speak", "api.elevenlabs.io/voice/JBFq"},
		{"POST", "/v1/text-to-speech/JBFq/stream", "tts.speak", "api.elevenlabs.io/voice/JBFq"},
		{"POST", "/v1/text-to-speech/JBFq/with-timestamps", "tts.speak", "api.elevenlabs.io/voice/JBFq"},
		{"POST", "/v1/text-to-speech/JBFq/stream/with-timestamps", "tts.speak", "api.elevenlabs.io/voice/JBFq"},
		{"GET", "/v1/voices", "voices.read", "api.elevenlabs.io/v1/voices"},
		{"GET", "/v1/voices/JBFq", "voices.read", "api.elevenlabs.io/v1/voices/JBFq"},
		{"GET", "/v2/voices", "voices.read", "api.elevenlabs.io/v2/voices"},
		{"GET", "/v1/models", "models.read", "api.elevenlabs.io/v1/models"},
		{"GET", "/v1/user", "account.manage", "api.elevenlabs.io/v1/user"},
		{"GET", "/v1/user/subscription", "account.manage", "api.elevenlabs.io/v1/user/subscription"},
		{"POST", "/v1/workspace/members", "account.manage", "api.elevenlabs.io/v1/workspace/members"},
		{"GET", "/v1/service-accounts/abc/api-keys", "keys.manage", "api.elevenlabs.io/v1/service-accounts/abc/api-keys"},
		{"DELETE", "/v1/api-keys/abc", "keys.manage", "api.elevenlabs.io/v1/api-keys/abc"},
	} {
		route, _, ok := inspector.Match(tc.method, tc.path)
		if !ok || route.Operation != tc.operation {
			t.Errorf("%s %s: route %+v, %v; want %s", tc.method, tc.path, route, ok, tc.operation)
			continue
		}
		body := []byte(`{"text":"hello"}`)
		got, err := inspector.Classify(nil, credential.Call{Fields: map[string]string{"method": tc.method, "path": tc.path}, Body: body})
		if err != nil || got.Resource != tc.resource {
			t.Errorf("%s %s: resource %q, %v; want %q", tc.method, tc.path, got.Resource, err, tc.resource)
		}
		if tc.operation == "tts.speak" && got.Amounts["characters"] != 5 {
			t.Errorf("%s %s: characters %d", tc.method, tc.path, got.Amounts["characters"])
		}
	}
	for _, tc := range []struct{ method, path string }{
		{"POST", "/v1/voices/add"},
		{"DELETE", "/v1/voices/JBFq"},
		{"POST", "/v1/sound-generation"},
		{"GET", "/v1/history"},
	} {
		if _, _, ok := inspector.Match(tc.method, tc.path); ok {
			t.Errorf("%s %s matched a route; want it refused", tc.method, tc.path)
		}
	}
}

func TestTheAPIKeyProfileSplitsReadsFromWrites(t *testing.T) {
	t.Parallel()
	p := shipped(t)["api-key"]
	inspector := credential.RestInspector{Host: "api.example.com", Routes: p.Routes}
	for method, operation := range map[string]string{"GET": "http.read", "HEAD": "http.read", "POST": "http.write", "DELETE": "http.write", "PATCH": "http.write"} {
		route, _, ok := inspector.Match(method, "/v1/things/1")
		if !ok || route.Operation != operation {
			t.Errorf("%s: %+v, want %s", method, route, operation)
		}
	}
}

func TestAProfileWithAnUnknownChannelOrBadRoutesIsRefused(t *testing.T) {
	t.Parallel()
	for name, body := range map[string]string{
		"unknown channel":     "name: x\nchannels: [carrier-pigeon]\n",
		"proxy, no inspector": "name: x\nchannels: [http-proxy]\nupstream: https://a.example\nkey: {header: X}\nroutes: [{method: GET, path: /x, operation: r}]\n",
		"proxy, no routes":    "name: x\nchannels: [http-proxy]\ninspector: rest\nupstream: https://a.example\nkey: {header: X}\n",
		"bad route":           "name: x\nchannels: [http-proxy]\ninspector: rest\nupstream: https://a.example\nkey: {header: X}\nroutes: [{method: GET, path: x, operation: r}]\n",
		"http upstream":       "name: x\nchannels: [http-proxy]\ninspector: rest\nupstream: http://a.example\nkey: {header: X}\nroutes: [{method: GET, path: /x, operation: r}]\n",
		"ssh, not keypair":    "name: x\nchannels: [ssh-agent]\ninspector: ssh\naccepts: [value]\n",
	} {
		dir := t.TempDir()
		if err := os.WriteFile(filepath.Join(dir, "x.yaml"), []byte(body), 0o600); err != nil {
			t.Fatal(err)
		}
		if _, err := LoadCredentialProfiles(dir); err == nil {
			t.Errorf("%s: loaded", name)
		}
	}
}

// overrideProfile writes a copy of a shipped profile into dir, with edit
// applied to its text, and returns the file's path.
func overrideProfile(t *testing.T, dir, name string, edit func(string) string) string {
	t.Helper()
	data, err := shippedProfiles.ReadFile("credential_profiles/" + name + ".yaml")
	if err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(dir, name+".yaml")
	if err := os.WriteFile(path, []byte(edit(string(data))), 0o600); err != nil {
		t.Fatal(err)
	}
	return path
}

// withoutActor is a profile's text without its lookup's actor line, as a
// copy made before Legato needed it reads.
func withoutActor(text string) string {
	return strings.Replace(text, `    actor: "$.app_slug"`+"\n", "", 1)
}

func TestAnOverrideOfAGitHubProfileThatNamesNoAppIsNamedWithItsFileAndTheLineToAdd(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	path := overrideProfile(t, dir, "github-reviewer", withoutActor)
	// An override that keeps the line, and one of a profile that is not
	// GitHub's, are not named.
	overrideProfile(t, dir, "github", func(s string) string { return s })
	overrideProfile(t, dir, "api-key", func(s string) string { return s })
	profiles, err := LoadCredentialProfiles(dir)
	if err != nil {
		t.Fatal(err)
	}
	got := ProfilesNamingNoApp(profiles)
	if len(got) != 1 || got[0].Name != "github-reviewer" || got[0].Source != path {
		t.Fatalf("profiles naming no App = %+v", got)
	}
	problem := got[0].AppProblem()
	for _, want := range []string{"github-reviewer", path, "review passes and their answers cannot post", "its App's own posts from a copy", `actor: "$.app_slug"`, "jwt_exchange.lookup"} {
		if !strings.Contains(problem, want) {
			t.Errorf("problem lacks %q: %s", want, problem)
		}
	}
	if ProfilesNamingNoApp(shipped(t)) != nil {
		t.Error("the shipped profiles name no App")
	}
}

func TestEveryJiraRouteIsClassified(t *testing.T) {
	t.Parallel()
	jira := shipped(t)["jira"]
	if jira.Key.Scheme != credential.SchemeBasic || jira.Key.Header != "Authorization" || !listHas(jira.Channels, ChannelHTTPProxy) {
		t.Fatalf("jira = %+v", jira)
	}
	inspector := credential.RestInspector{Host: "x.atlassian.net", Routes: jira.Routes}
	createBody := `{"fields":{"project":{"key":"AG"},"summary":"s","issuetype":{"name":"Bug"}}}`
	for _, tc := range []struct{ method, path, operation, resource string }{
		{"GET", "/rest/api/3/search/jql", "search", "x.atlassian.net/rest/api/3/search/jql"},
		{"POST", "/rest/api/3/search/jql", "search", "x.atlassian.net/rest/api/3/search/jql"},
		{"POST", "/rest/api/3/search/approximate-count", "search", "x.atlassian.net/rest/api/3/search/approximate-count"},
		{"GET", "/rest/api/3/issue/picker", "search", "x.atlassian.net/rest/api/3/issue/picker"},
		{"GET", "/rest/api/3/issue/AG-12", "read", "x.atlassian.net/issue/AG-12"},
		{"GET", "/rest/api/3/issue/AG-12/comment", "read", "x.atlassian.net/issue/AG-12"},
		{"GET", "/rest/api/3/issue/AG-12/transitions", "read", "x.atlassian.net/issue/AG-12"},
		{"GET", "/rest/api/3/project/AG", "read", "x.atlassian.net/rest/api/3/project/AG"},
		{"GET", "/rest/api/3/issue/createmeta/AG/issuetypes", "read", "x.atlassian.net/issue/createmeta"},
		{"GET", "/rest/api/3/myself", "read", "x.atlassian.net/rest/api/3/myself"},
		{"GET", "/rest/agile/1.0/board", "read", "x.atlassian.net/rest/agile/1.0/board"},
		{"POST", "/rest/api/3/issue/AG-12/comment", "comment", "x.atlassian.net/issue/AG-12"},
		{"POST", "/rest/api/3/issue/AG-12/transitions", "transition", "x.atlassian.net/issue/AG-12"},
		{"POST", "/rest/api/3/issue", "create", "x.atlassian.net/project/AG"},
		{"POST", "/rest/api/3/issue/bulk", "create", "x.atlassian.net/rest/api/3/issue/bulk"},
		// An issue's other writes are named as its reads are (LEG-1116).
		{"PUT", "/rest/api/3/issue/AG-12", "write", "x.atlassian.net/issue/AG-12"},
		{"DELETE", "/rest/api/3/issue/AG-12", "write", "x.atlassian.net/issue/AG-12"},
		{"PUT", "/rest/api/3/issue/AG-12/assignee", "write", "x.atlassian.net/issue/AG-12"},
		{"POST", "/rest/api/3/issue/AG-12/worklog", "write", "x.atlassian.net/issue/AG-12"},
		{"PUT", "/rest/api/3/issue/AG-12/comment/10001", "write", "x.atlassian.net/issue/AG-12"},
		{"PUT", "/rest/api/3/project/AG", "write", "x.atlassian.net/rest/api/3/project/AG"},
		{"POST", "/rest/servicedeskapi/request", "write", "x.atlassian.net/rest/servicedeskapi/request"},
	} {
		route, _, ok := inspector.Match(tc.method, tc.path)
		if !ok || route.Operation != tc.operation {
			t.Errorf("%s %s: route %+v, %v; want %s", tc.method, tc.path, route, ok, tc.operation)
			continue
		}
		got, err := inspector.Classify(nil, credential.Call{Fields: map[string]string{"method": tc.method, "path": tc.path}, Body: []byte(createBody)})
		if err != nil || got.Resource != tc.resource {
			t.Errorf("%s %s: resource %q, %v; want %q", tc.method, tc.path, got.Resource, err, tc.resource)
		}
	}
}

func TestEveryConfluenceRouteIsClassified(t *testing.T) {
	t.Parallel()
	confluence := shipped(t)["confluence"]
	if confluence.Key.Scheme != credential.SchemeBasic || confluence.Key.Header != "Authorization" || !listHas(confluence.Channels, ChannelHTTPProxy) || confluence.Inspector != "rest" {
		t.Fatalf("confluence = %+v", confluence)
	}
	if confluence.Env["{NAME}_API_TOKEN"] != "{placeholder}" || confluence.Env["{NAME}_BASE_URL"] != "{base_url}" || confluence.Env["{NAME}_EMAIL"] != "{username}" {
		t.Fatalf("confluence env = %v", confluence.Env)
	}
	inspector := credential.RestInspector{Host: "x.atlassian.net", Routes: confluence.Routes}
	for _, tc := range []struct{ method, path, operation, resource string }{
		{"GET", "/wiki/rest/api/search", "search", "x.atlassian.net/wiki/rest/api/search"},
		{"GET", "/wiki/rest/api/content/search", "search", "x.atlassian.net/wiki/rest/api/content/search"},
		{"GET", "/wiki/api/v2/pages/941359136", "read", "x.atlassian.net/page/941359136"},
		{"GET", "/wiki/api/v2/pages/941359136/children", "read", "x.atlassian.net/page/941359136"},
		{"GET", "/wiki/api/v2/pages", "read", "x.atlassian.net/wiki/api/v2/pages"},
		{"GET", "/wiki/api/v2/spaces", "read", "x.atlassian.net/wiki/api/v2/spaces"},
		{"GET", "/wiki/rest/api/content/941359136", "read", "x.atlassian.net/content/941359136"},
		{"GET", "/wiki/rest/api/content/941359136/child/page", "read", "x.atlassian.net/content/941359136"},
		{"GET", "/wiki/rest/api/space/AGENTX", "read", "x.atlassian.net/wiki/rest/api/space/AGENTX"},
		{"POST", "/wiki/api/v2/pages", "write", "x.atlassian.net/wiki/api/v2/pages"},
		{"PUT", "/wiki/api/v2/pages/941359136", "write", "x.atlassian.net/wiki/api/v2/pages/941359136"},
		{"DELETE", "/wiki/rest/api/content/941359136", "write", "x.atlassian.net/wiki/rest/api/content/941359136"},
		{"POST", "/wiki/rest/api/search", "write", "x.atlassian.net/wiki/rest/api/search"},
		// Jira is not Confluence: a confluence credential reads no Jira.
		{"GET", "/rest/api/3/issue/AG-12", "write", "x.atlassian.net/rest/api/3/issue/AG-12"},
		// The site's own pages are not the API.
		{"GET", "/wiki/spaces/AGENTX/pages/941359136", "write", "x.atlassian.net/wiki/spaces/AGENTX/pages/941359136"},
	} {
		route, _, ok := inspector.Match(tc.method, tc.path)
		if !ok || route.Operation != tc.operation {
			t.Errorf("%s %s: route %+v, %v; want %s", tc.method, tc.path, route, ok, tc.operation)
			continue
		}
		got, err := inspector.Classify(nil, credential.Call{Fields: map[string]string{"method": tc.method, "path": tc.path}})
		if err != nil || got.Resource != tc.resource {
			t.Errorf("%s %s: resource %q, %v; want %q", tc.method, tc.path, got.Resource, err, tc.resource)
		}
	}
	rules := map[string]string{}
	for _, rule := range confluence.Policy {
		for _, op := range rule.Operation {
			rules[op] = rule.Approve
		}
	}
	if rules["search"] != "auto" || rules["read"] != "auto" || rules["write"] != "request" {
		t.Fatalf("confluence policy = %+v", confluence.Policy)
	}
}
