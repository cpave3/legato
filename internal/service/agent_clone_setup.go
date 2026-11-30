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

	"github.com/cpave3/legato/config"
	"github.com/cpave3/legato/internal/engine/clonesetup"
	"github.com/cpave3/legato/internal/engine/store"
)

// SetCloneProvisioner gives the agent service what provisions the clones
// its agents start in. Without one, none is provisioned.
func (a *agentService) SetCloneProvisioner(p *CloneProvisioner) { a.provisioner = p }

// cloneSetup is how a clone Legato has just made is made ready, before the
// agent starts in it.
type cloneSetup struct {
	// file is the file the setup comes from.
	file string
	// command runs the setup's commands in the pane: run in the agent's
	// sandbox, before the agent tool.
	command string
	// strict does not start the agent when the commands fail.
	strict bool
	// given is what the clone got of the operator's local files; nil with
	// provisioning off.
	given *CloneProvision
	// linked are the main checkout's files the clone links to, which the
	// sandbox must show for the links to work.
	linked []string
	// missed says what the setup asked for from the main checkout and the
	// clone did not get, and why; empty when it got everything.
	missed string
}

// prepareFreshClone makes a clone this spawn has just made ready, on the
// host: it gives it the operator's local files when that is on for the
// repository, and finds the commands to run in the pane, where the agent
// will be. A clone joined, made by an earlier execution, was set up then,
// unless provisioning is strict and did not succeed. Nil when there is
// nothing to do; ErrProvisionStrict when the agent must not start.
func (a *agentService) prepareFreshClone(ctx context.Context, clone store.JobClone, executionID, repo, ref string) (*cloneSetup, error) {
	mode := a.provisioner.Mode(ctx, repo)
	if clone.ExecutionID != executionID && (mode != config.ProvisionStrict || fullySetUp(clone)) {
		return nil, nil
	}
	prepared := &cloneSetup{strict: mode == config.ProvisionStrict}
	if mode != config.ProvisionOff {
		if err := a.giveLocalFiles(ctx, clone, prepared); err != nil {
			return nil, err
		}
	}
	if prepared.findCommands(clone) {
		prepared.command = a.cloneSetupCommand(repo, ref)
	}
	if prepared.given == nil && prepared.command == "" && prepared.missed == "" {
		return nil, nil
	}
	return prepared, nil
}

// giveLocalFiles gives the clone the operator's local files;
// ErrProvisionStrict when it is strict and did not get them all.
func (a *agentService) giveLocalFiles(ctx context.Context, clone store.JobClone, prepared *cloneSetup) error {
	given := a.provisioner.provision(ctx, clone, false)
	prepared.given, prepared.file, prepared.missed = &given, given.File, given.missed()
	prepared.linked = given.linkTargets()
	if prepared.missed == "" {
		return nil
	}
	log.Printf("clone setup of %s: %s", clone.Path, prepared.missed)
	if prepared.strict {
		return fmt.Errorf("%w: %s", ErrProvisionStrict, prepared.missed)
	}
	return nil
}

// findCommands reports whether the clone's setup has commands to run, and
// notes the files it asks for when provisioning is off.
func (c *cloneSetup) findCommands(clone store.JobClone) bool {
	setup, err := clonesetup.LoadCommands(clone.Path)
	if errors.Is(err, clonesetup.ErrNoSetup) {
		return false
	}
	if err != nil {
		// The command in the pane says what is wrong with the file, and
		// notes it on the task.
		log.Printf("clone setup of %s: %v", clone.Path, err)
		return true
	}
	c.file = firstNonEmpty(c.file, setup.File)
	files := append(append([]string(nil), setup.Copy...), setup.Link...)
	if c.given == nil && len(files) > 0 {
		c.missed = fmt.Sprintf("%s were not copied or linked: %v", strings.Join(files, ", "), ErrProvisionOff)
	}
	return len(setup.Run) > 0
}

// cloneSetupCommand runs a clone's setup commands, in the pane.
func (a *agentService) cloneSetupCommand(repo, ref string) string {
	command := shellWord(firstNonEmpty(a.binaryPath, "legato")) + " clone setup"
	if ref != "" {
		command += " --base " + shellWord(ref)
	}
	if primary := a.provisioner.PrimaryDir(repo); primary != "" {
		command += " --primary " + shellWord(primary)
	}
	return command
}

// fullySetUp reports whether a clone got every file it was to get and its
// commands succeeded: what a strict clone joined again needs no more of.
func fullySetUp(clone store.JobClone) bool {
	given, ok := readCloneProvision(clone)
	return ok && given.complete() && (given.Commands == 0 || cloneCommandsState(clone.Path) == CloneCommandsOK)
}

// sandboxResources are the paths the clone's setup needs the sandbox to
// show: the files it links to, read-only.
func (c *cloneSetup) sandboxResources() []Resource {
	if c == nil || len(c.linked) == 0 {
		return nil
	}
	r := Resource{Name: "clone setup"}
	for _, p := range c.linked {
		r.Paths = append(r.Paths, ResourcePath{Path: p, Access: "read"})
	}
	return []Resource{r}
}

// cloneSetupNoteTag opens the note a clone's setup leaves on its task.
const cloneSetupNoteTag = "[legato clone setup] "

// note is the task note for what the clone did not get; "" for none.
func (c *cloneSetup) note() string {
	if c == nil || c.missed == "" {
		return ""
	}
	file := ""
	if c.file != "" {
		file = " in " + c.file
	}
	return cloneSetupNoteTag + "The setup" + file + " was not fully done: " + c.missed + ". The agent was told."
}

// prompt tells the agent its clone was set up and where the record is, and
// what the setup could not give it.
func (c *cloneSetup) prompt(clonePath string) string {
	if c == nil {
		return ""
	}
	var parts []string
	if c.command != "" {
		parts = append(parts, "Before you started, Legato ran the setup in this repository's "+c.file+
			" in your working directory (installing its dependencies, say). What it wrote is in "+
			filepath.Join(clonePath, ".git", "legato-setup.log")+". If that log ends in a failure, fix what you need of it before you rely on the setup, or tell the operator.")
	}
	if c.given != nil {
		if files := c.given.filesText(); files != "" {
			parts = append(parts, "Legato gave this clone files from "+c.given.source()+". "+files)
		}
	}
	if c.missed != "" {
		parts = append(parts, "Not every file the setup takes from the repository's main checkout is here: "+c.missed+
			". Expect them to be missing: if the work needs them, make what you can (from an example file, say) or tell the operator, rather than guess why something fails.")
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
