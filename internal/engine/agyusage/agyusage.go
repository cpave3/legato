// Package agyusage reads the quota of the Google account Antigravity's CLI
// is signed in with, from `agy usage --json`. It knows nothing of Legato.
//
// agy 1.5.25 answers with groups of buckets (command.data.groups[].buckets[]),
// each with an id, a name, the fraction of it that remains
// (remaining_fraction), when it resets (reset_time, RFC 3339; the epoch for
// a bucket not in use) and its window ("5h", "weekly"), as seen on a
// signed-in host. Parse looks for buckets anywhere, every object with a
// remaining_fraction, so a move of the list does not break it. An answer
// with none is ErrUnknownShape, never a guess. No error carries the
// command's output, which may name the account.
//
// The answer also carries a conversation's fields (conversation_id,
// num_turns, usage), so asking may run a model turn on the account.
package agyusage

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"os/exec"
	"sort"
	"strconv"
	"strings"
	"time"
)

var (
	// ErrNotInstalled: there is no agy to ask.
	ErrNotInstalled = errors.New("agy: not installed")
	// ErrNotSignedIn: agy says it is not signed in.
	ErrNotSignedIn = errors.New("agy: not signed in")
	// ErrUnknownShape: agy answered, but with no quota buckets this
	// package can read.
	ErrUnknownShape = errors.New("agy: the usage answer has no quota buckets")
	// ErrFailed: agy failed for another reason.
	ErrFailed = errors.New("agy: usage failed")
)

// Bucket is one quota of the account.
type Bucket struct {
	// Name says what the bucket limits: a model, or agy's own name for it.
	Name string
	// UsedPercent is how much of it is used, 0 to 100.
	UsedPercent float64
	// ResetsAt is when it resets, zero when agy does not say.
	ResetsAt time.Time
	// Window is the bucket's period as agy names it ("5h", "weekly"), ""
	// when it does not say.
	Window string
}

// The windows agy names.
const (
	WindowFiveHour = "5h"
	WindowWeekly   = "weekly"
)

// Reading is what agy said of the account's quota, the most used bucket
// first.
type Reading struct {
	Buckets []Bucket
}

// MostIn is the most used bucket of a window.
func (r Reading) MostIn(window string) (Bucket, bool) {
	for _, bucket := range r.Buckets {
		if bucket.Window == window {
			return bucket, true
		}
	}
	return Bucket{}, false
}

// Most is the most used bucket: the one that will stop the agent first.
func (r Reading) Most() (Bucket, bool) {
	if len(r.Buckets) == 0 {
		return Bucket{}, false
	}
	return r.Buckets[0], true
}

// Parse reads `agy usage --json`'s answer.
func Parse(data []byte) (Reading, error) {
	var root any
	decoder := json.NewDecoder(bytes.NewReader(data))
	decoder.UseNumber()
	if err := decoder.Decode(&root); err != nil {
		return Reading{}, ErrUnknownShape
	}
	var reading Reading
	walk(root, "", &reading)
	if len(reading.Buckets) == 0 {
		return Reading{}, ErrUnknownShape
	}
	sort.SliceStable(reading.Buckets, func(i, j int) bool {
		return reading.Buckets[i].UsedPercent > reading.Buckets[j].UsedPercent
	})
	return reading, nil
}

// walk finds the buckets under value; key is the map key value sits at,
// which names a bucket kept in a map.
func walk(value any, key string, reading *Reading) {
	switch v := value.(type) {
	case map[string]any:
		if bucket, ok := asBucket(v, key); ok {
			reading.Buckets = append(reading.Buckets, bucket)
			return
		}
		keys := make([]string, 0, len(v))
		for k := range v {
			keys = append(keys, k)
		}
		sort.Strings(keys)
		for _, k := range keys {
			walk(v[k], k, reading)
		}
	case []any:
		for _, item := range v {
			walk(item, key, reading)
		}
	}
}

