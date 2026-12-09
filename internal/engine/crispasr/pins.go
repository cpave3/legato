// Package crispasr installs and runs CrispASR (github.com/CrispStrobe/CrispASR),
// a C++/ggml speech-to-text runtime, with Cohere Transcribe 2 models, knowing
// nothing of Legato: the pinned release builds and model files (Pinned), the
// choice of a build for an OS, architecture and accelerator (Catalog.Runtime),
// downloads that resume, retry and are checked against their pinned SHA-256
// before anything is kept (Fetcher, Installer), a supervised server process
// on 127.0.0.1 (Supervisor) and its OpenAI-compatible transcription call
// (Client).
//
// Every file it downloads is named here, in code, with its size and SHA-256:
// a release tag, never "latest", and a Hugging Face commit, never a branch.
// Updating a pin is a code change.
package crispasr

import (
	"fmt"
	"slices"
	"strings"
)

// Accelerator is what a runtime build computes on.
type Accelerator string

const (
	AcceleratorAuto   Accelerator = "auto"
	AcceleratorCPU    Accelerator = "cpu"
	AcceleratorVulkan Accelerator = "vulkan"
	AcceleratorCUDA   Accelerator = "cuda"
	AcceleratorHIP    Accelerator = "hip"
	AcceleratorMetal  Accelerator = "metal"
)

// Accelerators lists the accelerators a setting may name, auto first.
func Accelerators() []Accelerator {
	return []Accelerator{AcceleratorAuto, AcceleratorCPU, AcceleratorVulkan, AcceleratorCUDA, AcceleratorHIP, AcceleratorMetal}
}

// GPU reports whether a is a GPU.
func (a Accelerator) GPU() bool {
	return a == AcceleratorVulkan || a == AcceleratorCUDA || a == AcceleratorHIP || a == AcceleratorMetal
}

// The models a setting may name.
const (
	ModelTranscribe2     = "transcribe-2"
	ModelTranscribe2Nano = "transcribe-2-nano"
)

// DefaultQuant is the quantisation the GGUF cards recommend.
const DefaultQuant = "q8_0"

// Asset is one release file of the runtime: a tarball holding one folder,
// Dir, with the crispasr binary in it.
type Asset struct {
	Name   string
	Size   int64
	SHA256 string
	// Dir is the one top-level folder the tarball holds.
	Dir string
}

// ModelFile is one GGUF file of a model at a pinned commit.
type ModelFile struct {
	Model string
	Quant string
	// Repo is the Hugging Face repository, Revision its commit.
	Repo     string
	Revision string
	Name     string
	Size     int64
	SHA256   string
}

// Catalog is what can be installed and where it comes from. Pinned is the
// only one Legato uses; tests make their own with a local server's
// addresses.
type Catalog struct {
	// Release is the runtime's release tag.
	Release string
	// RuntimeBase is the address the release's assets are under;
	// ModelBase the address models resolve under (Hugging Face).
	RuntimeBase string
	ModelBase   string
	// Runtimes maps a build key (see runtimeKey) to its asset.
	Runtimes map[string]Asset
	Models   []ModelFile
}

// RuntimeURL is where an asset of this catalog downloads from.
func (c Catalog) RuntimeURL(a Asset) string {
	return strings.TrimSuffix(c.RuntimeBase, "/") + "/" + c.Release + "/" + a.Name
}

// ModelURL is where a model file of this catalog downloads from.
func (c Catalog) ModelURL(m ModelFile) string {
	return strings.TrimSuffix(c.ModelBase, "/") + "/" + m.Repo + "/resolve/" + m.Revision + "/" + m.Name
}

// Model is the pinned file of a model in a quantisation.
func (c Catalog) Model(model, quant string) (ModelFile, error) {
	if quant == "" {
		quant = DefaultQuant
	}
	known := false
	for _, m := range c.Models {
		if m.Model == model {
			known = true
			if m.Quant == quant {
				return m, nil
			}
		}
	}
	if !known {
		return ModelFile{}, fmt.Errorf("unknown model %q: use %s or %s", model, ModelTranscribe2, ModelTranscribe2Nano)
	}
	return ModelFile{}, fmt.Errorf("model %s has no %q build: use one of %s", model, quant, strings.Join(c.Quants(), ", "))
}

// Quants lists the quantisations the catalog pins, sorted.
func (c Catalog) Quants() []string {
	var out []string
	for _, m := range c.Models {
		if !slices.Contains(out, m.Quant) {
			out = append(out, m.Quant)
		}
	}
	slices.Sort(out)
	return out
}

// Host is what choosing a runtime build needs to know of a machine.
type Host struct {
	OS, Arch string
	// AVX2 is whether an amd64 CPU has AVX2; without it the legacy CPU
	// build runs.
	AVX2 bool
}

