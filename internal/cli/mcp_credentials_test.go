package cli_test

import (
	"context"
	"strings"
	"testing"

	"github.com/cpave3/legato/internal/cli"
	"github.com/cpave3/legato/internal/service"
)

type fakeCredentials struct {
	result   service.AccessResult
	requests []service.AccessRequest
}

func (f *fakeCredentials) Request(_ context.Context, req service.AccessRequest) (service.AccessResult, error) {
	f.requests = append(f.requests, req)
	return f.result, nil
}

func (f *fakeCredentials) Credentials() []service.CredentialSummary {
	return []service.CredentialSummary{{Name: "eleven", Profile: "secret"}}
}

func TestRequestAccessIsOfferedOnlyWithCredentials(t *testing.T) {
	t.Parallel()
	s := newTestStore(t)
	executionID := seedMCPAgent(t, s, "task1")
	for _, with := range []bool{false, true} {
		opts := cli.MCPOptions{Store: s, TaskID: "task1", ExecutionID: executionID}
		if with {
			opts.Credentials = &fakeCredentials{}
		}
		listed, err := connectMCP(t, opts).ListTools(context.Background(), nil)
		if err != nil {
			t.Fatal(err)
		}
		found := false
		for _, tool := range listed.Tools {
			if tool.Name == "request_access" {
				found = true
				if !strings.Contains(tool.Description, "eleven") {
					t.Errorf("the description does not name the credentials: %s", tool.Description)
				}
			}
		}
		if found != with {
			t.Fatalf("with credentials %v: request_access offered %v", with, found)
		}
	}
}

func TestRequestAccessSaysWhatToDoForEachOutcome(t *testing.T) {
	t.Parallel()
	s := newTestStore(t)
	executionID := seedMCPAgent(t, s, "task1")
	for status, want := range map[string][]string{
		service.AccessGranted: {"Granted", "legato credential exec eleven"},
		service.AccessPending: {"[legato approvals] ap-12345678", "continue with other work", "end your turn"},
		service.AccessDenied:  {"Denied", "use the free voice", "another way"},
	} {
		creds := &fakeCredentials{result: service.AccessResult{Status: status, ApprovalID: "ap-12345678", Reason: "use the free voice", Grant: "this session"}}
		session := connectMCP(t, cli.MCPOptions{Store: s, TaskID: "task1", ExecutionID: executionID, Credentials: creds})

		result := callMCP(t, session, "request_access", map[string]any{
			"credential": "eleven", "operations": []string{"read"}, "reason": "narrate the video", "blocking": true,
		})

		text := mcpText(result)
		for _, w := range want {
			if !strings.Contains(text, w) {
				t.Errorf("%s: %q does not say %q", status, text, w)
			}
		}
		req := creds.requests[0]
		if req.TaskID != "task1" || req.ExecutionID != executionID || req.Credential != "eleven" || req.Reason != "narrate the video" || !req.Blocking {
			t.Errorf("%s: request = %+v", status, req)
		}
	}
}

type namedCredentials struct {
	fakeCredentials
	list []service.CredentialSummary
}

func (n *namedCredentials) Credentials() []service.CredentialSummary { return n.list }

func TestTheGuidanceSaysHowToUseEachCredential(t *testing.T) {
	t.Parallel()
	text := cli.CredentialGuidance([]service.CredentialSummary{
		{Name: "legato_default", Profile: "ssh", Channels: []string{"ssh-agent"}},
		{Name: "eleven", Profile: "elevenlabs", Channels: []string{"http-proxy"}, Env: []string{"ELEVENLABS_API_KEY", "ELEVENLABS_BASE_URL"}},
		{Name: "grafana", Profile: "secret", Channels: []string{"helper"}},
	})
	for _, want := range []string{
		"legato_default", "run ssh", "up to a minute", "agent refused operation", "IdentityAgent", "IdentityFile",
		"eleven", "$ELEVENLABS_BASE_URL", "$ELEVENLABS_API_KEY", `"status": "pending"`,
		"grafana", "legato credential exec grafana",
		"[legato approvals]",
	} {
		if !strings.Contains(text, want) {
			t.Errorf("the guidance does not say %q:\n%s", want, text)
		}
	}
	if cli.CredentialGuidance(nil) != "" {
		t.Error("guidance with no credentials")
	}
}

