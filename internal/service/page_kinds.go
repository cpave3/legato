package service

import (
	"net/url"
	"regexp"
	"strconv"
	"strings"
)

// The page registry (LEG-795): what kind of page an address is, and the
// values it gives, for the browser extension's sidebar. GitHub's pages are
// read here; a ticket provider's from the site and key pattern it reports
// (TicketProviders), so a provider that reports a site is read with no
// change here. Any other page is its site, site:<host>.

// PageKind is a kind of page the sidebar reads. Favourite workflows are kept
// per kind.
type PageKind struct {
	// ID is <site>.<kind>, such as github.pr, or site:<host>.
	ID string `json:"id"`
	// Site is what the operator calls the site: GitHub, Jira, a host.
	Site string `json:"site"`
	// Label names one such page; Plural names them, after "on".
	Label  string `json:"label"`
	Plural string `json:"plural"`
}

// PageValue is a value a page gives a workflow's inputs: by name, or for
// task and repository by type.
type PageValue struct {
	Name  string `json:"name"`
	Type  string `json:"type"`
	Value string `json:"value"`
	// Note says where Legato found it, when it was not on the page.
	Note string `json:"note,omitempty"`
	// Pending is a task not on the board yet: a run imports the ticket.
	Pending bool `json:"pending,omitempty"`
}

// PageTicket is the ticket a provider's page shows.
type PageTicket struct {
	Provider string `json:"provider"`
	Key      string `json:"key"`
}

// ReadPageResult is what an address says by itself, before Legato looks
// anything up.
type ReadPageResult struct {
	Kind PageKind
	// ID is how the sidebar names the page: cpave3/legato #567, AG-9804.
	ID     string
	Values []PageValue
	Ticket *PageTicket
	// Repo, PR and Issue are GitHub's, when the page is one of its.
	Repo      string
	PR, Issue int
}

var (
	githubPR    = PageKind{ID: "github.pr", Site: "GitHub", Label: "Pull request", Plural: "pull requests"}
	githubIssue = PageKind{ID: "github.issue", Site: "GitHub", Label: "Issue", Plural: "issues"}
	githubRepo  = PageKind{ID: "github.repo", Site: "GitHub", Label: "Repository", Plural: "repositories"}
)

// ticketNouns are what each provider calls one of its tickets, where it is
// not "ticket".
var ticketNouns = map[string]string{"jira": "issue", "burnlite": "task"}

// githubReserved are the first path segments of github.com that are not an
// owner.
var githubReserved = map[string]bool{
	"about": true, "apps": true, "codespaces": true, "collections": true, "contact": true, "customer-stories": true,
	"dashboard": true, "enterprise": true, "events": true, "explore": true, "features": true, "issues": true,
	"login": true, "logout": true, "marketplace": true, "new": true, "notifications": true, "orgs": true,
	"organizations": true, "pricing": true, "pulls": true, "search": true, "settings": true, "sponsors": true,
	"topics": true, "trending": true, "users": true,
}

var githubName = regexp.MustCompile(`^[A-Za-z0-9_.-]+$`)

// PageKinds are the kinds the registry reads now: GitHub's, then each
// provider's that has a site.
func PageKinds(providers []TicketProviderInfo) []PageKind {
	kinds := []PageKind{githubPR, githubIssue, githubRepo}
	for _, provider := range providers {
		kinds = append(kinds, ticketKind(provider))
	}
	return kinds
}

func ticketKind(provider TicketProviderInfo) PageKind {
	noun := ticketNouns[provider.Name]
	if noun == "" {
		noun = "ticket"
	}
	label := provider.Label
	if label == "" {
		label = provider.Name
	}
	return PageKind{ID: provider.Name + "." + noun, Site: label, Label: label + " " + noun, Plural: label + " " + noun + "s"}
}

func siteKind(host string) PageKind {
	return PageKind{ID: "site:" + host, Site: host, Label: "Page", Plural: host}
}

