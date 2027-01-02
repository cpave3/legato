package main

// legatoCommandClasses classes every leaf subcommand of the legato CLI:
// what running it on the host needs when the Reeve asks for it (its legato
// tool). See reeve_commands.go.
var legatoCommandClasses = map[string]legatoCommandClass{
	// Tasks.
	"task list":              {"read", "List the tasks"},
	"task create":            {"change", "Create a task"},
	"task show":              {"read", "Show a task"},
	"task update":            {"change", "Update a task or move it"},
	"task description":       {"change", "Replace a task's description"},
	"task note":              {"change", "Add a note to a task"},
	"task notes":             {"read", "List a task's notes"},
	"task link":              {"change", "Link a repository to a task"},
	"task unlink":            {"change", "Unlink a repository from a task"},
	"task github context":    {"change", "Set a task's repository and branch"},
	"task github refresh":    {"change", "Refresh a task's pull request"},
	"task github rediscover": {"change", "Find a task's pull request again"},
	"task worktree set":      {"change", "Set a task's worktree"},
	"task worktree clear":    {"change", "Clear a task's worktree"},
	"task archive list":      {"read", "List the archived tasks"},
	"task archive restore":   {"change", "Restore an archived task"},

	// Workspaces and columns.
	"workspace list": {"read", "List the workspaces"},
	"columns sync":   {"change", "Sync the board's columns from the configuration"},

	// Clones.
	"clone setup": {"never", "Run a clone's setup"},
	"clone hook":  {"risky", "Run a job clone's hook again on the host, or read its output"},

	// Resources.
	"resource list":   {"read", "List the resources"},
	"resource add":    {"change", "Save a resource"},
	"resource remove": {"risky", "Remove a saved resource"},

	// Secrets and credentials.
	"secret add":           {"risky", "Store a secret"},
	"secret list":          {"read", "List the stored secrets"},
	"secret remove":        {"risky", "Remove a stored secret"},
	"credential list":      {"read", "List the credentials and their rules"},
	"credential request":   {"never", "Ask for a credential for an agent session"},
	"credential get":       {"never", "Print a credential's value"},
	"credential exec":      {"never", "Run a command with a credential"},
	"credential git":       {"never", "Give git a credential"},
	"credential gh-token":  {"never", "Print a GitHub token"},
	"credential gh-opened": {"never", "Tell Legato of a pull request gh opened"},

	// Approval devices.
	"device list":        {"read", "List the approval devices"},
	"device reset":       {"never", "Remove every approval device"},
	"device attestation": {"read", "Print a device's attestation chain"},

	// Integrations.
	"integration token create": {"risky", "Make an integration token"},
	"integration token list":   {"read", "List the integration tokens"},
	"integration token revoke": {"risky", "Revoke an integration token"},
	"integration connect":      {"risky", "Connect Legato to an integration"},
	"integration status":       {"read", "Show the integrations' connections"},
	"integration disconnect":   {"risky", "Disconnect an integration"},

	// Audit log.
	"audit verify": {"read", "Check the audit log"},

	// Agents.
	"agent state":               {"never", "Report an agent's activity"},
	"agent stage":               {"never", "Report where an agent's work stands"},
	"agent permission-resolved": {"never", "Report a resolved permission request"},
	"agent stopped":             {"never", "Report that an agent stopped"},
	"agent allow-read":          {"never", "Allow an agent to read a pasted image"},
	"agent bridge-hook":         {"never", "Answer a Claude Code hook for the session's native bridge"},
	"agent managed-hooks run":   {"never", "Run an agent session's managed hooks"},
	"agent hook":                {"never", "Report an agent tool's hook"},
	"agent session-created":     {"never", "Record an agent session"},
	"agent peers":               {"read", "List the agents sharing a worktree"},
	"agent message":             {"change", "Send a message to a running agent"},
	"macro run":                 {"change", "Start a macro on a task: start its agent or message it"},
	"agent broadcast":           {"never", "Message every agent sharing a worktree"},
	"agent start":               {"risky", "Start a task agent"},
	"agent resume":              {"risky", "Move an agent's conversation to another Claude account"},
	"agent summary":             {"read", "Summarize the agent sessions"},
	"agent status":              {"read", "Show an agent's status"},
	"agent codex":               {"never", "Start Codex with its bridge"},
	"agent acp":                 {"never", "Start an ACP agent tool (Antigravity) with its bridge"},
	"agent pi":                  {"never", "Start Pi with its bridge"},
	"agent codex-bridge":        {"never", "Serve a Codex session"},
	"agent bridge":              {"never", "Serve a Claude Code session"},
	"agent link chimera":        {"never", "Connect a Chimera mod"},

	// Plans.
	"plan validate": {"read", "Validate a plan"},
	"plan submit":   {"change", "Submit a plan"},
	"plan show":     {"read", "Show a plan"},
	"plan feedback": {"read", "Show a plan's feedback"},
	"plan status":   {"read", "Show a plan's status"},
	"plan answer":   {"change", "Answer a question on a plan"},
	"plan complete": {"change", "Mark a plan complete"},
	"plan withdraw": {"change", "Withdraw a plan"},
	"plan claim":    {"change", "Claim a plan"},
	"plan inbox":    {"read", "List the plans waiting"},

	// Designs.
	"design submit":   {"change", "Submit a design"},
	"design show":     {"read", "Show a design"},
	"design feedback": {"read", "Show a design's feedback"},
	"design status":   {"read", "Show a design's status"},
	"design list":     {"read", "List a task's designs"},
	"design complete": {"change", "Mark a design complete"},
	"design withdraw": {"change", "Withdraw a design"},

	// Reviews.
	"review chapter show":       {"read", "Show a review chapter"},
	"review chapter edit":       {"change", "Edit a review chapter"},
	"review chapter remove":     {"change", "Remove a review chapter"},
	"review chapters":           {"read", "List a review's chapters"},
	"review annotate":           {"change", "Annotate a review"},
	"review annotation edit":    {"change", "Edit a review annotation"},
	"review annotation remove":  {"change", "Remove a review annotation"},
	"review answer":             {"change", "Answer a review question"},
	"review ready":              {"change", "Mark a review ready"},
	"review show":               {"read", "Show a review"},
	"review sync":               {"change", "Sync a review with Git"},
	"review discard":            {"risky", "Discard a review"},
	"review restart":            {"change", "Restart a review"},
	"review claim":              {"change", "Claim a review"},
	"review inbox":              {"read", "List the reviews waiting"},
	"review handoff template":   {"read", "Print a handoff template"},
	"review handoff submit":     {"change", "Submit a review handoff"},
	"review handoff show":       {"read", "Show a review's handoffs"},
	"review handoff export":     {"read", "Preview a handoff as Markdown"},
	"review-pass list":          {"read", "List every review loop and where it stands"},
	"review-pass scope":         {"change", "Preview a review pass: its manifest and prompt (copies or fetches the repository)"},
	"review-pass feedback":      {"read", "Show a review pass's feedback"},
	"review-pass answer":        {"risky", "Answer review feedback on GitHub"},
	"review-pass another-pass":  {"change", "Run another pass of a review loop"},
	"review-pass message":       {"change", "Message a review loop's author"},
	"review-pass stop-watching": {"change", "Hold a review loop's steward"},
	"review-pass watch-again":   {"change", "Let a review loop's steward watch again"},
	"review-pass end":           {"risky", "End a review loop"},

	// Work items.
	"work list":       {"read", "List the work items and where each stands"},
	"work show":       {"read", "Show a work item: its state, rule, conditions, decision and history"},
	"work block":      {"never", "Declare what a work item waits for"},
	"work unblock":    {"never", "Clear what a work item was declared to wait for"},
	"work conditions": {"read", "List what a work item is declared to wait for"},

	// Workflows.
	"workflow list":          {"read", "List the workflows with their descriptions and runs, or search them"},
	"workflow add":           {"change", "Add an example workflow to the workflows folder"},
	"workflow validate":      {"read", "Validate a workflow"},
	"workflow upgrade":       {"change", "Upgrade a workflow file to schema version 2, and rewrite deprecated steps"},
	"workflow run":           {"change", "Run a workflow"},
	"workflow runs":          {"read", "List the workflow runs"},
	"workflow show":          {"read", "Show a workflow run"},
	"workflow cancel":        {"risky", "Cancel a workflow run"},
	"workflow retry":         {"change", "Retry a workflow run"},
	"workflow trigger":       {"change", "Trigger a workflow step"},
	"workflow step complete": {"never", "Complete an agent's workflow step"},
	"workflow step fail":     {"never", "Fail an agent's workflow step"},

	// Evals.
	"eval list":              {"read", "List the evals"},
	"eval show":              {"read", "Show an eval"},
	"eval validate":          {"read", "Check the evals and report their problems"},
	"eval import-tool-calls": {"change", "Import agents' past tool calls from their transcripts"},
	"eval trace":             {"read", "Show a workflow run's trace"},
	"eval score":             {"change", "Re-score a live eval's runs over a window of time"},
	"eval run":               {"change", "Run a pure eval on its cases"},
	"eval cancel":            {"risky", "Cancel an eval's pending and running trials"},
	"eval release":           {"risky", "Release an eval's trials its budget holds, its own caps lifted"},

	// Swarms.
	"swarm validate-plan": {"read", "Validate a swarm plan"},
	"swarm create":        {"change", "Start a swarm"},
	"swarm propose-plan":  {"change", "Propose a swarm plan"},
	"swarm cancel":        {"risky", "Cancel a swarm"},
	"swarm extend-plan":   {"change", "Extend a swarm plan"},
	"swarm dispatch":      {"change", "Dispatch a swarm worker"},
	"swarm message":       {"change", "Message a swarm worker"},
	"swarm broadcast":     {"change", "Message every swarm worker"},
	"swarm close":         {"change", "Close a swarm worker"},
	"swarm finish":        {"risky", "Finish a swarm"},
	"swarm next-step":     {"change", "Advance a swarm to its next step"},
	"swarm progress":      {"change", "Report a swarm worker's progress"},
	"swarm question":      {"change", "Ask a swarm's conductor a question"},
	"swarm built":         {"change", "Report a swarm worker's work built"},
	"swarm status":        {"read", "Show a swarm's status"},
	"swarm inbox":         {"read", "Show a swarm's inbox"},

	// Attention.
	"attention list": {"read", "List what needs attention"},

	// Learning.
	"learn record":               {"change", "Record a learning"},
	"learn show":                 {"read", "Show a learning"},
	"learn list":                 {"read", "List the learnings"},
	"learn search":               {"read", "Search the learnings"},
	"learn context":              {"read", "Find learnings for a task"},
	"learn curate":               {"change", "Start curating a task's learnings"},
	"learn consolidate":          {"change", "Start consolidating the learnings"},
	"learn accept":               {"change", "Accept a learning"},
	"learn edit":                 {"change", "Edit a learning"},
	"learn reject":               {"change", "Reject a learning"},
	"learn enable":               {"change", "Enable a learning in agent prompts"},
	"learn disable":              {"change", "Disable a learning in agent prompts"},
	"learn incorporate":          {"change", "Propose where to incorporate a learning"},
	"learn incorporation submit": {"change", "Submit a learning's incorporation"},
	"learn verify":               {"change", "Verify a learning's incorporation"},
	"learn drift":                {"change", "Check incorporated learnings for drift"},
	"learn reflection submit":    {"never", "Submit an agent's reflection"},

	// Hooks.
	"hooks install":   {"change", "Install the integration hooks"},
	"hooks uninstall": {"risky", "Uninstall the integration hooks"},

	// Servers.
	"mcp serve": {"never", "Serve Legato's tools to an agent"},
	"serve":     {"never", "Run the web server"},

	// Web token.
	"auth token":      {"never", "Print the web token"},
	"auth regenerate": {"never", "Replace the web token"},

	// Settings.
	"config show":    {"read", "Show the settings"},
	"config export":  {"read", "Export the settings as YAML"},
	"config import":  {"change", "Propose importing settings"},
	"config search":  {"read", "Search the settings"},
	"config get":     {"read", "Read a setting, list or entry"},
	"config explain": {"read", "Explain which value a combined setting takes"},
	"config set":     {"change", "Propose a change to a setting"},
	"config reset":   {"change", "Propose resetting a setting or removing an entry"},

	// Legato itself.
	"restart":           {"risky", "Restart Legato"},
	"version":           {"read", "Show Legato's version"},
	"doctor":            {"read", "Check what Legato needs from this machine"},
	"usage":             {"read", "Show the subscriptions' usage limits"},
	"usage report":      {"read", "Report agents' token usage"},
	"usage pin":         {"change", "Pin defaults to a usage profile"},
	"usage unpin":       {"change", "Remove the usage profile pin"},
	"tools list":        {"read", "List the tools Legato keeps current"},
	"tools update":      {"risky", "Update a tool Legato keeps current"},
	"tools rollback":    {"risky", "Roll Legato's Claude Code back to its last known good version"},
	"codeeval status":   {"read", "Check for a CodeEval release and say where the installed one stands"},
	"codeeval install":  {"risky", "Install a CodeEval release with its hook, plugin and skill"},
	"codeeval update":   {"risky", "Update CodeEval to its latest release"},
	"codeeval manage":   {"risky", "Let Legato manage a CodeEval installed by hand"},
	"codeeval rollback": {"risky", "Switch CodeEval back to its previous version"},
	"codeeval pin":      {"never", "Point CodeEval at the operator's own build"},
	"codeeval unpin":    {"risky", "Unpin CodeEval from the operator's own build"},
	"voice setup":       {"never", "Download and run local transcription's runtime and model"},
	"voice status":      {"read", "Read what local transcription has set up and how its runtime stands"},
	"voice remove":      {"risky", "Remove local transcription's runtime and models"},
	"setup":             {"never", "Set Legato up in a terminal"},
	"pair":              {"never", "Pair a device or a main instance"},
}
