package plugins

import (
	"encoding/json"
	"errors"
	"slices"
	"strings"
	"testing"

	"gopkg.in/yaml.v3"
)

// schemaOf reads a schema as a manifest writes it, in YAML, and checks it.
func schemaOf(t *testing.T, text string, files bool) (*Schema, error) {
	t.Helper()
	var s Schema
	decoder := yaml.NewDecoder(strings.NewReader(text))
	decoder.KnownFields(true)
	if err := decoder.Decode(&s); err != nil {
		return nil, err
	}
	return &s, s.check(files)
}

const evidenceSchema = `type: object
properties:
  title: {type: string, maxLength: 80}
  count: {type: integer, minimum: 1, maximum: 5}
  ratio: {type: number}
  done: {type: boolean}
  level: {type: string, enum: [low, high]}
  log: {type: string, maxLength: 5, x-legato-truncate: true}
  shot: {type: string, x-legato-file: true}
  items:
    type: array
    minItems: 1
    maxItems: 3
    items:
      oneOf:
        - type: object
          properties:
            kind: {const: note}
            text: {type: string, minLength: 1}
          required: [kind, text]
        - type: object
          properties:
            kind: {const: image}
            file: {type: string, x-legato-file: true}
          required: [kind, file]
required: [title, items]
`

func decode(t *testing.T, text string) any {
	t.Helper()
	value, err := DecodeInput(json.RawMessage(text))
	if err != nil {
		t.Fatal(err)
	}
	return value
}

func TestASchemaChecksInput(t *testing.T) {
	t.Parallel()
	s, err := schemaOf(t, evidenceSchema, true)
	if err != nil {
		t.Fatal(err)
	}
	var files []string
	out, err := s.Check(decode(t, `{"title":"t","count":2,"ratio":0.5,"done":true,"level":"low","log":"0123456789","shot":"a.png",
		"items":[{"kind":"note","text":"x"},{"kind":"image","file":"b.png"}]}`), func(path, value string, _ FileRule) (any, error) {
		files = append(files, path+"="+value)
		return "id-" + value, nil
	})
	if err != nil {
		t.Fatal(err)
	}
	if !slices.Equal(files, []string{"/items/1/file=b.png", "/shot=a.png"}) {
		t.Errorf("files %v", files)
	}
	got, _ := json.Marshal(out.Value)
	for _, want := range []string{`"shot":"id-a.png"`, `"file":"id-b.png"`, `"log":"01234"`, `"count":2`} {
		if !strings.Contains(string(got), want) {
			t.Errorf("no %s in %s", want, got)
		}
	}
	if !slices.Equal(out.Truncated, []string{"/log"}) {
		t.Errorf("truncated %v", out.Truncated)
	}
}

func TestASchemaRefusesInputThatDoesNotFit(t *testing.T) {
	t.Parallel()
	s, err := schemaOf(t, evidenceSchema, true)
	if err != nil {
		t.Fatal(err)
	}
	keep := KeepFileNames
	for _, tc := range []struct{ input, want string }{
		{`{"items":[{"kind":"note","text":"x"}]}`, "title is required"},
		{`{"title":"t","items":[]}`, "/items: needs at least 1 item"},
		{`{"title":"t","items":[{"kind":"note","text":"x"}],"extra":1}`, "no property extra"},
		{`{"title":"t","items":[{"kind":"note","text":"x"}],"count":2.5}`, "/count: must be an integer"},
		{`{"title":"t","items":[{"kind":"note","text":"x"}],"count":9}`, "/count: at most 5"},
		{`{"title":"t","items":[{"kind":"note","text":"x"}],"level":"mid"}`, "/level: must be one of"},
		{`{"title":"t","items":[{"kind":"image"}]}`, "/items/0 (kind image): file is required"},
		{`{"title":"t","items":[{"kind":"video"}]}`, "/items/0: fits none of its 2 forms"},
		{`{"title":"t","items":[{"kind":"note","text":""}]}`, "/items/0 (kind note): /items/0/text: at least 1 character"},
		{`{"title":` + `"` + strings.Repeat("x", 81) + `","items":[{"kind":"note","text":"x"}]}`, "/title: at most 80 characters"},
		{`[]`, "must be an object"},
	} {
		if _, err := s.Check(decode(t, tc.input), keep); !errors.Is(err, ErrBadInput) || !strings.Contains(err.Error(), tc.want) {
			t.Errorf("%.50s: %v, want %q", tc.input, err, tc.want)
		}
	}
}

