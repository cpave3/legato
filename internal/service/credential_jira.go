package service

import "strings"

// JiraProfile is the profile of a credential for Jira Cloud's REST API.
const JiraProfile = "jira"

// ConfluenceProfile is the profile of a credential for Confluence Cloud's
// REST API, which Atlassian serves on the Jira site to the same account.
const ConfluenceProfile = "confluence"

// JiraDefaults are the Jira integration's site and account (jira.base_url,
// jira.email), which a jira or confluence credential uses when its settings
// name none.
type JiraDefaults struct {
	BaseURL string
	Email   string
}

// atlassianProfile says whether a profile signs in to an Atlassian Cloud
// site, and so takes the Jira integration's site and account by default.
func atlassianProfile(profile string) bool {
	return profile == JiraProfile || profile == ConfluenceProfile
}

// defaults gives a credential's upstream and username: its settings', else
// the Jira integration's for a jira or confluence credential.
func (j JiraDefaults) defaults(profile string) (upstream, username string) {
	if !atlassianProfile(profile) {
		return "", ""
	}
	return strings.TrimRight(strings.TrimSpace(j.BaseURL), "/"), strings.TrimSpace(j.Email)
}
