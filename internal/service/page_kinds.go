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
// change here. Confluence pages are read on a Jira site, where Atlassian
// Cloud serves them under /wiki/ (LEG-1104). Any other page is its site,
// site:<host>.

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
	// confluencePage is a Confluence page: a document, not a ticket, so it
	// is never imported; workflows are given its address and ID.
	confluencePage = PageKind{ID: "confluence.page", Site: "Confluence", Label: "Confluence page", Plural: "Confluence pages"}
)

// confluencePath is a Confluence page's address: its space, the page ID
// (after edit-v2/ while it is edited) and the title's slug.
var confluencePath = regexp.MustCompile(`^/wiki/spaces/([^/]+)/pages/(?:edit-v2/)?([0-9]+)(?:/([^/]*))?`)

// confluencePageID is a page ID the extension read from the page itself.
var confluencePageID = regexp.MustCompile(`^[1-9][0-9]*$`)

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
	confluence := false
	for _, provider := range providers {
		kinds = append(kinds, ticketKind(provider))
		confluence = confluence || provider.Name == "jira"
	}
	if confluence {
		kinds = append(kinds, confluencePage)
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
		if provider.Name == "jira" {
			if read, ok := readConfluence(u, origin, key); ok {
				return read
			}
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
	return ReadPageResult{Kind: PageKind{ID: "site:" + host, Site: host, Label: "Page", Plural: host}, ID: host}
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

// readConfluence reads a Confluence page on a Jira site: its ID, space and
// title from a page's address, or for any other address under /wiki/ (a
// short link) the page ID the extension read from the page.
func readConfluence(u *url.URL, origin, key string) (ReadPageResult, bool) {
	if !strings.HasPrefix(u.EscapedPath(), "/wiki/") {
		return ReadPageResult{}, false
	}
	pageURL := origin + u.EscapedPath()
	var id, space, title string
	if match := confluencePath.FindStringSubmatch(u.EscapedPath()); match != nil && confluencePageID.MatchString(match[2]) {
		space, _ = url.PathUnescape(match[1])
		id = match[2]
		pageURL = origin + "/wiki/spaces/" + match[1] + "/pages/" + id
		if match[3] != "" && !strings.Contains(u.EscapedPath(), "/edit-v2/") {
			pageURL += "/" + match[3]
			title, _ = url.QueryUnescape(match[3])
			title = strings.TrimSpace(title)
		}
	} else if key = strings.TrimSpace(key); confluencePageID.MatchString(key) {
		id = key
	} else {
		return ReadPageResult{}, false
	}
	name := title
	if name == "" {
		name = "Page " + id
	}
	values := []PageValue{{Name: "page_url", Type: "string", Value: pageURL}, {Name: "page_id", Type: "string", Value: id}}
	if space != "" {
		values = append(values, PageValue{Name: "space", Type: "string", Value: space})
	}
	return ReadPageResult{Kind: confluencePage, ID: name + " · " + confluencePage.Site, Values: values}, true
}
