package service

import (
	"context"
	"fmt"
	"strings"
	"testing"

	"github.com/cpave3/legato/internal/engine/store"
)

// LEG-955: a pending approval on a Reeve's task and its own Attention item,
// both live, crash-looped legato-1. linkRefs remembered each ref by its
// place in a slice it then sorted, so the approval's key came to name the
// Attention item, which names the approval: ref → source → refByID → ref
// until the stack overflowed. Clones beside them move the sort further.
func TestARelinkOfAReevesApprovalAndItsAttentionItemEnds(t *testing.T) {
	t.Parallel()
	for _, clones := range []int{0, 1, 3} {
		t.Run(fmt.Sprintf("%d clones", clones), func(t *testing.T) {
			t.Parallel()
			f := newLinkFixture(t)
			f.task("card")
			reeve := f.ephemeral("The Reeve")
			f.exec(`UPDATE tasks SET kind = 'reeve' WHERE id = ?`, reeve)
			f.attention("approvals", "ap-1", reeve)
			f.approval(store.Approval{ID: "ap-1", Source: ApprovalSourceReeveChangeSet, SourceKey: "cs-1", TaskID: reeve})
			for i := range clones {
				f.exec(`INSERT INTO job_clones (id, execution_id, task_id, repo, path, created_at) VALUES (?, 'ex-none', 'card', 'acme/widget', ?, 'x')`, i+1, fmt.Sprintf("/x%d", i))
			}

			f.relink(WorkScope{Tasks: []string{reeve, "card"}})

			f.wantLink("approval", "ap-1", "", "")
			f.wantLink("attention", "att-1", "", "")
			for i := range clones {
				f.wantLink("clone", fmt.Sprint(i+1), "card", WorkViaTask)
			}
		})
	}
}

// What a ref is remembered by is a copy: changing the slice it came from
// afterwards changes nothing.
func TestTheRefsWorkOwnersRemembersAreTheirOwn(t *testing.T) {
	t.Parallel()
	o := newWorkOwners(nil)
	refs := []store.WorkRef{{Kind: store.WorkLinkAttention, ID: "att-1"}, {Kind: store.WorkLinkApproval, ID: "ap-1"}}
	o.addRefs(refs)
	refs[0], refs[1] = refs[1], refs[0]
	for _, key := range []threadKey{{store.WorkLinkAttention, "att-1"}, {store.WorkLinkApproval, "ap-1"}} {
		if got := o.refs[key]; got == nil || got.Kind != key.Kind || got.ID != key.ID {
			t.Errorf("ref remembered for %v = %+v", key, got)
		}
	}
}

// Should the rules ever meet a cycle of source keys, it is no one's work,
// with one warning naming its keys, never a stack overflow.
func TestACycleOfSourceKeysIsNoOnesWorkAndWarnsOnce(t *testing.T) {
	t.Parallel()
	f := newLinkFixture(t)
	o := newWorkOwners(f.db)
	var warnings []string
	o.warn = func(format string, args ...any) { warnings = append(warnings, fmt.Sprintf(format, args...)) }
	att := store.WorkRef{Kind: store.WorkLinkAttention, ID: "att-1", Source: "approvals", SourceKey: "ap-1"}
	// The approval's key names the Attention item, as the aliasing did.
	o.refs[threadKey{store.WorkLinkAttention, "att-1"}] = &att
	o.refs[threadKey{store.WorkLinkApproval, "ap-1"}] = &att
	o.allRefs = true

	for range 2 {
		if owner := o.ref(context.Background(), &att); owner != (workOwner{}) {
			t.Errorf("owner of a cycle = %+v, want none", owner)
		}
	}
	if len(warnings) != 1 {
		t.Fatalf("warnings = %q, want one", warnings)
	}
	if !strings.Contains(warnings[0], "approval ap-1 → approval ap-1") {
		t.Errorf("warning %q does not name the cycle", warnings[0])
	}
}

// A cycle of swarm parents is no one's work too.
func TestACycleOfTaskParentsIsNoOnesWork(t *testing.T) {
	t.Parallel()
	o := newWorkOwners(nil)
	var warnings []string
	o.warn = func(format string, args ...any) { warnings = append(warnings, fmt.Sprintf(format, args...)) }
	o.tasks["a"] = &store.WorkTask{ID: "a", Parent: "b"}
	o.tasks["b"] = &store.WorkTask{ID: "b", Parent: "a"}
	o.all = true
	if card := o.task(context.Background(), "a"); card != "" {
		t.Errorf("card of a parent cycle = %q, want none", card)
	}
	if len(warnings) != 1 {
		t.Errorf("warnings = %q, want one", warnings)
	}
}