func asBucket(object map[string]any, key string) (Bucket, bool) {
	raw, ok := object["remaining_fraction"]
	if !ok {
		raw, ok = object["remainingFraction"]
	}
	if !ok {
		return Bucket{}, false
	}
	remaining, ok := number(raw)
	if !ok || math.IsNaN(remaining) {
		return Bucket{}, false
	}
	remaining = math.Max(0, math.Min(1, remaining))
	bucket := Bucket{UsedPercent: math.Round((1-remaining)*1000) / 10}
	if window, _ := object["window"].(string); window != "" {
		bucket.Window = strings.TrimSpace(window)
	}
	for _, field := range []string{"display_name", "displayName", "model_id", "modelId", "name", "bucket", "quota_bucket", "id"} {
		if text, _ := object[field].(string); strings.TrimSpace(text) != "" {
			bucket.Name = strings.TrimSpace(text)
			break
		}
	}
	if bucket.Name == "" {
		bucket.Name = key
	}
	for _, field := range []string{"reset_time", "resetTime", "resets_at"} {
		if at, ok := timeOf(object[field]); ok {
			bucket.ResetsAt = at
			break
		}
	}
	return bucket, true
}

func number(raw any) (float64, bool) {
	switch v := raw.(type) {
	case json.Number:
		f, err := v.Float64()
		return f, err == nil
	case string:
		f, err := strconv.ParseFloat(v, 64)
		return f, err == nil
	}
	return 0, false
}

// timeOf reads a time as agy may write one: RFC 3339, protobuf's
// {seconds, nanos}, or seconds since the epoch.
func timeOf(raw any) (time.Time, bool) {
	switch v := raw.(type) {
	case string:
		// The epoch is agy's word for a bucket with nothing to reset.
		if at, err := time.Parse(time.RFC3339Nano, v); err == nil && at.Unix() > 0 {
			return at.UTC(), true
		}
	case json.Number:
		if seconds, err := v.Int64(); err == nil && seconds > 0 {
			return time.Unix(seconds, 0).UTC(), true
		}
	case map[string]any:
		if seconds, ok := number(v["seconds"]); ok && seconds > 0 {
			return time.Unix(int64(seconds), 0).UTC(), true
		}
	}
	return time.Time{}, false
}

// Runner runs agy.
type Runner struct {
	// Command is the agy executable.
	Command string
	// Env is the environment it runs in; nil inherits this process's.
	Env []string
	// Run, when set, replaces running the command (tests).
	Run func(ctx context.Context, command string, args []string, env []string) (stdout, stderr []byte, err error)
}

// Read asks agy for the account's quota.
func (r Runner) Read(ctx context.Context) (Reading, error) {
	command := r.Command
	if command == "" {
		command = "agy"
	}
	run := r.Run
	if run == nil {
		run = runCommand
	}
	ctx, cancel := context.WithTimeout(ctx, 30*time.Second)
	defer cancel()
	stdout, stderr, err := run(ctx, command, []string{"usage", "--json"}, r.Env)
	if errors.Is(err, exec.ErrNotFound) {
		return Reading{}, ErrNotInstalled
	}
	if err != nil {
		said := strings.ToLower(string(stderr) + string(stdout))
		if strings.Contains(said, "sign in") || strings.Contains(said, "authentication required") || strings.Contains(said, "not signed") {
			return Reading{}, ErrNotSignedIn
		}
		if ctx.Err() != nil {
			return Reading{}, fmt.Errorf("%w: it did not answer in time", ErrFailed)
		}
		return Reading{}, ErrFailed
	}
	return Parse(stdout)
}

func runCommand(ctx context.Context, command string, args []string, env []string) ([]byte, []byte, error) {
	cmd := exec.CommandContext(ctx, command, args...)
	cmd.Env = env
	cmd.WaitDelay = time.Second
	var stdout, stderr bytes.Buffer
	cmd.Stdout, cmd.Stderr = &stdout, &stderr
	err := cmd.Run()
	return stdout.Bytes(), stderr.Bytes(), err
}
