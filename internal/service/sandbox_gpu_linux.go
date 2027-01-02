package service

import (
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"

	"github.com/cpave3/legato/internal/engine/sandbox"
	"golang.org/x/sys/unix"
)

func verifyRenderNode(path string) error {
	var stat unix.Stat_t
	if err := unix.Lstat(path, &stat); err != nil {
		return err
	}
	if stat.Mode&unix.S_IFMT != unix.S_IFCHR || unix.Major(stat.Rdev) != 226 || fmt.Sprintf("/dev/dri/renderD%d", unix.Minor(stat.Rdev)) != path {
		return fmt.Errorf("not a DRM render node: %s", path)
	}
	return unix.Access(path, unix.R_OK|unix.W_OK)
}

// Resolve the PCI function on every launch. Reconstruct the libdrm sysfs
// links with selected attributes instead of binding the device's subtree.
func addAMD(p *sandbox.Plan, sys, bdf string, verify func(string) error) error {
	device, err := filepath.EvalSymlinks(filepath.Join(sys, "bus/pci/devices", bdf))
	if err != nil {
		return err
	}
	vendor, err := os.ReadFile(filepath.Join(device, "vendor"))
	if err != nil || strings.TrimSpace(string(vendor)) != "0x1002" || !within(device, filepath.Join(sys, "devices")) || filepath.Base(device) != bdf {
		return fmt.Errorf("%s: expected AMD PCI device", bdf)
	}
	event, err := os.ReadFile(filepath.Join(device, "uevent"))
	if err != nil || !slices.Contains(strings.Split(string(event), "\n"), "DRIVER=amdgpu") {
		return fmt.Errorf("%s: expected amdgpu driver", bdf)
	}
	nodes, err := filepath.Glob(filepath.Join(device, "drm/renderD*"))
	if err != nil || len(nodes) != 1 {
		return fmt.Errorf("%s: expected one render node", bdf)
	}
	name := filepath.Base(nodes[0])
	minor, err := strconv.Atoi(strings.TrimPrefix(name, "renderD"))
	devnum := fmt.Sprintf("226:%d", minor)
	raw, readErr := os.ReadFile(filepath.Join(nodes[0], "dev"))
	if err != nil || minor < 128 || minor > 191 || readErr != nil || strings.TrimSpace(string(raw)) != devnum {
		return fmt.Errorf("invalid DRM device %s", name)
	}
	node := "/dev/dri/" + name
	if err := verify(node); err != nil {
		return err
	}
	p.Mounts = append(p.Mounts, sandbox.Mount{Kind: sandbox.RenderNode, Path: node})
	drm := "drm/" + name
	for _, attr := range []string{"vendor", "device", "subsystem_vendor", "subsystem_device", "revision", "class", "uevent", "mem_info_vram_used", "mem_info_vram_total", drm + "/dev", drm + "/uevent"} {
		path := filepath.Join(device, attr)
		if strings.HasPrefix(attr, "mem_info_") {
			if _, err := os.ReadFile(path); err != nil {
				return err
			}
		}
		p.Mounts = append(p.Mounts, sandbox.Mount{Kind: sandbox.ReadOnly, Path: path})
	}
	link := func(path, target string) {
		p.Mounts = append(p.Mounts, sandbox.Mount{Kind: sandbox.Symlink, Path: path, Target: target})
	}
	render := filepath.Join(device, drm)
	link("/sys/class/drm/"+name, render)
	link("/sys/dev/char/"+devnum, render)
	link("/sys/bus/pci/devices/"+bdf, device)
	link(device+"/subsystem", "/sys/bus/pci")
	link("/sys/bus/pci/drivers/amdgpu/"+bdf, device)
	link(device+"/driver", "/sys/bus/pci/drivers/amdgpu")
	link(render+"/device", device)
	link(render+"/subsystem", "/sys/class/drm")
	p.Setenv["LEGATO_RENDER_NODE"] = node
	p.Setenv["LEGATO_GPU_SYSFS"] = device
	return nil
}
