package agyusage

import (
	"context"
	"errors"
	"testing"
	"time"
)

func TestParseFindsBucketsWhereverAgyPutsThem(t *testing.T) {
	t.Parallel()
	answer := `{"tier":"<string>","quota_buckets":[
		{"display_name":"Gemini Pro","remaining_fraction":0.25,"reset_time":"2026-12-07T18:00:00Z"},
		{"model_id":"gemini-flash","remainingFraction":"0.9","resetTime":{"seconds":1765130400}}],
		"model_usage":{"other":{"remaining_fraction":1}}}`
	reading, err := Parse([]byte(answer))
	if err != nil {
		t.Fatal(err)
	}
	if len(reading.Buckets) != 3 {
		t.Fatalf("buckets = %+v", reading.Buckets)
	}
	most, _ := reading.Most()
	if most.Name != "Gemini Pro" || most.UsedPercent != 75 || !most.ResetsAt.Equal(time.Date(2026, 12, 7, 18, 0, 0, 0, time.UTC)) {
		t.Errorf("most = %+v", most)
	}
	if b := reading.Buckets[1]; b.Name != "gemini-flash" || b.UsedPercent != 10 || b.ResetsAt.Unix() != 1765130400 {
		t.Errorf("second = %+v", b)
	}
	if b := reading.Buckets[2]; b.Name != "other" || b.UsedPercent != 0 {
		t.Errorf("a bucket in a map is named by its key: %+v", b)
	}
}

func TestParseRefusesAnAnswerWithoutBuckets(t *testing.T) {
	t.Parallel()
	for _, answer := range []string{`{}`, `not json`, `{"quota_buckets":[]}`} {
		if _, err := Parse([]byte(answer)); !errors.Is(err, ErrUnknownShape) {
			t.Errorf("%s: %v", answer, err)
		}
	}
}

func TestReadTellsANotSignedInAgy(t *testing.T) {
	t.Parallel()
	r := Runner{Run: func(context.Context, string, []string, []string) ([]byte, []byte, error) {
		return nil, []byte("Error: Please sign in to view account usage."), errors.New("exit status 1")
	}}
	if _, err := r.Read(context.Background()); !errors.Is(err, ErrNotSignedIn) {
		t.Errorf("err = %v", err)
	}
	var asked []string
	r = Runner{Command: "/x/agy", Env: []string{"A=1"}, Run: func(_ context.Context, command string, args, env []string) ([]byte, []byte, error) {
		asked = append(append([]string{command}, args...), env...)
		return []byte(`{"b":{"remaining_fraction":0.5}}`), nil, nil
	}}
	if reading, err := r.Read(context.Background()); err != nil || reading.Buckets[0].UsedPercent != 50 {
		t.Errorf("read = %+v %v", reading, err)
	}
	if len(asked) != 4 || asked[0] != "/x/agy" || asked[1] != "usage" || asked[3] != "A=1" {
		t.Errorf("asked = %v", asked)
	}
}

// The shape agy 1.5.25 gave on a signed-in host, every string but the
// windows and times scrubbed.
const observed = `{"command":{"name":"<string>","data":{"description":"<string>","groups":[
	{"name":"<string>","description":"<string>","buckets":[
		{"id":"<a>","name":"<a>","description":"<string>","remaining_fraction":0.6,"reset_time":"2026-12-07T18:00:00Z","window":"5h"},
		{"id":"<b>","name":"<b>","description":"<string>","remaining_fraction":0.8,"reset_time":"2026-12-12T00:00:00Z","window":"weekly"}]},
	{"name":"<string>","description":"<string>","buckets":[
		{"id":"<c>","name":"<c>","remaining_fraction":1,"reset_time":"1970-01-01T00:00:00Z","window":"5h"},
		{"id":"<d>","name":"<d>","remaining_fraction":1,"reset_time":"1970-01-01T00:00:00Z","window":"weekly"}]}]}},
	"conversation_id":"<string>","duration_seconds":3,"num_turns":1,"response":"<string>","status":"<string>",
	"usage":{"input_tokens":1,"output_tokens":1,"thinking_tokens":0,"cache_read_tokens":0,"total_tokens":2}}`

func TestParseReadsTheObservedAnswer(t *testing.T) {
	t.Parallel()
	reading, err := Parse([]byte(observed))
	if err != nil {
		t.Fatal(err)
	}
	five, ok := reading.MostIn(WindowFiveHour)
	if !ok || five.UsedPercent != 40 || !five.ResetsAt.Equal(time.Date(2026, 12, 7, 18, 0, 0, 0, time.UTC)) {
		t.Errorf("5h = %+v", five)
	}
	weekly, ok := reading.MostIn(WindowWeekly)
	if !ok || weekly.UsedPercent != 20 {
		t.Errorf("weekly = %+v", weekly)
	}
	for _, bucket := range reading.Buckets {
		if bucket.UsedPercent == 0 && !bucket.ResetsAt.IsZero() {
			t.Errorf("the epoch is no reset time: %+v", bucket)
		}
	}
}
