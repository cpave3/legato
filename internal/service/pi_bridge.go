package service

// piAgentKind is the adapter name of Pi coding agent sessions.
const piAgentKind = "pi"
const quaverAgentKind = "quaver"

// isPiAgentKind says whether Legato drives an agent tool over Pi's RPC
// protocol through `legato agent pi` and its native bridge.
func isPiAgentKind(kind string) bool { return kind == piAgentKind || kind == quaverAgentKind }
