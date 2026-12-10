package changeset

import (
	"encoding/json"
	"os"
	"reflect"
	"testing"
)

// The fixtures are written by testdata/gen.mjs with @codemirror/state itself.
type fixture struct {
	Doc             string          `json:"doc"`
	ASpecs          []Change        `json:"aSpecs"`
	A               json.RawMessage `json:"a"`
	ALength         int             `json:"aLength"`
	ANewLength      int             `json:"aNewLength"`
	AEmpty          bool            `json:"aEmpty"`
	Applied         string          `json:"applied"`
	B               json.RawMessage `json:"b"`
	BPrime          json.RawMessage `json:"bPrime"`
	Composed        json.RawMessage `json:"composed"`
	ComposedApplied string          `json:"composedApplied"`
	MapAfter        json.RawMessage `json:"mapAfter"`
	MapBefore       json.RawMessage `json:"mapBefore"`
	BMapAfter       json.RawMessage `json:"bMapAfter"`
	Inverted        json.RawMessage `json:"inverted"`
	MapPos          []struct {
		Pos, Assoc, Result int
	} `json:"mapPos"`
	Ranges [][4]int `json:"ranges"`
}

func loadFixtures(t *testing.T) []fixture {
	t.Helper()
	data, err := os.ReadFile("testdata/fixtures.json")
	if err != nil {
		t.Fatal(err)
	}
	var file struct {
		Cases []fixture `json:"cases"`
	}
	if err := json.Unmarshal(data, &file); err != nil {
		t.Fatal(err)
	}
	if len(file.Cases) < 200 {
		t.Fatalf("only %d fixture cases", len(file.Cases))
	}
	return file.Cases
}

func mustParse(t *testing.T, raw json.RawMessage) ChangeSet {
	t.Helper()
	c, err := FromJSON(raw)
	if err != nil {
		t.Fatalf("FromJSON(%s): %v", raw, err)
	}
	return c
}

// sameJSON compares two JSON values by meaning, not by spelling.
func sameJSON(t *testing.T, what string, got ChangeSet, want json.RawMessage) {
	t.Helper()
	gotRaw, err := json.Marshal(got)
	if err != nil {
		t.Fatalf("%s: marshal: %v", what, err)
	}
	var g, w any
	if err := json.Unmarshal(gotRaw, &g); err != nil {
		t.Fatalf("%s: %v", what, err)
	}
	if err := json.Unmarshal(want, &w); err != nil {
		t.Fatalf("%s: %v", what, err)
	}
	if !reflect.DeepEqual(g, w) {
		t.Errorf("%s:\n got %s\nwant %s", what, gotRaw, want)
	}
}

func TestEveryFixtureMatchesCodeMirror(t *testing.T) {
	t.Parallel()
	for i, f := range loadFixtures(t) {
		a := mustParse(t, f.A)
		b := mustParse(t, f.B)
		bPrime := mustParse(t, f.BPrime)

		sameJSON(t, "a round trip", a, f.A)
		if a.Length() != f.ALength || a.NewLength() != f.ANewLength || a.Empty() != f.AEmpty {
			t.Errorf("case %d: length %d new %d empty %v, want %d %d %v", i,
				a.Length(), a.NewLength(), a.Empty(), f.ALength, f.ANewLength, f.AEmpty)
		}
		if f.ASpecs != nil {
			built, err := Of(f.ASpecs, UTF16Len(f.Doc))
			if err != nil {
				t.Fatalf("case %d: Of: %v", i, err)
			}
			sameJSON(t, "Of", built, f.A)
		}
		applied, err := a.Apply(f.Doc)
		if err != nil || applied != f.Applied {
			t.Errorf("case %d: Apply = %q, %v; want %q", i, applied, err, f.Applied)
		}
		composed, err := a.Compose(bPrime)
		if err != nil {
			t.Fatalf("case %d: Compose: %v", i, err)
		}
		sameJSON(t, "Compose", composed, f.Composed)
		if got, err := composed.Apply(f.Doc); err != nil || got != f.ComposedApplied {
			t.Errorf("case %d: composed Apply = %q, %v; want %q", i, got, err, f.ComposedApplied)
		}
		for _, m := range []struct {
			name   string
			from   ChangeSet
			over   ChangeSet
			before bool
			want   json.RawMessage
		}{
			{"a.Map(b, false)", a, b, false, f.MapAfter},
			{"a.Map(b, true)", a, b, true, f.MapBefore},
			{"b.Map(a, false)", b, a, false, f.BMapAfter},
		} {
			got, err := m.from.Map(m.over, m.before)
			if err != nil {
				t.Fatalf("case %d: %s: %v", i, m.name, err)
			}
			sameJSON(t, m.name, got, m.want)
		}
		inverted, err := a.Invert(f.Doc)
		if err != nil {
			t.Fatalf("case %d: Invert: %v", i, err)
		}
		sameJSON(t, "Invert", inverted, f.Inverted)
		for _, p := range f.MapPos {
			got, err := a.MapPos(p.Pos, p.Assoc)
			if err != nil || got != p.Result {
				t.Errorf("case %d: MapPos(%d, %d) = %d, %v; want %d", i, p.Pos, p.Assoc, got, err, p.Result)
			}
		}
		var ranges [][4]int
		for _, r := range a.ChangedRanges() {
			ranges = append(ranges, [4]int{r.FromA, r.ToA, r.FromB, r.ToB})
		}
		if !reflect.DeepEqual(ranges, f.Ranges) && (len(ranges) != 0 || len(f.Ranges) != 0) {
			t.Errorf("case %d: ChangedRanges = %v, want %v", i, ranges, f.Ranges)
		}
	}
}

// What collab relies on: both orders of two concurrent changes reach one document.
func TestMappedChangesConverge(t *testing.T) {
	t.Parallel()
	for i, f := range loadFixtures(t) {
		a, b := mustParse(t, f.A), mustParse(t, f.B)
		bOverA, _ := b.Map(a, false)
		aOverB, _ := a.Map(b, true)
		left, _ := a.Compose(bOverA)
		right, _ := b.Compose(aOverB)
		l, err1 := left.Apply(f.Doc)
		r, err2 := right.Apply(f.Doc)
		if err1 != nil || err2 != nil || l != r {
			t.Errorf("case %d: %q (%v) != %q (%v)", i, l, err1, r, err2)
		}
	}
}
