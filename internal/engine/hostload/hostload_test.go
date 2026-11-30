package hostload

import (
	"os"
	"path/filepath"
	"testing"
)

func proc(t *testing.T, files map[string]string) Host {
	t.Helper()
	dir := t.TempDir()
	for name, content := range files {
		if err := os.WriteFile(filepath.Join(dir, name), []byte(content), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	return Host{Proc: dir}
}

func TestReadGivesTheMachinesMemoryAndLoad(t *testing.T) {
	t.Parallel()
	got := proc(t, map[string]string{
		"meminfo": "MemTotal:       65536 kB\nMemFree:          100 kB\nMemAvailable:   1024 kB\nHugePages_Total:       0\n",
		"loadavg": "17.50 12.25 6.00 3/4321 999\n",
	}).Read()
	if got.Memory == nil || *got.Memory != (Memory{TotalBytes: 64 << 20, AvailableBytes: 1 << 20}) {
		t.Errorf("memory %+v", got.Memory)
	}
	if got.Load == nil || *got.Load != (LoadAverage{One: 17.5, Five: 12.25, Fifteen: 6}) {
		t.Errorf("load %+v", got.Load)
	}
	if got.CPUs < 1 {
		t.Errorf("cpus %d", got.CPUs)
	}
}

func TestReadLeavesOutWhatCannotBeRead(t *testing.T) {
	t.Parallel()
	for name, files := range map[string]map[string]string{
		"no /proc":  nil,
		"malformed": {"meminfo": "MemTotal: lots kB\nMemAvailable: 1 kB\n", "loadavg": "busy\n"},
		// An old kernel, which does not say what is available.
		"partial": {"meminfo": "MemTotal: 65536 kB\nMemFree: 100 kB\n", "loadavg": "1.0 2.0\n"},
	} {
		if got := proc(t, files).Read(); got.Memory != nil || got.Load != nil {
			t.Errorf("%s: %+v %+v, want neither", name, got.Memory, got.Load)
		}
	}
}
