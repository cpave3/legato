package acpbridge

// Background shells: an ACP execute call that runs in the background (either
// marked IsDaemon / run_in_background, or still running once the agent moves
// on to thinking or replying) is promoted out of the foreground tool call
// list into a background shell tile. Its launch call settles immediately so
// the conversation does not show a stuck active command, and the later
// tool_call_update closes the shell with its exit code and output.

const (
	shellLimit       = 32
	shellOutputLimit = 32 * 1024

	shellRunning = "running"
	shellExited  = "exited"
)

type snapshotShellOutput struct {
	Available bool   `json:"available"`
	Text      string `json:"text"`
	Truncated bool   `json:"truncated,omitempty"`
	Seq       int64  `json:"seq,omitempty"`
}

type snapshotShell struct {
	ShellID     string              `json:"shellId"`
	CallID      string              `json:"callId,omitempty"`
	Command     string              `json:"command"`
	Description string              `json:"description,omitempty"`
	Status      string              `json:"status"`
	ExitCode    *int                `json:"exitCode,omitempty"`
	StartedAt   int64               `json:"startedAt,omitempty"`
	EndedAt     int64               `json:"endedAt,omitempty"`
	Output      snapshotShellOutput `json:"output"`
}

type shellRecord struct {
	id          string
	callID      string
	command     string
	description string
	status      string
	exitCode    *int
	startedAt   int64
	endedAt     int64
	output      snapshotShellOutput
}

func (r *shellRecord) describe() snapshotShell {
	return snapshotShell{
		ShellID:     r.id,
		CallID:      r.callID,
		Command:     r.command,
		Description: r.description,
		Status:      r.status,
		ExitCode:    r.exitCode,
		StartedAt:   r.startedAt,
		EndedAt:     r.endedAt,
		Output:      r.output,
	}
}

func (r *shellRecord) event() nativeEvent {
	return nativeEvent{"type": "background_shell", "shell": r.describe()}
}

func (s *session) shellByID(id string) *shellRecord {
	for _, rec := range s.shells {
		if rec.id == id {
			return rec
		}
	}
	return nil
}

func (s *session) addShell(rec *shellRecord) {
	if len(s.shells) >= shellLimit {
		// Drop the oldest finished shell first; if all are running, drop the oldest.
		drop := 0
		for i, existing := range s.shells {
			if existing.status != shellRunning {
				drop = i
				break
			}
		}
		s.shells = append(s.shells[:drop], s.shells[drop+1:]...)
	}
	s.shells = append(s.shells, rec)
}

func (s *session) shellsSnapshot() []snapshotShell {
	out := make([]snapshotShell, 0, len(s.shells))
	for _, rec := range s.shells {
		out = append(out, rec.describe())
	}
	return out
}

func (s *session) hasPendingForCall(callID string) bool {
	for _, pending := range s.pending {
		if pending.toolCallID != "" && pending.toolCallID == callID {
			return true
		}
	}
	return false
}

// promoteShell settles an unsettled execute call as launched in the background
// and opens a running background shell tile linked to it.
func (s *session) promoteShell(call *toolCall, now int64) []nativeEvent {
	if s.shellByID(call.callID) != nil {
		return nil
	}
	call.result = map[string]any{"stdout": "Running in background.", "exit_code": 0}
	call.endedAt = now
	rec := &shellRecord{
		id:          call.callID,
		callID:      call.callID,
		command:     call.acp.command(),
		description: call.acp.shellDescription(),
		status:      shellRunning,
		startedAt:   call.startedAt,
		output:      snapshotShellOutput{Available: false, Text: ""},
	}
	s.addShell(rec)
	return []nativeEvent{
		{
			"type": "tool_call_result", "callId": call.callID, "result": call.result,
			"display": map[string]any{"summary": call.summary},
		},
		rec.event(),
	}
}

// promoteRunningExecutes moves any still-open execute calls to background
// shells once the agent resumes thinking or replying: a foreground command
// blocks the model until it settles.
func (s *session) promoteRunningExecutes(now int64) []nativeEvent {
	if s.replaying {
		return nil
	}
	var out []nativeEvent
	for _, entry := range s.items {
		if entry.kind != itemTool || entry.tool == nil {
			continue
		}
		call := entry.tool
		if call.name != nativeBash || call.result != nil || s.hasPendingForCall(call.callID) {
			continue
		}
		out = append(out, s.promoteShell(call, now)...)
	}
	return out
}

// finishShell records the exit code and output of a promoted background shell
// when its ACP tool_call_update settles.
func (s *session) finishShell(call *toolCall, now int64) []nativeEvent {
	rec := s.shellByID(call.callID)
	if rec == nil || rec.status != shellRunning {
		return nil
	}
	output, code := call.acp.bashOutcome()
	truncated := false
	if len(output) > shellOutputLimit {
		output = output[len(output)-shellOutputLimit:]
		truncated = true
	}
	rec.status = shellExited
	rec.exitCode = &code
	rec.endedAt = now
	var out []nativeEvent
	if output != "" {
		rec.output = snapshotShellOutput{Available: true, Text: output, Truncated: truncated, Seq: 1}
		out = append(out, nativeEvent{
			"type": "background_shell_output", "shellId": rec.id,
			"chunk": output, "gap": truncated, "seq": int64(1),
		})
	} else {
		rec.output = snapshotShellOutput{Available: true, Text: ""}
	}
	return append(out, rec.event())
}
