package service

import (
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"syscall"
	"time"

	"github.com/cpave3/legato/internal/engine/store"
	"github.com/cpave3/legato/internal/leaf/evalsession"
)

// verifyFixture compares bounded regular files inside the trial world. Never
// execute code from the checkout or accept a model's assertion of success.
func verifyFixture(dir string, want map[string]string) (bool, error) {
	root, err := os.OpenRoot(dir)
	if err != nil {
		return false, err
	}
	defer root.Close()
	for name, text := range want {
		info, err := root.Lstat(name)
		if errors.Is(err, os.ErrNotExist) {
			return false, nil
		}
		if err != nil {
			return false, err
		}
		if !info.Mode().IsRegular() || info.Size() != int64(len(text)) {
			return false, nil
		}
		f, err := root.OpenFile(name, os.O_RDONLY|syscall.O_NONBLOCK|syscall.O_NOFOLLOW, 0)
		if err != nil {
			return false, err
		}
		got, err := io.ReadAll(io.LimitReader(f, int64(len(text))+1))
		f.Close()
		if err != nil {
			return false, err
		}
		if string(got) != text {
			return false, nil
		}
	}
	return true, nil
}

// ObserveEvalSession runs on the host after tool results and once more at
// final settlement. Only the host can supply correctness and elapsed time.
func ObserveEvalSession(ctx context.Context, db *store.Store, id string, report *evalsession.Report) error {
	plan, err := db.EvalSessionPlan(ctx, id)
	if err != nil {
		return err
	}
	if plan == nil {
		return errors.New("execution has no controlled session")
	}
	execution, err := db.GetExecution(ctx, id)
	if err != nil {
		return err
	}
	mark, err := db.ExecutionEvalMark(ctx, id)
	if err != nil {
		return err
	}
	if mark != store.ExecutionEvalTrial || execution.Status != store.ExecutionRunning {
		return errors.New("not a running pure trial")
	}
	if report != nil {
		report.Verified = nil
		report.FirstVerifiedMS = nil
		var forced, reopens int
		for _, cp := range plan.Checkpoints {
			if cp.Compact {
				forced++
			}
			if cp.Reopen {
				reopens++
			}
		}
		if report.Reopens != reopens || len(report.Compactions) < forced || report.Turns != len(plan.Checkpoints)+1 {
			return errors.New("incomplete trial checkpoints")
		}
		if report.Reserve <= 0 || report.Observed <= report.Reserve || report.Observed > report.Capacity ||
			(plan.ContextWindow != nil && report.Observed != *plan.ContextWindow) {
			return fmt.Errorf("session did not honor trial controls")
		}
		report.Requested = plan.ContextWindow
	}
	if len(plan.Verify) > 0 {
		ok, err := verifyFixture(execution.WorkingDir, plan.Verify)
		if err != nil {
			return err
		}
		if ok {
			if err := db.RecordVerifiedEdit(ctx, id, time.Since(execution.StartedAt).Milliseconds()); err != nil {
				return err
			}
		}
		if report != nil {
			report.Verified = &ok
		}
	}
	if report == nil {
		return nil
	}
	return db.EndEvalSession(ctx, id, *report)
}
