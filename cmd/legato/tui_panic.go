package main

import (
	"log"
	"runtime/debug"

	tea "github.com/charmbracelet/bubbletea"
)

// Bubble Tea recovers panics to restore the terminal. The runtime crash
// writer never sees those, and Run only returns a generic sentinel.
// Record the original stack and let Bubble Tea do its normal cleanup.
func traceTUIPanic() {
	if cause := recover(); cause != nil {
		log.Printf("TUI panic: %v\n%s", cause, debug.Stack())
		panic(cause)
	}
}

type tracedModel struct{ tea.Model }

func (m tracedModel) Init() tea.Cmd {
	defer traceTUIPanic()
	return tracedCommand(m.Model.Init())
}

func (m tracedModel) View() string {
	defer traceTUIPanic()
	return m.Model.View()
}

func (m tracedModel) Update(msg tea.Msg) (tea.Model, tea.Cmd) {
	defer traceTUIPanic()
	next, cmd := m.Model.Update(msg)
	return tracedModel{next}, tracedCommand(cmd)
}

func tracedCommand(cmd tea.Cmd) tea.Cmd {
	if cmd == nil {
		return nil
	}
	return func() tea.Msg {
		defer traceTUIPanic()
		msg := cmd()
		if batch, ok := msg.(tea.BatchMsg); ok {
			commands := make(tea.BatchMsg, len(batch))
			for i, child := range batch {
				commands[i] = tracedCommand(child)
			}
			return commands
		}
		return msg
	}
}
