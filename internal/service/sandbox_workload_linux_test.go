package service

import (
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/cpave3/legato/config"
	"github.com/cpave3/legato/internal/engine/sandbox"
	"github.com/cpave3/legato/internal/engine/store"
)

func workloadRun(t *testing.T, plan sandbox.Plan, script string) (string, error) {
	t.Helper()
	args, err := (sandbox.Bwrap{}).Wrap(plan, []string{"sh", "-ec", script})
	if err != nil {
		t.Fatal(err)
	}
	cmd := exec.Command(args[0], args[1:]...)
	cmd.Env = []string{"HOME=" + plan.Home, "PATH=/usr/bin:/bin", "DISPLAY=:77", "DBUS_SESSION_BUS_ADDRESS=bad"}
	out, err := cmd.CombinedOutput()
	return string(out), err
}

func TestWorkloadDirectFlatpak(t *testing.T) {
	in := bwrapFixture(t)
	if runtime.GOARCH != "amd64" || exec.Command("/usr/bin/python3", "-c", "import gi").Run() != nil || exec.Command("/usr/bin/flatpak", "--version").Run() != nil {
		t.Skip("needs x86_64, Flatpak and PyGObject")
	}
	root := t.TempDir()
	if out, err := exec.Command("bash", "testdata/flatpak.sh", root).CombinedOutput(); err != nil {
		t.Fatalf("%s: %v", out, err)
	}
	plan, err := BuildSandboxPlan(in)
	if err != nil {
		t.Fatal(err)
	}
	w := config.SandboxWorkload{Flatpaks: []string{"user/app/org.example.Test/x86_64/stable", "system/runtime/org.example.Runtime/x86_64/stable"}}
	if err := workloadMounts(&plan, in, w, root+"/user", root+"/system"); err != nil {
		t.Fatal(err)
	}
	out, err := workloadRun(t, plan, `
 test -z "${DISPLAY-}${DBUS_SESSION_BUS_ADDRESS-}"
 test "$(stat -c %a "$XDG_RUNTIME_DIR")" = 700
 for arg in --command=sh --device=all --socket=session-bus --filesystem=host --filesystem=/ --filesystem=/run/user --share=network; do
   if flatpak run "$arg" org.example.Test; then exit 11; fi
 done
 if flatpak run --system org.example.Test; then exit 14; fi
 if flatpak run org.example.Other; then exit 12; fi
 if touch "$FLATPAK_USER_DIR/app/org.example.Test/current/active/metadata"; then exit 13; fi
 mkdir -p "$PWD/test home"
 flatpak run --no-session-bus --no-a11y-bus --nodevice=input --filesystem="$PWD" --env=XDG_DATA_HOME="$PWD/test home" org.example.Test --headless
 test -f "test home/result"
 mkdir "second home"
 XDG_DATA_HOME="$PWD/second home" flatpak run --user org.example.Test --headless
 test -f "second home/result"
 flatpak run org.example.Test --headless
 test -f /tmp/legato-apps/org.example.Test/data/result
 `)
	if strings.Contains(out, "NETLINK_ROUTE") {
		t.Skip(out)
	}
	if err != nil || !strings.Contains(out, "args=--headless") {
		t.Fatalf("%s: %v", out, err)
	}
	if _, err := os.Stat(filepath.Join(in.WorkDir, "test home/result")); err != nil {
		t.Fatal(err)
	}
	t.Run("gate required", func(t *testing.T) {
		gated, err := BuildSandboxPlan(in)
		if err != nil {
			t.Fatal(err)
		}
		script, profile := in, w
		script.ExecutionID = "ex-gate"
		profile.Gate = "absent"
		if err := addFlatpaks(&gated, script, profile, root+"/user", root+"/system"); err != nil {
			t.Fatal(err)
		}
		out, err := workloadRun(t, gated, "flatpak run org.example.Test --headless")
		if err == nil || !strings.Contains(out, "workload gate unavailable") {
			t.Fatalf("missing gate: %s %v", out, err)
		}
	})
	if _, err := exec.LookPath("Xvfb"); err == nil {
		t.Run("private X11", func(t *testing.T) {
			plan.NoNetwork = true
			out, err := workloadRun(t, plan, `
 mkdir -p /tmp/.X11-unix
 Xvfb :68 -screen 0 320x240x24 -nolisten tcp &
 for i in $(seq 1 50); do test ! -S /tmp/.X11-unix/X68 || break; sleep 0.02; done
 DISPLAY=:68 LEGATO_RENDER_NODE=fixture flatpak run org.example.Test --display
 `)
			if err != nil || !strings.Contains(out, "args=--display") {
				t.Fatalf("%s: %v", out, err)
			}
		})
	}
}

