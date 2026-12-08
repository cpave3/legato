package service

import "sort"

// JudgeAdapter is the Judge capability (LEG-931): the adapter can run a
// blind session for a model scorer's judge (a scratch working folder; no
// mods, skills, memory, project context or other conversations; only the
// scoring MCP tool) and offers the slot-gated submit_score. Judge reports
// how blind that session is: JudgeBlindFull, or JudgeBlindPartial with a
// reason the adapter cannot hide everything (such as
// "state_folders_visible"). "" means the adapter cannot judge after all.
// Claude Code reports full and Chimera partial(state_folders_visible).
// Validation, the judge picker and the judge itself read the capability,
// never a tool's name.
type JudgeAdapter interface {
	Judge() (blind, reason string)
}

// The two levels of the Judge capability.
const (
	JudgeBlindFull    = "full"
	JudgeBlindPartial = "partial"
)

// JudgeBlindness is how blind an adapter's judge session is.
type JudgeBlindness struct {
	// Level is JudgeBlindFull or JudgeBlindPartial.
	Level string
	// Reason says what a partly blind judge could still see; "" when full.
	Reason string
}

// Full is whether the judge sees nothing but its view.
func (b JudgeBlindness) Full() bool { return b.Level == JudgeBlindFull }

// String is the blindness as the spec writes it: full, or
// partial(<reason>).
func (b JudgeBlindness) String() string {
	if b.Level == JudgeBlindPartial {
		return b.Level + "(" + b.Reason + ")"
	}
	return b.Level
}

// JudgeOf is the blindness of an adapter's judge, and whether it can judge
// at all: it declares the capability and reports one of its two levels (a
// partial level without a reason is not reported, since the reason is what
// a score marked not_fully_blind shows).
func JudgeOf(adapter AIToolAdapter) (JudgeBlindness, bool) {
	judge, ok := adapter.(JudgeAdapter)
	if !ok {
		return JudgeBlindness{}, false
	}
	blind, reason := judge.Judge()
	switch {
	case blind == JudgeBlindFull:
		return JudgeBlindness{Level: JudgeBlindFull}, true
	case blind == JudgeBlindPartial && reason != "":
		return JudgeBlindness{Level: JudgeBlindPartial, Reason: reason}, true
	}
	return JudgeBlindness{}, false
}

// JudgeTool is an agent tool that can judge, with its blindness: a row of
// the judge picker.
type JudgeTool struct {
	Agent string `json:"agent"`
	// Blind is JudgeBlindFull or JudgeBlindPartial.
	Blind string `json:"blind"`
	// Reason says what a partly blind judge could still see.
	Reason string `json:"reason,omitempty"`
}

// JudgeTools are the adapters that report the Judge capability, by name.
func JudgeTools(adapters map[string]AIToolAdapter) []JudgeTool {
	tools := []JudgeTool{}
	for name, adapter := range adapters {
		if blindness, ok := JudgeOf(adapter); ok {
			tools = append(tools, JudgeTool{Agent: name, Blind: blindness.Level, Reason: blindness.Reason})
		}
	}
	sort.Slice(tools, func(i, j int) bool { return tools[i].Agent < tools[j].Agent })
	return tools
}
