package service

import (
	"context"
	"errors"
	"fmt"
	"log"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/cpave3/legato/internal/engine/clonesetup"
	"github.com/cpave3/legato/internal/engine/store"
)

// SetCloneHooks gives the agent service the operator's clone hooks, which
// it runs on a clone it has just made, before the agent starts.
func (a *agentService) SetCloneHooks(hooks *CloneHooks) {
	a.cloneHooksMu.Lock()
	defer a.cloneHooksMu.Unlock()
	a.cloneHooks = hooks
}

func (a *agentService) hooks() *CloneHooks {
	a.cloneHooksMu.Lock()
	defer a.cloneHooksMu.Unlock()
	return a.cloneHooks
}

// cloneSetup is how a clone Legato has just made is made ready, before the
// agent starts in it.
type cloneSetup struct {
	// file is the file the setup comes from.
	file string
	// command runs the setup's commands in the pane: run in the agent's
	// sandbox, before the agent tool.
	command string
	// ignored names what the file asks for that Legato no longer does:
	// files copied or linked from the repository's main checkout, which
	// clone hooks give now.
	ignored []string
	// hook is what the operator's clone hook did, nil when none ran.
	hook *CloneHookOutcome
}

// prepareFreshClone reads the setup of a clone this spawn has just made, or
// of one whose first start a refusing clone hook stopped (fresh). One joined
// after an agent started there was set up then. Its commands
// are run in the pane, where the agent will be. Nil when there is nothing
// to do.
func (a *agentService) prepareFreshClone(clone store.JobClone, fresh bool, ref string) *cloneSetup {
	if !fresh {
		return nil
	}
	setup, err := clonesetup.Load(clone.Path)
	if errors.Is(err, clonesetup.ErrNoSetup) {
		return nil
	}
	prepared := &cloneSetup{file: setup.File}
	if err != nil {
		// The command in the pane says what is wrong with the file, and
		// notes it on the task.
		log.Printf("clone setup of %s: %v", clone.Path, err)
	} else {
		prepared.ignored = append(append(prepared.ignored, setup.Copy...), setup.Link...)
		if len(setup.Run) == 0 {
			if len(prepared.ignored) == 0 {
				return nil
			}
			return prepared
		}
	}
	binary := a.binaryPath
	if binary == "" {
		binary = "legato"
	}
	prepared.command = shellWord(binary) + " clone setup"
	if ref != "" {
		prepared.command += " --base " + shellWord(ref)
	}
	return prepared
}

// cloneSetupNoteTag opens the note a clone's setup leaves on its task.
const cloneSetupNoteTag = "[legato clone setup] "

// note is the task note for what the clone's file asks for that Legato no
// longer does; "" for none.
func (c *cloneSetup) note() string {
	if c == nil || len(c.ignored) == 0 {
		return ""
	}
	return cloneSetupNoteTag + c.file + " asks for " + strings.Join(c.ignored, ", ") +
		" to be copied or linked from the repository's main checkout, which Legato no longer does: the operator's clone hook gives a clone such files (Settings › Repositories › Clone hooks)."
}

// prompt tells the agent its clone was set up and where the record is, and
// what its clone hook gave it.
func (c *cloneSetup) prompt(clonePath string) string {
	if c == nil {
		return ""
	}
	var parts []string
	if hook := c.hook.prompt(); hook != "" {
		parts = append(parts, hook)
	}
	if c.command != "" {
		parts = append(parts, "Before you started, Legato ran the setup in this repository's "+c.file+
			" in your working directory (installing its dependencies, say). What it wrote is in "+
			filepath.Join(clonePath, ".git", "legato-setup.log")+". If that log ends in a failure, fix what you need of it before you rely on the setup, or tell the operator.")
	}
	if len(parts) == 0 {
		return ""
	}
	return "## Your clone was set up\n\n" + strings.Join(parts, "\n\n")
}

// cloneSetupStatus is the file the pane's shell writes the setup's exit
// status to once it ends, however it ends: in the clone's .git, on the
// host, after the sandbox has gone.
func cloneSetupStatus(clonePath string) string {
	return filepath.Join(clonePath, ".git", "legato-setup.status")
}

// How long a clone's setup may take, and how often its end is looked for.
const (
	cloneSetupTimeout = 30 * time.Minute
	cloneSetupPoll    = 250 * time.Millisecond
)

// waitForCloneSetup records that the task's agent starts after the setup of
// its clone, which ends when status is written.
func (a *agentService) waitForCloneSetup(taskID, status string) {
	a.setupsMu.Lock()
	defer a.setupsMu.Unlock()
	if a.setups == nil {
		a.setups = map[string]string{}
	}
	a.setups[taskID] = status
}

// pendingCloneSetup is the status file of the setup the task's agent waits
// for, "" for none.
func (a *agentService) pendingCloneSetup(taskID string) string {
	a.setupsMu.Lock()
	defer a.setupsMu.Unlock()
	return a.setups[taskID]
}

// AwaitCloneSetup returns once the setup of the clone the task's agent was
// just started in has ended: at once when there is none, else when the
// pane's shell has written how it ended, or the agent's pane has gone. It
// gives up after cloneSetupTimeout. The agent tool starts when it returns.
func (a *agentService) AwaitCloneSetup(ctx context.Context, taskID string) error {
	a.setupsMu.Lock()
	status, ok := a.setups[taskID]
	a.setupsMu.Unlock()
	if !ok {
		return nil
	}
	done := func() {
		a.setupsMu.Lock()
		if a.setups[taskID] == status {
			delete(a.setups, taskID)
		}
		a.setupsMu.Unlock()
	}
	deadline := time.Now().Add(cloneSetupTimeout)
	for {
		if _, err := os.Stat(status); err == nil {
			done()
			return nil
		}
		if alive, err := a.tmux.IsAlive("legato-" + taskID); err == nil && !alive {
			done()
			return nil
		}
		if time.Now().After(deadline) {
			done()
			return fmt.Errorf("the setup of %s's clone did not end in %s", taskID, cloneSetupTimeout)
		}
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-time.After(cloneSetupPoll):
		}
	}
}
