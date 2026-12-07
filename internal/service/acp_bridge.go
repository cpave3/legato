package service

// antigravityAgentKind is the adapter name of Antigravity agents.
const antigravityAgentKind = "antigravity"

// isACPAgentKind says whether Legato drives an agent tool over ACP, through
// `legato agent acp` and its bridge.
func isACPAgentKind(kind string) bool { return kind == antigravityAgentKind }
