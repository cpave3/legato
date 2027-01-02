package workflow_test

import (
	"strings"
	"testing"

	"github.com/cpave3/legato/internal/engine/workflow"
	"gopkg.in/yaml.v3"
)

const parallelReviews = `schema_version: 2
name: reviews
title: Reviews
steps:
  - id: each
    loop: {over: [a, b], concurrency: 2}
    steps:
      - id: ask
        type: agent.run
        with: {scratch: true, prompt: "Review ${{ loop.item }}"}
`

func TestConcurrentOverValidation(t *testing.T) {
	t.Parallel()
	for _, bad := range []string{"null", "-1", "0", "1.5", "true", `"2"`, "[2]"} {
		source := strings.Replace(parallelReviews, "concurrency: 2", "concurrency: "+bad, 1)
		if _, err := workflow.Parse("bad", []byte(source)); err == nil || !strings.Contains(err.Error(), "concurrency") {
			t.Errorf("concurrency %s: %v", bad, err)
		}
	}
	for _, test := range [][2]string{
		{"over: [a, b]", "repeat: true"},
		{"over: [a, b]", "next: {type: tickets.list}, key: x"},
		{"concurrency: 2", "concurrency: 2, until: {field: loop.index, equals: 1}"},
		{"loop.item", "loop.previous.status"},
		{"loop.item", "loop.results"},
		{"scratch: true", "scratch: false"},
		{"scratch: true", "scratch: true, keep: true"},
		{"scratch: true", "scratch: true, slot: main"},
		{"scratch: true", "scratch: true, task: card"},
		{"scratch: true", "scratch: true, clone: 3"},
		{"scratch: true", "scratch: true, working_dir: /repo"},
		{"type: agent.run", "type: agent.message"},
		{"type: agent.run", "type: agent.run\n        start: manual"},
	} {
		source := strings.Replace(parallelReviews, test[0], test[1], 1)
		if _, err := workflow.Parse("bad", []byte(source)); err == nil {
			t.Errorf("allowed %s", test[1])
		}
	}
}

func TestConcurrentOverRoundTrip(t *testing.T) {
	t.Parallel()
	for _, width := range []string{"1", "2"} {
		source := strings.Replace(parallelReviews, "concurrency: 2", "concurrency: "+width, 1)
		if width == "1" {
			source = strings.Replace(source, "loop.item", "loop.previous.status ?? 'first'", 1)
		}
		d, err := workflow.Parse("reviews", []byte(source))
		if err != nil {
			t.Fatal(err)
		}
		encoded, err := yaml.Marshal(d)
		if err != nil {
			t.Fatal(err)
		}
		again, diags := workflow.Check("reviews", encoded)
		if again == nil || again.Steps[0].Loop.Width() != d.Steps[0].Loop.Width() || !strings.Contains(string(encoded), "concurrency: "+width) {
			t.Fatalf("round trip: %s %v", encoded, diags)
		}
	}
}
