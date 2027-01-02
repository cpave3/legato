package agents

import "github.com/cpave3/legato/internal/service"

// KillAgentMsg requests killing the selected agent.
type KillAgentMsg struct {
	TaskID string
}

// ReloadAgentMsg requests restarting the selected agent, resuming its
// conversation, so it reads its configuration afresh. SwitchSandbox starts
// it on the other side of the sandbox: outside when it ran in it, in it when
// it ran outside.
type ReloadAgentMsg struct {
	TaskID        string
	SwitchSandbox bool
}

// AskReeveMsg asks the Reeve about an agent: the app starts or messages
// the Reeve's session with a brief and opens it.
type AskReeveMsg struct {
	TaskID    string
	Title     string
	AgentKind string
	// State is what the agent is doing, in the list's words ("needs you").
	State string
}

// OpenShellMsg asks for the operator's own shell in the folder of the agent
// AgentID (an agent ID), and to attach to it.
type OpenShellMsg struct {
	AgentID string
}

// AttachSessionMsg requests attaching to a tmux session.
type AttachSessionMsg struct {
	TmuxSession string
}

// OpenAgentSpawnMsg requests opening the agent spawn overlay.
type OpenAgentSpawnMsg struct {
	TaskID string // empty for ephemeral agents
	Title  string // context title for task-bound agents
}

// ReturnToBoardMsg signals returning to the board view.
type ReturnToBoardMsg struct{}

// CaptureOutputMsg carries captured terminal output.
type CaptureOutputMsg struct {
	Output string
}

// AgentsRefreshedMsg carries refreshed agent list.
type AgentsRefreshedMsg struct {
	Agents     []service.AgentSession
	SelectTask string // optional: select this ticket after refresh
}

// OpenMacroPickerMsg is sent when the user presses 'm' in the agents view.
type OpenMacroPickerMsg struct{}

// OpenSessionHistoryMsg asks for the session history (H in the agents view).
type OpenSessionHistoryMsg struct{}

// OpenGroupMsg is sent when the user presses 'g' for the selected agent.
type OpenGroupMsg struct {
	TaskID string
	Group  string
}

// OpenAgentActionMsg is sent when the user presses Shift+M on a swarm agent.
type OpenAgentActionMsg struct {
	TaskID       string
	ParentTaskID string
	Role         string
}

// ToggleNotifyMsg is sent when the user presses 'n' to toggle push
// notifications for the selected agent.
type ToggleNotifyMsg struct {
	TaskID string
}

// NotifyToggledMsg carries the result of a notify toggle action.
type NotifyToggledMsg struct {
	TaskID  string
	Enabled bool
	Err     string
}

// StateTimelinesRefreshedMsg carries sparkline data per agent task ID.
type StateTimelinesRefreshedMsg struct {
	Timelines map[string][]string // taskID -> bucket labels
}

// VoiceToggleMsg is sent when the user presses 'v' in the agents view. The
// app-level handler starts or stops recording based on the current state.
type VoiceToggleMsg struct {
	TaskID      string
	TmuxSession string
	AgentKind   string
}

// VoiceRecordingMsg signals that recording state changed.
type VoiceRecordingMsg struct {
	Recording bool
}

// VoiceLevelMsg carries amplitude levels for the waveform display.
type VoiceLevelMsg struct {
	Levels []float64
}

// VoiceTranscriptionMsg carries the transcription result (or error).
type VoiceTranscriptionMsg struct {
	Text string
	Err  string
}

// VoiceTranscribingMsg signals that transcription is in progress.
type VoiceTranscribingMsg struct{}

// PreviewMsg carries what one agent's terminal shows, for its tile in the
// ensemble. It is what there is for an agent driven through its terminal.
type PreviewMsg struct {
	TaskID string
	Output string
}

// ConversationMsg carries the end of one native agent's conversation, for its
// tile in the ensemble.
type ConversationMsg struct {
	TaskID string
	Tail   service.ConversationTail
}