// runtimeKey names a build in Catalog.Runtimes.
func runtimeKey(goos, goarch string, accel Accelerator, legacy bool) string {
	k := goos + "/" + goarch + "/" + string(accel)
	if legacy {
		k += "/legacy"
	}
	return k
}

// Runtime is the build of the runtime for h and accel. Auto must be
// resolved first (DetectAccelerator). A Metal build runs on a CPU too (with
// --no-gpu), so on Apple silicon CPU and Metal are one asset.
func (c Catalog) Runtime(h Host, accel Accelerator) (Asset, error) {
	if accel == AcceleratorAuto || accel == "" {
		return Asset{}, fmt.Errorf("resolve the accelerator before choosing a build")
	}
	legacy := accel == AcceleratorCPU && h.Arch == "amd64" && !h.AVX2
	if a, ok := c.Runtimes[runtimeKey(h.OS, h.Arch, accel, legacy)]; ok {
		return a, nil
	}
	if legacy {
		if a, ok := c.Runtimes[runtimeKey(h.OS, h.Arch, accel, false)]; ok {
			return a, nil
		}
	}
	var offered []string
	prefix := h.OS + "/" + h.Arch + "/"
	for k := range c.Runtimes {
		if rest, ok := strings.CutPrefix(k, prefix); ok && !strings.Contains(rest, "/") {
			offered = append(offered, rest)
		}
	}
	if len(offered) == 0 {
		return Asset{}, fmt.Errorf("local transcription has no runtime for %s/%s", h.OS, h.Arch)
	}
	slices.Sort(offered)
	return Asset{}, fmt.Errorf("local transcription has no %s runtime for %s/%s: use %s", accel, h.OS, h.Arch, strings.Join(offered, ", "))
}

// DefaultModel is the model to use when none is named: the 2B model on a
// GPU, Nano on a CPU, where the 2B model runs at about real time and
// dictation would wait as long as it took to speak.
func DefaultModel(accel Accelerator) string {
	if accel.GPU() {
		return ModelTranscribe2
	}
	return ModelTranscribe2Nano
}

const (
	pinnedRelease = "v0.8.57"
	pinnedNano    = "e6ea048e799a67d0d41085ccb48d72f34a6aaecb"
	pinned2B      = "22225efed010d41d55c7b6e188111088fab07be4"
	repoNano      = "cstr/cohere-transcribe-2.0-nano-GGUF"
	repo2B        = "cstr/cohere-transcribe-2.0-GGUF"
)

