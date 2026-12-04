package credential

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

// failingGitBackend is gitBackend with a placeholder lookup or a broker
// check that fails.
type failingGitBackend struct {
	*gitBackend
	resolveErr, authorizeErr error
}

func (f *failingGitBackend) ResolvePlaceholder(ctx context.Context, placeholder string) (string, Execution, bool, error) {
	if f.resolveErr != nil {
		return "", Execution{}, false, f.resolveErr
	}
	return f.gitBackend.ResolvePlaceholder(ctx, placeholder)
}

func (f *failingGitBackend) Authorize(ctx context.Context, use ProxyUse) (Decision, error) {
	if f.authorizeErr != nil {
		return Decision{}, f.authorizeErr
	}
	return f.gitBackend.Authorize(ctx, use)
}

// The token and pr-ready endpoints refuse alike: a request without this
// credential's key, a key Legato cannot check, a body or repository it
// cannot read, a use the broker cannot check, and one it does not allow,
// which says whether the operator was asked. None of them gets a token or
// changes a pull request.
func TestTheTokenAndPRReadyEndpointsRefuseAlike(t *testing.T) {
	endpoints := []struct {
		path, body, operation string
	}{
		{"/c/github/token", `{"repo":"cpave3/legato","operation":"pr.write"}`, "pr.write"},
		{"/c/github/pr-ready", `{"repo":"cpave3/legato","number":7}`, "pr.ready"},
	}
	cases := []struct {
		name    string
		key     string
		body    string // replaces the endpoint's body when set
		setup   func(f *failingGitBackend)
		status  int
		want    map[string]string // fields the answer must hold
		noField string            // a field the answer must not hold
	}{
		{name: "no key", status: 401},
		{name: "another credential's key", key: "lgk_other", status: 401},
		{name: "a key Legato cannot check", key: "lgk_one", setup: func(f *failingGitBackend) { f.resolveErr = errors.New("db down") }, status: 500},
		{name: "a body that is not JSON", key: "lgk_one", body: "{", status: 400},
		{name: "a repository that is not owner/name", key: "lgk_one", body: `{"repo":"legato","operation":"pr.write","number":7}`, status: 400},
		{name: "a repository with a path in it", key: "lgk_one", body: `{"repo":"../etc/passwd","operation":"pr.write","number":7}`, status: 400},
		{name: "a repository owner of ..", key: "lgk_one", body: `{"repo":"../legato","operation":"pr.write","number":7}`, status: 400},
		{name: "a repository name of .", key: "lgk_one", body: `{"repo":"cpave3/.","operation":"pr.write","number":7}`, status: 400},
		{name: "a use the broker cannot check", key: "lgk_one", setup: func(f *failingGitBackend) { f.authorizeErr = errors.New("db down") }, status: 500},
		{
			name: "a use the broker refuses", key: "lgk_one",
			setup: func(f *failingGitBackend) {
				f.decide = func(ProxyUse) Decision { return Decision{Reason: "no rule allows it"} }
			},
			status: 403, want: map[string]string{"status": "denied", "error": "no rule allows it", "resource": "github:cpave3/legato"}, noField: "approval",
		},
		{
			name: "a refusal without a reason", key: "lgk_one",
			setup:  func(f *failingGitBackend) { f.decide = func(ProxyUse) Decision { return Decision{} } },
			status: 403, want: map[string]string{"status": "denied", "error": "not allowed"},
		},
		{
			name: "a use waiting for the operator", key: "lgk_one",
			setup: func(f *failingGitBackend) {
				f.decide = func(ProxyUse) Decision { return Decision{Pending: true, ApprovalID: "ap-1", Reason: "asked"} }
			},
			status: 403, want: map[string]string{"status": "pending", "approval": "ap-1", "error": "asked"},
		},
	}
	github := httptest.NewTLSServer(http.NotFoundHandler())
	t.Cleanup(github.Close)
	for _, ep := range endpoints {
		for _, tc := range cases {
			t.Run(ep.path+"/"+tc.name, func(t *testing.T) {
				git := gitTestBackend()
				git.placeholders["lgk_other"] = "other"
				backend := &failingGitBackend{gitBackend: git}
				if tc.setup != nil {
					tc.setup(backend)
				}
				proxy := gitProxy(t, git, github)
				// gitProxy serves the gitBackend; serve the wrapper instead.
				proxy.Config.Handler.(*HTTPProxy).Backend = backend
				body := ep.body
				if tc.body != "" {
					body = tc.body
				}
				req, _ := http.NewRequest("POST", proxy.URL+ep.path, strings.NewReader(body))
				if tc.key != "" {
					req.Header.Set("Authorization", "Bearer "+tc.key)
				}
				resp, err := http.DefaultClient.Do(req)
				if err != nil {
					t.Fatal(err)
				}
				defer resp.Body.Close()
				var got map[string]string
				_ = json.NewDecoder(resp.Body).Decode(&got)
				if resp.StatusCode != tc.status || got["error"] == "" {
					t.Fatalf("status %d body %v; want %d with an error", resp.StatusCode, got, tc.status)
				}
				for k, v := range tc.want {
					if got[k] != v {
						t.Errorf("%s = %q; want %q (body %v)", k, got[k], v, got)
					}
				}
				if tc.want != nil && got["operation"] != ep.operation {
					t.Errorf("operation = %q; want %q", got["operation"], ep.operation)
				}
				if _, ok := got[tc.noField]; tc.noField != "" && ok {
					t.Errorf("body holds %s: %v", tc.noField, got)
				}
				if len(git.readUses) != 0 || len(git.ready) != 0 {
					t.Fatalf("a refused request got a token %v or changed a pull request %v", git.readUses, git.ready)
				}
			})
		}
	}
}

// Only POST reaches either endpoint.
func TestTheTokenAndPRReadyEndpointsTakeOnlyPOST(t *testing.T) {
	github := httptest.NewTLSServer(http.NotFoundHandler())
	t.Cleanup(github.Close)
	proxy := gitProxy(t, gitTestBackend(), github)
	for path, status := range map[string]int{"/c/github/token": 405, "/c/github/pr-ready": 404} {
		req, _ := http.NewRequest("GET", proxy.URL+path, nil)
		req.Header.Set("Authorization", "Bearer lgk_one")
		resp, err := http.DefaultClient.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		resp.Body.Close()
		if resp.StatusCode != status {
			t.Errorf("GET %s: %d; want %d", path, resp.StatusCode, status)
		}
	}
}

// The pr-opened endpoint reads a repository as the token and pr-ready
// endpoints do: owner/name, neither part . or ..
func TestThePROpenedEndpointRefusesARepositoryTheOthersRefuse(t *testing.T) {
	github := httptest.NewTLSServer(http.NotFoundHandler())
	t.Cleanup(github.Close)
	for _, repo := range []string{"legato", "../legato", "cpave3/..", "cpave3/."} {
		t.Run(repo, func(t *testing.T) {
			git := gitTestBackend()
			proxy := gitProxy(t, git, github)
			body := `{"repo":"` + repo + `","branch":"feature"}`
			req, _ := http.NewRequest("POST", proxy.URL+"/c/github/pr-opened", strings.NewReader(body))
			req.Header.Set("Authorization", "Bearer lgk_one")
			resp, err := http.DefaultClient.Do(req)
			if err != nil {
				t.Fatal(err)
			}
			resp.Body.Close()
			if resp.StatusCode != http.StatusBadRequest {
				t.Fatalf("status %d; want 400 for %q", resp.StatusCode, repo)
			}
		})
	}
}