func TestWorkloadPicksAMDByPCINotCardNumber(t *testing.T) {
	root := t.TempDir()
	for i, bdf := range []string{"0000:02:00.0", "0000:08:00.0"} {
		dev := filepath.Join(root, "devices/pci0000:00", bdf)
		bus := filepath.Join(root, "bus/pci/devices")
		if err := os.MkdirAll(bus, 0755); err != nil {
			t.Fatal(err)
		}
		if err := os.Symlink(dev, filepath.Join(bus, bdf)); err != nil {
			t.Fatal(err)
		}
		render := "renderD" + strconv.Itoa(128+i)
		if err := os.MkdirAll(filepath.Join(dev, "drm", render), 0755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(dev, "uevent"), []byte("DRIVER=amdgpu\n"), 0600); err != nil {
			t.Fatal(err)
		}
		for name, value := range map[string]string{"vendor": "0x1002", "mem_info_vram_used": "1", "mem_info_vram_total": "2", "drm/" + render + "/dev": "226:" + strconv.Itoa(128+i)} {
			if err := os.WriteFile(filepath.Join(dev, name), []byte(value), 0600); err != nil {
				t.Fatal(err)
			}
		}
	}
	plan := sandbox.Plan{Setenv: map[string]string{}}
	if err := addAMD(&plan, root, "0000:08:00.0", func(path string) error { return nil }); err != nil {
		t.Fatal(err)
	}
	if plan.Setenv["LEGATO_RENDER_NODE"] != "/dev/dri/renderD129" {
		t.Fatalf("%v", plan.Setenv)
	}
	var node, metrics int
	for _, m := range plan.Mounts {
		if m.Kind == sandbox.RenderNode {
			node++
		}
		if strings.Contains(m.Path, "mem_info_vram_") && m.Kind == sandbox.ReadOnly {
			metrics++
		}
		if strings.Contains(m.Path, "0000:02:00.0") || m.Path == "/sys" || m.Path == "/dev/dri" {
			t.Fatal(m)
		}
	}
	if node != 1 || metrics != 2 {
		t.Fatal(plan.Mounts)
	}
	if err := addAMD(&plan, root, "0000:08:00.0", func(string) error { return os.ErrPermission }); err == nil {
		t.Fatal("denied device accepted")
	}
	if err := os.WriteFile(filepath.Join(root, "bus/pci/devices/0000:02:00.0/uevent"), []byte("DRIVER=other\n"), 0600); err != nil {
		t.Fatal(err)
	}
	if err := addAMD(&plan, root, "0000:02:00.0", func(string) error { return nil }); err == nil {
		t.Fatal("wrong driver accepted")
	}
	if err := addAMD(&plan, root, "0000:01:00.0", nil); err == nil {
		t.Fatal("missing GPU accepted")
	}
}