func TestTheGuidanceSaysAzSignsItselfInWithAnAzureCredential(t *testing.T) {
	t.Parallel()
	text := cli.CredentialGuidance([]service.CredentialSummary{{Name: "azure-reader", Profile: "azure", Channels: []string{"helper"}}})
	for _, want := range []string{"azure-reader", "run az", "signs in", "az login", "[legato approvals]", "Outside Legato's sandbox"} {
		if !strings.Contains(text, want) {
			t.Errorf("the guidance does not say %q:\n%s", want, text)
		}
	}
	if strings.Contains(text, "legato credential exec azure-reader") {
		t.Errorf("the guidance tells the agent to sign in by hand:\n%s", text)
	}
}

func TestTheGuidanceSaysHowToSearchAndReadJira(t *testing.T) {
	t.Parallel()
	text := cli.CredentialGuidance([]service.CredentialSummary{{Name: "work-jira", Profile: "jira", Channels: []string{"http-proxy"},
		Env: []string{"WORK_JIRA_API_TOKEN", "WORK_JIRA_BASE_URL", "WORK_JIRA_EMAIL"}}})
	for _, want := range []string{
		"work-jira", `curl -su "$WORK_JIRA_EMAIL:$WORK_JIRA_API_TOKEN"`, "$WORK_JIRA_BASE_URL/rest/api/3/search/jql",
		"$WORK_JIRA_BASE_URL/rest/api/3/issue/", "project by key", `"status": "pending"`, "[legato approvals]", "placeholder",
	} {
		if !strings.Contains(text, want) {
			t.Errorf("the guidance does not say %q:\n%s", want, text)
		}
	}
}

func TestTheGuidanceSaysHowToSearchAndReadConfluence(t *testing.T) {
	t.Parallel()
	text := cli.CredentialGuidance([]service.CredentialSummary{{Name: "confluence", Profile: "confluence", Channels: []string{"http-proxy"},
		Env: []string{"CONFLUENCE_API_TOKEN", "CONFLUENCE_BASE_URL", "CONFLUENCE_EMAIL"}}})
	for _, want := range []string{
		"confluence", `curl -su "$CONFLUENCE_EMAIL:$CONFLUENCE_API_TOKEN"`, "$CONFLUENCE_BASE_URL/wiki/api/v2/pages/<ID>?body-format=storage",
		"/wiki/spaces/<SPACE>/pages/<ID>", "$CONFLUENCE_BASE_URL/wiki/rest/api/search?cql=", `"status": "pending"`, "[legato approvals]", "placeholder",
	} {
		if !strings.Contains(text, want) {
			t.Errorf("the guidance does not say %q:\n%s", want, text)
		}
	}
}

func TestTheServersInstructionsIncludeTheCredentials(t *testing.T) {
	t.Parallel()
	s := newTestStore(t)
	executionID := seedMCPAgent(t, s, "task1")
	creds := &namedCredentials{list: []service.CredentialSummary{{Name: "legato_default", Profile: "ssh", Channels: []string{"ssh-agent"}}}}
	opts := cli.MCPServerOptions(cli.MCPOptions{Store: s, TaskID: "task1", ExecutionID: executionID, Credentials: creds})
	if !strings.HasPrefix(opts.Instructions, cli.MCPGuidance) || !strings.Contains(opts.Instructions, "legato_default") {
		t.Fatalf("instructions = %s", opts.Instructions[len(opts.Instructions)-300:])
	}
}

