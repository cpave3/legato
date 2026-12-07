package gitrepo

import (
	"context"
	"errors"
	"fmt"
	"os"
)

// Patch is the unified diff of what the checkout holding dir changed since
// from (a commit), else since it left its base branch: committed and
// uncommitted changes, and the untracked files as new ones (a binary file
// is named, not shown). It is cut at limit bytes, truncated then true.
//
// git runs as Changes runs it, on a scratch folder that borrows the
// checkout's objects and a copy of its index, so nothing the checkout's
// configuration names runs and nothing in the checkout is written: the
// untracked files are marked to be added in the copy only.
func (r Runner) Patch(ctx context.Context, dir, from string, limit int) (patch string, truncated bool, err error) {
	ctx, cancel := context.WithTimeout(ctx, changesTimeLimit)
	defer cancel()
	defer func() {
		if err != nil && errors.Is(ctx.Err(), context.DeadlineExceeded) {
			err = fmt.Errorf("%w: %w", ErrTimeLimit, err)
		}
	}()
	checkout, err := openCheckout(dir)
	if err != nil {
		return "", false, err
	}
	defer checkout.Close()
	_, head, err := headIn(checkout.gitDir, checkout.refs)
	if err != nil {
		return "", false, err
	}
	if head == "" {
		return "", false, fmt.Errorf("%w: nothing is committed yet", ErrNoCommit)
	}
	scratch, err := r.scratchOf(ctx, checkout, head)
	if err != nil {
		return "", false, err
	}
	defer os.RemoveAll(scratch.dir)
	base, _, err := scratch.base(ctx, checkout.refs, head, from)
	if err != nil {
		return "", false, err
	}
	untracked, err := scratch.untracked(ctx)
	if err != nil {
		return "", false, err
	}
	if len(untracked) > 0 {
		if _, err := scratch.git(ctx, "add", "--intent-to-add", "--all", "--", "."); err != nil {
			return "", false, err
		}
	}
	out, err := scratch.git(ctx, "diff", "-p", "-M", "--no-color", "--no-ext-diff", "--no-textconv", "--ignore-submodules=dirty", base, "--")
	if err != nil {
		return "", false, err
	}
	if limit >= 0 && len(out) > limit {
		return out[:limit], true, nil
	}
	return out, false, nil
}
