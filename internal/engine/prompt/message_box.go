package prompt

import "strings"

// AtMessageBox says whether Claude Code's screen, as captured from its pane,
// shows its message box and nothing over it: a line that opens with its cursor
// mark between the last two rules of the screen, with only the status lines
// below. A dialog or a menu is drawn in the box's place, and Enter would answer
// it. It says no when it cannot tell.
func AtMessageBox(screen string) bool {
	lines := strings.Split(stripANSI(screen), "\n")
	top, bottom := -1, -1
	for i, line := range lines {
		if isRule(line) {
			top, bottom = bottom, i
		}
	}
	if top < 0 || top+1 >= bottom || !strings.HasPrefix(strings.TrimSpace(lines[top+1]), "❯") {
		return false
	}
	for _, line := range lines[bottom+1:] {
		line = strings.TrimSpace(line)
		if strings.HasPrefix(line, "❯") || strings.Contains(line, "to cancel") || strings.Contains(line, "to confirm") {
			return false
		}
	}
	return true
}

// ruleLength is how much of a line a rule draws at least; one may carry a
// name after it.
const ruleLength = 10

func isRule(line string) bool {
	return strings.HasPrefix(strings.TrimSpace(line), strings.Repeat("─", ruleLength))
}
