package service

import (
	"context"
	"fmt"
	"os"
	"os/exec"
	"slices"
	"strings"

	"github.com/cpave3/legato/internal/engine/managedhooks"
)

// What a managed hook needs from the host beside its own folder (LEG-730):
// the files, folders and commands its HOOK.yaml requires, and the resources
// it names (deprecated). Checked each time the hooks are listed, which every
// spawn does. See docs/ai/managed-hooks.md § Requirements and the sandbox.

// The kinds of ManagedHookRequirement.
const (
	RequiresPath     = "path"
	RequiresCommand  = "command"
	RequiresResource = "resource"
)

// ManagedHookRequirement is one thing a managed hook needs, and whether it
// is there now.
type ManagedHookRequirement struct {
	// Kind is RequiresPath, RequiresCommand or RequiresResource.
	Kind string `json:"kind"`
	// Name is the path's name, the command or the resource.
	Name string `json:"name"`
	// Path is a required path as the manifest writes it.
	Path string `json:"path,omitempty"`
	Met  bool   `json:"met"`
}

// String names a requirement as a task note does.
func (r ManagedHookRequirement) String() string {
	if r.Kind == RequiresPath {
		return fmt.Sprintf("path %s: %s", r.Name, r.Path)
	}
	return r.Kind + " " + r.Name
}

// checkedRequirement is a requirement as found on the host.
type checkedRequirement struct {
	ManagedHookRequirement
	// as is the suffix of the variable that names paths, in hook.env.
	as string
	// paths are where a met path or resource really is: links resolved, as
	// the sandbox mounts it, so hook.env names what the hook can open.
	paths []string
}

// checkRequirements looks up everything a hook needs, in order: paths,
// commands, resources.
func (s *ManagedHookService) checkRequirements(ctx context.Context, hook managedhooks.Hook) []checkedRequirement {
	var checked []checkedRequirement
	for _, path := range hook.Requires.Paths {
		r := checkedRequirement{ManagedHookRequirement: ManagedHookRequirement{Kind: RequiresPath, Name: path.Name, Path: path.Written}, as: path.As}
		if _, err := os.Stat(path.Path); err == nil {
			r.Met, r.paths = true, []string{HostFS{}.Real(path.Path)}
		}
		checked = append(checked, r)
	}
	for _, command := range hook.Requires.Commands {
		_, err := exec.LookPath(command)
		checked = append(checked, checkedRequirement{ManagedHookRequirement: ManagedHookRequirement{Kind: RequiresCommand, Name: command, Met: err == nil}})
	}
	for _, resource := range hook.Resources {
		r := checkedRequirement{ManagedHookRequirement: ManagedHookRequirement{Kind: RequiresResource, Name: resource.Name}, as: resource.As}
		r.paths, r.Met = s.findResource(ctx, resource.Name)
		checked = append(checked, r)
	}
	return checked
}

// requirementViews are checked requirements as Settings shows them; never
// nil.
func requirementViews(checked []checkedRequirement) []ManagedHookRequirement {
	views := make([]ManagedHookRequirement, 0, len(checked))
	for _, r := range checked {
		views = append(views, r.ManagedHookRequirement)
	}
	return views
}

// takeRequirements gives a decision's hook what was found of its
// requirements, and records what was not.
func (d *ManagedHookDecision) takeRequirements(checked []checkedRequirement) {
	for _, r := range checked {
		switch {
		case !r.Met && r.Kind == RequiresResource:
			d.MissingResources = append(d.MissingResources, r.Name)
		case !r.Met:
			d.MissingDependencies = append(d.MissingDependencies, r.String())
		case r.Kind == RequiresResource:
			d.Hook.Resources = append(d.Hook.Resources, HookResource{Name: r.Name, As: r.as, Paths: r.paths})
		case r.Kind == RequiresPath:
			d.Hook.RequiredPaths = append(d.Hook.RequiredPaths, HookResource{Name: r.Name, As: r.as, Paths: r.paths})
		}
	}
}

// onlyMissing reports whether a hook is off for what it needs being
// missing and for nothing else, and reason is among why: it would have run
// with it.
func (d ManagedHookDecision) onlyMissing(reason ManagedHookOff) bool {
	for _, off := range d.Off {
		if off != OffMissingResource && off != OffMissingDependency {
			return false
		}
	}
	return slices.Contains(d.Off, reason)
}

// missingNotes are the task notes about the hooks an agent started without
// for something they need being missing alone: one for what they require,
// one for the resources they name, each naming every hook and what is
// missing, "gate (codeeval)".
func missingNotes(set ManagedHookSet) []string {
	var dependencies, resources []string
	for _, d := range set.Hooks {
		if d.onlyMissing(OffMissingDependency) {
			dependencies = append(dependencies, fmt.Sprintf("%s (%s)", d.Hook.Name, strings.Join(d.MissingDependencies, ", ")))
		}
		if d.onlyMissing(OffMissingResource) {
			resources = append(resources, fmt.Sprintf("%s (%s)", d.Hook.Name, strings.Join(d.MissingResources, ", ")))
		}
	}
	var notes []string
	if len(dependencies) > 0 {
		notes = append(notes, fmt.Sprintf("Managed hooks off (%s), as something their HOOK.yaml requires is missing: %s. The agent started without them; put it in place, or change requires in the hook's HOOK.yaml.",
			OffMissingDependency, strings.Join(dependencies, "; ")))
	}
	if len(resources) > 0 {
		notes = append(notes, fmt.Sprintf("Managed hooks off (%s), as a resource they name is missing or has no path that exists: %s. The agent started without them; add the resource, or take it out of the hook's HOOK.yaml.",
			OffMissingResource, strings.Join(resources, "; ")))
	}
	return notes
}
