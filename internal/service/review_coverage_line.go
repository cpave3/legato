package service

import (
	"context"
	"fmt"
	"maps"
	"slices"
	"strings"
)

// coverage-line (LEG-1084): a Finding post-processor that adds one line to
// each pull request's review body saying what the pass covered of it, from
// the pass's manifest: how many files it has, how many changed since the
// baseline pass and how many of those the reviewer was given to read in
// full, and how many it was told it may skim, with their tags. It changes
// no finding, and is deterministic. It counts the files the manifest lists:
// those File annotators classified, or that a Prompt section which reads
// them (scope-manifest, size-tier) made the pass list, every one then to
// review. With neither the manifest lists no files, and it says nothing
// of them. It also counts the repeated nits the modules before it left
// out (repeat-nit, LEG-1101), so it goes after them: a preset that lists it
// before repeat-nit is refused (its After).

// coverageLine is the coverage-line module.
type coverageLine struct{}

func (coverageLine) Process(_ context.Context, in ReviewFindingsInput) (ReviewFindingsOutput, error) {
	out := ReviewFindingsOutput{Findings: in.Findings}
	repeated := map[int]int{}
	for _, r := range in.Repeated {
		repeated[r.Finding.PR]++
	}
	if in.Manifest != nil {
		since := in.Manifest.Baseline.Pass
		for _, pr := range manifestPRs(in.Manifest.Files) {
			uncompared := slices.Contains(in.Manifest.Baseline.Uncompared, pr)
			text := coverageText(filesOfPR(in.Manifest.Files, pr), since, in.Manifest.Widening.Full, uncompared)
			out.BodyLines = append(out.BodyLines, ReviewBodyLine{PR: pr, Text: withRepeated(text, repeated[pr])})
			delete(repeated, pr)
		}
	}
	for _, pr := range slices.Sorted(maps.Keys(repeated)) {
		out.BodyLines = append(out.BodyLines, ReviewBodyLine{PR: pr, Text: repeatedText(repeated[pr]) + "."})
	}
	return out, nil
}

// withRepeated adds to a pull request's line how many repeated nits were
// left out of it, if any.
func withRepeated(line string, n int) string {
	if n == 0 {
		return line
	}
	return strings.TrimSuffix(line, ".") + "; " + repeatedText(n) + "."
}

func repeatedText(n int) string {
	return fmt.Sprintf("%d repeated %s left out", n, plural(n, "nit", "nits"))
}

// manifestPRs are the pull requests of a manifest's files, in the order
// they first appear.
func manifestPRs(files []ReviewManifestFile) []int {
	var out []int
	for _, f := range files {
		if !slices.Contains(out, f.PR) {
			out = append(out, f.PR)
		}
	}
	return out
}

func filesOfPR(files []ReviewManifestFile, pr int) []ReviewManifestFile {
	var out []ReviewManifestFile
	for _, f := range files {
		if f.PR == pr {
			out = append(out, f)
		}
	}
	return out
}

// coverageCount is what coverage-line counts of one pull request's files.
type coverageCount struct {
	files, changed, changedRead, skimmed int
	tags                                 []string
}

func countCoverage(files []ReviewManifestFile) coverageCount {
	c := coverageCount{files: len(files)}
	for _, f := range files {
		skim := f.Class == ReviewFileClassSkim
		if skim {
			c.skimmed++
			c.tags = unionTags(c.tags, f.Tags)
		}
		if f.ChangedSinceBaseline {
			c.changed++
			if !skim {
				c.changedRead++
			}
		}
	}
	slices.Sort(c.tags)
	return c
}

// coverageText is one pull request's line: since its baseline pass when
// it has one and was not widened, else of the whole change. A pull request
// the Baseline could not compare with that pass (uncompared) has every file
// counted as changed, so its line says so rather than naming a count.
func coverageText(files []ReviewManifestFile, since int, full, uncompared bool) string {
	c := countCoverage(files)
	head := fmt.Sprintf("%d %s in this pull request", c.files, plural(c.files, "file", "files"))
	var read string
	switch {
	case full:
		head += ", reviewed in full"
		read = readCount(c.files-c.skimmed, c.files)
	case since > 0 && uncompared:
		head += fmt.Sprintf(", not compared with pass %d", since)
		read = readCount(c.files-c.skimmed, c.files)
	case since > 0 && c.changed == 0:
		read = fmt.Sprintf("none changed since pass %d", since)
	case since > 0:
		read = fmt.Sprintf("%d changed since pass %d, %s", c.changed, since, readCount(c.changedRead, c.changed))
	default:
		read = readCount(c.files-c.skimmed, c.files)
	}
	line := head + ": " + read
	if c.skimmed > 0 {
		line += fmt.Sprintf("; %d skimmed", c.skimmed)
		if len(c.tags) > 0 {
			line += " (" + strings.Join(c.tags, ", ") + ")"
		}
	}
	return line + "."
}

// readCount says how many of all were read: "all read" or "n read".
func readCount(read, all int) string {
	if read == all {
		return "all read"
	}
	return fmt.Sprintf("%d read", read)
}
