// Package hostload reads how loaded the machine is: its memory, its load
// average and its CPUs. What a platform does not say is left out; only
// Linux's /proc is read.
package hostload

import (
	"os"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
)

// Reading is one look at the machine; Memory and Load are nil when they
// cannot be read.
type Reading struct {
	Memory *Memory
	Load   *LoadAverage
	// CPUs is how many CPUs this process may use.
	CPUs int
}

// Memory is the machine's memory. Available is what can still be used
// without swapping, which is more than what is free.
type Memory struct {
	TotalBytes     uint64 `json:"total_bytes"`
	AvailableBytes uint64 `json:"available_bytes"`
}

// LoadAverage is the load average over the last 1, 5 and 15 minutes.
type LoadAverage struct {
	One     float64 `json:"one"`
	Five    float64 `json:"five"`
	Fifteen float64 `json:"fifteen"`
}

// Host reads this machine; Proc is /proc when empty.
type Host struct{ Proc string }

// Read looks at the machine now.
func (h Host) Read() Reading {
	dir := h.Proc
	if dir == "" {
		dir = "/proc"
	}
	reading := Reading{CPUs: runtime.NumCPU()}
	if data, err := os.ReadFile(filepath.Join(dir, "meminfo")); err == nil {
		reading.Memory = parseMemory(string(data))
	}
	if data, err := os.ReadFile(filepath.Join(dir, "loadavg")); err == nil {
		reading.Load = parseLoad(string(data))
	}
	return reading
}

// parseMemory reads meminfo's lines, such as "MemTotal:  65536 kB".
func parseMemory(text string) *Memory {
	field := func(name string) (uint64, bool) {
		for line := range strings.Lines(text) {
			fields := strings.Fields(line)
			if len(fields) == 3 && fields[0] == name+":" && fields[2] == "kB" {
				kb, err := strconv.ParseUint(fields[1], 10, 64)
				return kb * 1024, err == nil
			}
		}
		return 0, false
	}
	total, ok := field("MemTotal")
	if !ok {
		return nil
	}
	available, ok := field("MemAvailable")
	if !ok {
		return nil
	}
	return &Memory{TotalBytes: total, AvailableBytes: available}
}

// parseLoad reads loadavg, such as "0.52 0.58 0.59 1/813 12345".
func parseLoad(text string) *LoadAverage {
	fields := strings.Fields(text)
	if len(fields) < 3 {
		return nil
	}
	var averages [3]float64
	for i := range averages {
		value, err := strconv.ParseFloat(fields[i], 64)
		if err != nil {
			return nil
		}
		averages[i] = value
	}
	return &LoadAverage{One: averages[0], Five: averages[1], Fifteen: averages[2]}
}
