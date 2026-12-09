package crispasr

import (
	"os"
	"path/filepath"
	"runtime"
	"strings"
)

// Machine is what auto looks at to choose an accelerator; HostMachine reads
// this one's.
type Machine struct {
	OS, Arch string
	// Exists reports whether a path exists; Glob lists the paths a pattern
	// matches; ReadFile reads a file.
	Exists   func(path string) bool
	Glob     func(pattern string) []string
	ReadFile func(path string) ([]byte, error)
}

// HostMachine is this machine.
func HostMachine() Machine {
	return Machine{
		OS: runtime.GOOS, Arch: runtime.GOARCH,
		Exists:   func(p string) bool { _, err := os.Stat(p); return err == nil },
		Glob:     func(p string) []string { m, _ := filepath.Glob(p); return m },
		ReadFile: os.ReadFile,
	}
}

// vulkanLoaders are where Linux distributions put the Vulkan loader.
var vulkanLoaders = []string{
	"/usr/lib/x86_64-linux-gnu/libvulkan.so.1",
	"/usr/lib/aarch64-linux-gnu/libvulkan.so.1",
	"/usr/lib64/libvulkan.so.1",
	"/usr/lib/libvulkan.so.1",
	"/usr/local/lib/libvulkan.so.1",
}

// DetectAccelerator is what auto means on m: Metal on Apple silicon; on
// Linux amd64, CUDA when the NVIDIA driver is loaded, else Vulkan when a GPU
// render node and the Vulkan loader are there (AMD and Intel GPUs, and
// NVIDIA without CUDA); else the CPU. A guess that turns out wrong is caught
// when the build fails to start (the supervisor falls back to the CPU).
func DetectAccelerator(m Machine) Accelerator {
	switch {
	case m.OS == "darwin" && m.Arch == "arm64":
		return AcceleratorMetal
	case m.OS != "linux" || m.Arch != "amd64":
		return AcceleratorCPU
	case m.Exists("/proc/driver/nvidia/version"):
		return AcceleratorCUDA
	case len(m.Glob("/dev/dri/renderD*")) > 0 && m.hasVulkanLoader():
		return AcceleratorVulkan
	}
	return AcceleratorCPU
}

func (m Machine) hasVulkanLoader() bool {
	for _, p := range vulkanLoaders {
		if m.Exists(p) {
			return true
		}
	}
	return false
}

// Host is m as choosing a build needs it: on Linux amd64, whether the CPU
// has AVX2, from /proc/cpuinfo (assumed when it cannot be read); a Mac
// Intel CPU is taken to have it.
func (m Machine) Host() Host {
	h := Host{OS: m.OS, Arch: m.Arch, AVX2: true}
	if m.OS == "linux" && m.Arch == "amd64" && m.ReadFile != nil {
		if raw, err := m.ReadFile("/proc/cpuinfo"); err == nil {
			h.AVX2 = strings.Contains(string(raw), " avx2")
		}
	}
	return h
}