// Pinned is CrispASR v0.8.57 (2026-12-07, the first with Cohere Transcribe
// 2) and the GGUF builds of both models at the commits read on 2026-12-09.
// The SHA-256s are GitHub's asset digests and Hugging Face's LFS object IDs.
var Pinned = Catalog{
	Release:     pinnedRelease,
	RuntimeBase: "https://github.com/CrispStrobe/CrispASR/releases/download",
	ModelBase:   "https://huggingface.co",
	Runtimes: map[string]Asset{
		"linux/amd64/cpu":         {Name: "crispasr-linux-x86_64.tar.gz", Size: 45770855, SHA256: "fbe7f34ce647eb0c76e020bc2295c37d17ae8f166a3a9f009c16877aaec838d4", Dir: "crispasr-linux-x86_64"},
		"linux/amd64/cpu/legacy":  {Name: "crispasr-linux-x86_64-cpu-legacy.tar.gz", Size: 45449041, SHA256: "8ea2cea21b1f14d39b0b4762485d643cf8a86a214dbd40ce4232d4ddd73891bc", Dir: "crispasr-linux-x86_64-cpu-legacy"},
		"linux/amd64/vulkan":      {Name: "crispasr-linux-x86_64-vulkan.tar.gz", Size: 73138387, SHA256: "91b77cb22ad0f9a5a6ec292655525c7a0181dbc8c192957a5655279217ef0f60", Dir: "crispasr-linux-x86_64-vulkan"},
		"linux/amd64/cuda":        {Name: "crispasr-linux-x86_64-cuda.tar.gz", Size: 277324425, SHA256: "b2a7798c8c4215c3c69fbea1a3680c4bd41dbc3523c554e006a8af2dfc3a711b", Dir: "crispasr-linux-x86_64-cuda"},
		"linux/amd64/hip":         {Name: "crispasr-linux-x86_64-hip.tar.gz", Size: 134532596, SHA256: "1d7d71aa99fd38cc909e31e17e31c8eaa2d1980988742607593160fc0322e47a", Dir: "crispasr-linux-x86_64-hip"},
		"linux/arm64/cpu":         {Name: "crispasr-linux-arm64.tar.gz", Size: 30779287, SHA256: "d4fd9a8e3dc8e3e7901ae8c456fe04681b4c2185f70285692902b7e22c31cb22", Dir: "crispasr-linux-arm64"},
		"darwin/arm64/metal":      {Name: "crispasr-macos-arm64.tar.gz", Size: 19327460, SHA256: "b66466005a270ed7b1a2cb43c98e8815d6de74fbe0e9f4b735dc7a102494e02a", Dir: "crispasr-macos-arm64"},
		"darwin/arm64/cpu":        {Name: "crispasr-macos-arm64.tar.gz", Size: 19327460, SHA256: "b66466005a270ed7b1a2cb43c98e8815d6de74fbe0e9f4b735dc7a102494e02a", Dir: "crispasr-macos-arm64"},
		"darwin/amd64/cpu":        {Name: "crispasr-macos-x86_64.tar.gz", Size: 19919125, SHA256: "28702f6b1f13306506a534049d7ee792fabd0ee6bef3f0e90860af4d9dd28759", Dir: "crispasr-macos-x86_64"},
		"darwin/amd64/cpu/legacy": {Name: "crispasr-macos-x86_64-cpu-legacy.tar.gz", Size: 19724656, SHA256: "3a0806c5fd77b5f2d73189ee02af70a12e17f3f71688f26b896612a2a7fc706e", Dir: "crispasr-macos-x86_64-cpu-legacy"},
	},
	Models: []ModelFile{
		{Model: ModelTranscribe2Nano, Quant: "q4_k", Repo: repoNano, Revision: pinnedNano, Name: "cohere-transcribe-2-nano-q4_k.gguf", Size: 283641920, SHA256: "8371a9b6f043166d2775094de78bf070f949959abb5739be247c5300b8deb3b6"},
		{Model: ModelTranscribe2Nano, Quant: "q5_k", Repo: repoNano, Revision: pinnedNano, Name: "cohere-transcribe-2-nano-q5_k.gguf", Size: 338856000, SHA256: "3382370e11f8bc6bf69e98873af20fc8fdb04f30bdc57521640f740405f5acbe"},
		{Model: ModelTranscribe2Nano, Quant: "q6_k", Repo: repoNano, Revision: pinnedNano, Name: "cohere-transcribe-2-nano-q6_k.gguf", Size: 397520960, SHA256: "77919e89a45e898e34c73c91a2cecf1d7376ff7aed42422776596a3b3753a968"},
		{Model: ModelTranscribe2Nano, Quant: "q8_0", Repo: repoNano, Revision: pinnedNano, Name: "cohere-transcribe-2-nano-q8_0.gguf", Size: 504498240, SHA256: "190d17c4cc5eb57cea55d4b8dae41ec1c033c6f7e8a7bd1efcd526d0cc4e9037"},
		{Model: ModelTranscribe2Nano, Quant: "f16", Repo: repoNano, Revision: pinnedNano, Name: "cohere-transcribe-2-nano-f16.gguf", Size: 918603776, SHA256: "c3dca05556a881d37d9af2aeeb0b0fe90b2c11be9fda668369522524887f824c"},
		{Model: ModelTranscribe2, Quant: "q4_k", Repo: repo2B, Revision: pinned2B, Name: "cohere-transcribe-2-q4_k.gguf", Size: 1251917792, SHA256: "1d20179c4e6a1025b88be8b688e0fd3889064d81e78ba035c5dc9d1e1a722960"},
		{Model: ModelTranscribe2, Quant: "q5_k", Repo: repo2B, Revision: pinned2B, Name: "cohere-transcribe-2-q5_k.gguf", Size: 1517371360, SHA256: "f13ebce25f139a2cff7055b185a54238bc63f47f849ca41cedc5592a9761bb41"},
		{Model: ModelTranscribe2, Quant: "q6_k", Repo: repo2B, Revision: pinned2B, Name: "cohere-transcribe-2-q6_k.gguf", Size: 1799415776, SHA256: "ec82474c15aaa0b071b58fdb94fb989224fd4d44b1916dbcd0038b8d11a35fc9"},
		{Model: ModelTranscribe2, Quant: "q8_0", Repo: repo2B, Revision: pinned2B, Name: "cohere-transcribe-2-q8_0.gguf", Size: 2313732064, SHA256: "4f9e7fa9b5af1f4f993d6984f2218ffa38502a8578dc821f99aecefbea561820"},
		{Model: ModelTranscribe2, Quant: "f16", Repo: repo2B, Revision: pinned2B, Name: "cohere-transcribe-2-f16.gguf", Size: 4304633760, SHA256: "2b15a870c4db0a3777143ecb8679b48d27b3aed22b66b4b49a7371444a8f511a"},
	},
}