func TestWorkloadGateAcrossSandboxes(t *testing.T) {
	in := bwrapFixture(t)
	in.RuntimeDir = filepath.Join(t.TempDir(), "legato")
	root := t.TempDir()
	proc := filepath.Join(root, "proc")
	if err := os.Mkdir(proc, 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(proc+"/meminfo", []byte("MemAvailable: 8192000 kB\n"), 0600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(proc+"/loadavg", []byte("0.1 0.2 0.3\n"), 0600); err != nil {
		t.Fatal(err)
	}
	gate := filepath.Join(in.RuntimeDir, "workloads", "example")
	cmd := exec.Command("/usr/bin/python3", "-B", "-c", `import gate,sys,pathlib
gate.serve(gate.parse(["--dir",sys.argv[1],"serve","--engine-prefix","dummy","--slots","1","--displays","1","--max-load","4","--reserve-mib","1024"]),pathlib.Path(sys.argv[2]))`, gate, proc)
	cmd.Dir = "workload"
	cmd.Stderr = os.Stderr
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = cmd.Process.Kill(); _ = cmd.Wait() })
	for i := 0; i < 100; i++ {
		if _, err := os.Stat(gate + "/status.sock"); err == nil {
			break
		}
		time.Sleep(20 * time.Millisecond)
	}
	p, err := BuildSandboxPlan(in)
	if err != nil {
		t.Fatal(err)
	}
	if err := addGate(&p, in, "example"); err != nil {
		t.Fatal(err)
	}
	run := func(code string, want bool) {
		t.Helper()
		out, err := workloadRun(t, p, code)
		if (err == nil) != want || strings.Contains(out, "private-player") {
			t.Fatalf("%s: %s %v", code, out, err)
		}
	}
	run(`"$LEGATO_GATE" status && "$LEGATO_GATE" run --engine -- true`, true)
	run(`touch /run/legato-workload/gate/suite.lock`, false)
	if err := os.Mkdir(proc+"/100", 0700); err != nil {
		t.Fatal(err)
	}
	run(`"$LEGATO_GATE" run --engine -- true`, false)
	if err := os.WriteFile(proc+"/100/comm", []byte("dummy"), 0600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(proc+"/100/cmdline", []byte("private-player"), 0600); err != nil {
		t.Fatal(err)
	}
	run(`"$LEGATO_GATE" run --engine -- true`, false)
	if err := os.RemoveAll(proc + "/100"); err != nil {
		t.Fatal(err)
	}
	args, err := (sandbox.Bwrap{}).Wrap(p, []string{"sh", "-ec", `"$LEGATO_GATE" run --engine --suite shared -- sh -c 'touch ready; read line'`})
	if err != nil {
		t.Fatal(err)
	}
	holder := exec.Command(args[0], args[1:]...)
	stdin, err := holder.StdinPipe()
	if err != nil {
		t.Fatal(err)
	}
	defer stdin.Close()
	holder.Stderr = os.Stderr
	if err := holder.Start(); err != nil {
		t.Fatal(err)
	}
	for i := 0; i < 100; i++ {
		if _, err := os.Stat(in.WorkDir + "/ready"); err == nil {
			break
		}
		time.Sleep(20 * time.Millisecond)
	}
	run(`"$LEGATO_GATE" run --engine -- true`, false)
	run(`"$LEGATO_GATE" run --suite shared -- true`, true)
	run(`"$LEGATO_GATE" run --suite exclusive -- true`, false)
	if exec.Command("flock", "-n", "-x", gate+"/suite.lock", "true").Run() == nil {
		t.Fatal("host got exclusive suite")
	}
	_, _ = stdin.Write([]byte("done\n"))
	if err := holder.Wait(); err != nil {
		t.Fatal(err)
	}
	run(`"$LEGATO_GATE" run --engine --suite exclusive -- true`, true)
}

func TestWorkloadSpawnRequiresGateOnlyForBoundCheckoutAndRecordedClone(t *testing.T) {
	trusted, other, data := t.TempDir(), t.TempDir(), t.TempDir()
	clone := filepath.Join(data, "jobs", "ex-old", "test")
	if err := os.MkdirAll(clone, 0700); err != nil {
		t.Fatal(err)
	}
	backend := &fakeBackend{}
	svc, db, _ := sandboxedService(t, backend, func(s *SandboxSettings) {
		s.Base.DataDir = data
		s.Backend = sandbox.Bwrap{Path: "/usr/bin/bwrap"}
		s.Workloads = []config.SandboxWorkload{{Repo: "github.com/acme/test", Checkout: trusted, Gate: "offline"}}
	})
	for _, id := range []string{"one", "two", "three"} {
		createTask(t, db, id)
	}
	if _, err := db.CreateJobClone(t.Context(), store.JobClone{ExecutionID: "ex-old", TaskID: "three", Repo: "acme/test", Path: clone, CreatedAt: time.Now()}); err != nil {
		t.Fatal(err)
	}
	for id, dir := range map[string]string{"one": trusted, "two": other, "three": clone} {
		err := svc.SpawnAgent(t.Context(), id, 0, 0, AgentSpawnOptions{WorkingDir: dir})
		if id == "two" && err != nil || id != "two" && (err == nil || !strings.Contains(err.Error(), "workload gate")) {
			t.Errorf("%s: %v", dir, err)
		}
	}
}

func TestWorkloadGatePolicy(t *testing.T) {
	if _, err := exec.LookPath("python3"); err != nil {
		t.Skip("requires Python 3")
	}
	if out, err := exec.Command("python3", "-B", "workload/test_gate.py").CombinedOutput(); err != nil {
		t.Fatalf("%s: %v", out, err)
	}
}