func TestASchemaIsCheckedWhenItLoads(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct{ name, schema, want string }{
		{"not an object", "type: string", "the top must be type: object"},
		{"unknown type", "type: object\nproperties: {a: {type: date}}", "type \"date\""},
		{"unknown keyword", "type: object\nproperties: {a: {type: string, pattern: x}}", "pattern"},
		{"array without items", "type: object\nproperties: {a: {type: array}}", "an array needs items"},
		{"required not a property", "type: object\nproperties: {a: {type: string}}\nrequired: [b]", "required names b"},
		{"open object", "type: object\nadditionalProperties: true", "additionalProperties"},
		{"file not a string", "type: object\nproperties: {a: {type: integer, x-legato-file: true}}", "x-legato-file is for a string"},
		{"truncate without a length", "type: object\nproperties: {a: {type: string, x-legato-truncate: true}}", "needs maxLength"},
		{"enum of another type", "type: object\nproperties: {a: {type: string, enum: [1]}}", "enum"},
		{"oneOf with a type", "type: object\nproperties: {a: {type: string, oneOf: [{type: string}]}}", "oneOf"},
		{"bad property name", "type: object\nproperties: {a-b: {type: string}}", "property name"},
		{"length on a number", "type: object\nproperties: {a: {type: number, maxLength: 3}}", "maxLength"},
	} {
		if _, err := schemaOf(t, tc.schema, true); err == nil || !strings.Contains(err.Error(), tc.want) {
			t.Errorf("%s: %v, want %q", tc.name, err, tc.want)
		}
	}
	if _, err := schemaOf(t, "type: object\nproperties: {a: {type: string, x-legato-file: true}}", false); err == nil || !strings.Contains(err.Error(), "only a store tool") {
		t.Errorf("a file in an action tool: %v", err)
	}
	deep := "type: object\nproperties:\n"
	indent := "  "
	for range 10 {
		deep += indent + "a:\n" + indent + "  type: object\n" + indent + "  properties:\n"
		indent += "    "
	}
	deep += indent + "b: {type: string}\n"
	if _, err := schemaOf(t, deep, true); err == nil || !strings.Contains(err.Error(), "deeper") {
		t.Errorf("a deep schema: %v", err)
	}
}

func TestASchemaIsWrittenAsJSONSchema(t *testing.T) {
	t.Parallel()
	s, err := schemaOf(t, evidenceSchema, true)
	if err != nil {
		t.Fatal(err)
	}
	raw, err := json.Marshal(s)
	if err != nil {
		t.Fatal(err)
	}
	var back map[string]any
	if err := json.Unmarshal(raw, &back); err != nil {
		t.Fatal(err)
	}
	if back["additionalProperties"] != false || back["type"] != "object" {
		t.Errorf("top %s", raw)
	}
	shot := back["properties"].(map[string]any)["shot"].(map[string]any)
	if shot["x-legato-file"] != true || !strings.Contains(shot["description"].(string), "work tree") {
		t.Errorf("a file property %v", shot)
	}
}

func TestAFilePropertyNamesWhatItTakes(t *testing.T) {
	t.Parallel()
	s, err := schemaOf(t, `type: object
properties:
  any: {type: string, x-legato-file: true}
  video: {type: string, x-legato-file: {accept: [video/mp4, video/webm], max_bytes: 536870912}}
  still: {type: string, x-legato-file: {accept: ["image/*"]}}
`, true)
	if err != nil {
		t.Fatal(err)
	}
	rules := map[string]FileRule{}
	if _, err := s.Check(decode(t, `{"any":"a.bin","video":"v.mp4","still":"s.png"}`), func(path, value string, rule FileRule) (any, error) {
		rules[path] = rule
		return value, nil
	}); err != nil {
		t.Fatal(err)
	}
	// x-legato-file: true is what it always was: any type, 10 MiB.
	if r := rules["/any"]; len(r.Accept) != 0 || r.Limit() != 10<<20 || !r.Accepts("application/octet-stream") {
		t.Errorf("true: %+v", r)
	}
	video := rules["/video"]
	if video.Limit() != 512<<20 || !video.Accepts("video/mp4") || !video.Accepts("video/webm") || video.Accepts("image/png") || video.Accepts("text/plain; charset=utf-8") {
		t.Errorf("video: %+v", video)
	}
	still := rules["/still"]
	if still.Limit() != DefaultFileBytes || !still.Accepts("image/png") || !still.Accepts("image/jpeg") || still.Accepts("video/mp4") {
		t.Errorf("image/*: %+v", still)
	}
	if got := s.LargestFile(); got != 512<<20 {
		t.Errorf("largest file %d", got)
	}
	raw, _ := json.Marshal(s)
	if !strings.Contains(string(raw), `"x-legato-file":true`) || !strings.Contains(string(raw), "Takes video/mp4, video/webm, at most 512 MiB.") {
		t.Errorf("as JSON Schema: %s", raw)
	}
}

func TestAFileRuleIsCheckedWhenItLoads(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct{ name, rule, want string }{
		{"over the ceiling", "{max_bytes: 536870913}", "at most 536870912"},
		{"negative", "{max_bytes: -1}", "never below 0"},
		{"not a media type", "{accept: [mp4]}", `"mp4" is not a media type`},
		{"any type at all", `{accept: ["*/*"]}`, "is not a media type"},
		{"parameters", `{accept: ["text/plain; charset=utf-8"]}`, "is not a media type"},
		{"unknown key", "{accept: [video/mp4], size: 3}", "field size not found"},
		{"false", "false", "x-legato-file is true, or a mapping"},
	} {
		if _, err := schemaOf(t, "type: object\nproperties: {a: {type: string, x-legato-file: "+tc.rule+"}}", true); err == nil || !strings.Contains(err.Error(), tc.want) {
			t.Errorf("%s: %v, want %q", tc.name, err, tc.want)
		}
	}
}
