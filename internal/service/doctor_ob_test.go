package service

import (
	"context"
	"errors"
	"strings"
	"testing"
	"time"
)

func TestDoctorRequiresObWhileLegatoRunsObsidianSync(t *testing.T) {
	cases := []struct {
		name   string
		break_ func(m *fakeMachine)
		result DoctorResult
		detail string
	}{
		{"missing", func(m *fakeMachine) { m.remove("ob") }, DoctorMissing, "not found"},
		{"broken", func(m *fakeMachine) { m.answer("ob --help", "", errors.New("exit status 1: Error: Cannot find module")) }, DoctorFailed, "Cannot find module"},
		{"hangs", func(m *fakeMachine) { m.answer("ob --help", "", context.DeadlineExceeded) }, DoctorFailed, "did not answer within 10s"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			m := healthyMachine()
			tc.break_(m)
			opts := m.options()
			run := opts.Run
			// ob has 10 seconds of its own; the fake's hang ends at once.
			opts.Run = func(ctx context.Context, path string, args ...string) ([]byte, error) {
				if strings.HasSuffix(path, "/ob") {
					deadline, ok := ctx.Deadline()
					if !ok || time.Until(deadline) < 9*time.Second {
						t.Errorf("ob --help ran with deadline %v (%v)", deadline, ok)
					}
					if a := m.answers["ob --help"]; errors.Is(a.err, context.DeadlineExceeded) {
						return nil, context.DeadlineExceeded
					}
				}
				return run(ctx, path, args...)
			}
			r := NewDoctor(opts).Check(context.Background(), DoctorConfig{DefaultAgent: "claude-code", ObsidianRunSync: true,
				RequiredBy: map[string]string{"ob": "Obsidian Sync (knowledge.obsidian.run_sync)"}}, false)
			c := findCheck(t, r, "ob")
			if c.Result != tc.result || !strings.Contains(c.Detail, tc.detail) || !c.Required || r.OK() {
				t.Fatalf("ob = %+v", c)
			}
			if !strings.Contains(c.Fix, "npm install -g obsidian-headless@0.0.14") {
				t.Fatalf("fix = %q", c.Fix)
			}
		})
	}
}

func TestDoctorSkipsObWhileLegatoDoesNotRunObsidianSync(t *testing.T) {
	m := healthyMachine()
	m.remove("ob")
	r := runDoctor(t, m, DoctorConfig{DefaultAgent: "claude-code"}, false)
	if c := findCheck(t, r, "ob"); c.Result != DoctorSkipped || c.Required || c.Detail == "" {
		t.Fatalf("ob = %+v", c)
	}
	if !r.OK() || m.ranCommand("ob --help") {
		t.Fatalf("report OK %v, ran ob %v", r.OK(), m.ranCommand("ob --help"))
	}
}

func TestDoctorChecksObOnItsOwn(t *testing.T) {
	m := healthyMachine()
	if c, ok := NewDoctor(m.options()).CheckTool(context.Background(), "ob"); !ok || c.Result != DoctorOK {
		t.Fatalf("CheckTool(ob) = %+v, %v", c, ok)
	}
}