func TestTheGuidanceNamesAVaultOfSSHKeysOnce(t *testing.T) {
	t.Parallel()
	text := cli.CredentialGuidance(
		[]service.CredentialSummary{
			{Name: "legato_default", Profile: "ssh", Channels: []string{"ssh-agent"}, Source: "op://Legato"},
			{Name: "proxmox_vms", Profile: "ssh", Channels: []string{"ssh-agent"}, Source: "op://Legato"},
		},
		service.CredentialSourceSummary{Vault: "op://Legato", Profiles: []string{"ssh"}, Channels: []string{"ssh-agent"}},
	)
	if strings.Count(text, "run ssh") != 1 {
		t.Errorf("the SSH paragraph is repeated:\n%s", text)
	}
	for _, want := range []string{"every SSH key in the 1Password vault Legato", "IdentityAgent"} {
		if !strings.Contains(text, want) {
			t.Errorf("the guidance does not say %q:\n%s", want, text)
		}
	}
	if strings.Contains(text, "proxmox_vms") {
		t.Errorf("keys of a vault are named one by one:\n%s", text)
	}
	if cli.CredentialGuidance(nil, service.CredentialSourceSummary{Vault: "op://Legato", Channels: []string{"ssh-agent"}}) == "" {
		t.Error("no guidance for a vault before it is listed")
	}
}

// vaultSecrets is the summary of a vault that gives keys and secrets.
var vaultSecrets = service.CredentialSourceSummary{Vault: "op://Legato", Profiles: []string{"ssh", "secret"}, Channels: []string{"ssh-agent", "helper"}}

func TestTheGuidanceNamesAVaultOfSecretsOnce(t *testing.T) {
	t.Parallel()
	text := cli.CredentialGuidance(
		[]service.CredentialSummary{
			{Name: "OpenAI", Profile: "secret", Channels: []string{"helper"}, Source: "op://Legato"},
			{Name: "proxmox_vms", Profile: "ssh", Channels: []string{"ssh-agent"}, Source: "op://Legato"},
		},
		vaultSecrets,
	)
	for _, want := range []string{"every SSH key in the 1Password vault Legato", "every API credential, password and login in the 1Password vault Legato", "legato credential list", "request_access", "legato credential exec <name>"} {
		if !strings.Contains(text, want) {
			t.Errorf("the guidance does not say %q:\n%s", want, text)
		}
	}
	if strings.Contains(text, "OpenAI") {
		t.Errorf("secrets of a vault are named one by one:\n%s", text)
	}
}

// vaultCredentials is a broker with a vault of keys and secrets.
type vaultCredentials struct{ fakeCredentials }

func (vaultCredentials) Sources() []service.CredentialSourceSummary {
	return []service.CredentialSourceSummary{vaultSecrets}
}

func TestRequestAccessNamesAVaultOfSecrets(t *testing.T) {
	t.Parallel()
	s := newTestStore(t)
	executionID := seedMCPAgent(t, s, "task1")
	listed, err := connectMCP(t, cli.MCPOptions{Store: s, TaskID: "task1", ExecutionID: executionID, Credentials: &vaultCredentials{}}).ListTools(context.Background(), nil)
	if err != nil {
		t.Fatal(err)
	}
	for _, tool := range listed.Tools {
		if tool.Name == "request_access" && !strings.Contains(tool.Description, "every API credential, password and login in the 1Password vault Legato, by its title") {
			t.Fatalf("description = %s", tool.Description)
		}
	}
}

func TestTheGuidanceSaysHowToWorkWithGitHub(t *testing.T) {
	t.Parallel()
	text := cli.CredentialGuidance([]service.CredentialSummary{{Name: "github", Profile: "github", Channels: []string{"http-proxy"},
		Env: []string{"LEGATO_GITHUB_TOKEN", "LEGATO_GITHUB_API_URL"}, Git: "https://github.com", Repositories: []string{"cpave3/legato"}}})
	for _, want := range []string{
		"cpave3/legato", "legato/$LEGATO_TASK_ID-", "request_access", "operation git.push", "github:cpave3/legato@refs/heads/legato/",
		"git push", "pending ap-", "[legato approvals]", "gh pr create works once the operator allows it for the branch", "pr.create without", "use --draft there", "gh pr edit, comment", "pr.write", "run the command again", "gh pr merge is not allowed",
	} {
		if !strings.Contains(text, want) {
			t.Errorf("the GitHub guidance does not say %q:\n%s", want, text)
		}
	}
	if strings.Contains(text, "through Legato's proxy): send its requests") {
		t.Errorf("GitHub got the plain proxy paragraph too:\n%s", text)
	}
}