// ReadPage reads an address: its kind, the values it gives and how the
// sidebar names it. key is a ticket key the extension read from the page
// itself (Burnlite's open drawer), checked against the provider's pattern.
// A page that is not http(s) has no kind.
func ReadPage(raw, key string, providers []TicketProviderInfo) ReadPageResult {
	u, err := url.Parse(raw)
	if err != nil || (u.Scheme != "http" && u.Scheme != "https") || u.Host == "" {
		return ReadPageResult{}
	}
	if u.Scheme == "https" && strings.EqualFold(u.Host, "github.com") {
		if read, ok := readGitHub(u); ok {
			return read
		}
	}
	origin := u.Scheme + "://" + strings.ToLower(u.Host)
	for _, provider := range providers {
		if strings.TrimRight(strings.ToLower(provider.WebOrigin), "/") != origin {
			continue
		}
		if ticket := ticketKey(provider, u, key); ticket != "" {
			return ReadPageResult{
				Kind:   ticketKind(provider),
				ID:     ticket + " · " + ticketKind(provider).Site,
				Values: []PageValue{{Name: "ticket", Type: "string", Value: ticket}, {Name: "provider", Type: "string", Value: provider.Name}},
				Ticket: &PageTicket{Provider: provider.Name, Key: ticket},
			}
		}
	}
	host := strings.ToLower(u.Host)
	return ReadPageResult{Kind: siteKind(host), ID: host}
}

func readGitHub(u *url.URL) (ReadPageResult, bool) {
	parts := strings.Split(strings.Trim(u.Path, "/"), "/")
	if len(parts) < 2 || githubReserved[strings.ToLower(parts[0])] || !githubName.MatchString(parts[0]) || !githubName.MatchString(parts[1]) {
		return ReadPageResult{}, false
	}
	repo := parts[0] + "/" + parts[1]
	repoValue := PageValue{Name: "repo", Type: "string", Value: repo}
	if len(parts) >= 4 {
		if number, err := strconv.Atoi(parts[3]); err == nil && number > 0 && strconv.Itoa(number) == parts[3] {
			switch parts[2] {
			case "pull":
				return ReadPageResult{Kind: githubPR, ID: repo + " #" + parts[3], Repo: repo, PR: number,
					Values: []PageValue{repoValue, {Name: "pr_number", Type: "integer", Value: parts[3]}}}, true
			case "issues":
				return ReadPageResult{Kind: githubIssue, ID: repo + " #" + parts[3], Repo: repo, Issue: number,
					Values: []PageValue{repoValue, {Name: "issue_number", Type: "integer", Value: parts[3]}}}, true
			}
		}
	}
	return ReadPageResult{Kind: githubRepo, ID: repo, Repo: repo, Values: []PageValue{repoValue}}, true
}

// ticketKey is the ticket a provider's page shows: the key the extension
// read, else the address's (Jira's /browse/<KEY> or ?selectedIssue=,
// Burnlite's /<KEY> or ?item=), when it matches the provider's pattern.
func ticketKey(provider TicketProviderInfo, u *url.URL, key string) string {
	pattern, err := regexp.Compile(provider.KeyPattern)
	if err != nil {
		return ""
	}
	candidates := []string{key}
	path := strings.Trim(u.Path, "/")
	if rest, ok := strings.CutPrefix(path, "browse/"); ok {
		candidates = append(candidates, strings.SplitN(rest, "/", 2)[0])
	}
	if !strings.Contains(path, "/") {
		candidates = append(candidates, path)
	}
	candidates = append(candidates, u.Query().Get("selectedIssue"), u.Query().Get("item"))
	for _, candidate := range candidates {
		candidate = strings.ToUpper(strings.TrimSpace(candidate))
		if candidate != "" && pattern.MatchString(candidate) {
			return candidate
		}
	}
	return ""
}
