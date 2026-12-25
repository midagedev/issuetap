package store

import (
	"encoding/json"
	"testing"

	"github.com/midagedev/issuetap/internal/fixtures"
	"github.com/midagedev/issuetap/internal/locale"
)

// editmeta offers add and remove on a multi-select, so update takes them: a
// client that sends one option leaves alone what others chose (gadak GDK-2246).
func TestCustomFieldUpdateOps(t *testing.T) {
	const multi, number = "customfield_10060", "customfield_10061"
	st := New(Options{Seed: 1, Locale: locale.EN})
	if err := st.Apply(fixtures.Doc{
		Projects: []fixtures.Project{{Key: "TAP", Name: "Tap"}},
		Issues:   []fixtures.Issue{{Key: "TAP-1", Summary: "x", Project: "TAP"}},
		Fields: []fixtures.Field{
			{ID: multi, Name: "Platforms", Custom: true, Type: "option-array",
				Options: []fixtures.FieldOption{{ID: "1", Value: "mac"}, {ID: "2", Value: "linux"}, {ID: "3", Value: "windows"}}},
			{ID: number, Name: "Points", Custom: true, Type: "number"},
		},
	}); err != nil {
		t.Fatal(err)
	}
	opt := func(id string) map[string]any { return map[string]any{"id": id} }
	put := func(field string, ops ...any) error {
		return st.UpdateIssue("TAP-1", nil, map[string]any{field: ops}, "")
	}
	for _, c := range []struct {
		name  string
		field string
		ops   []any
		want  string // "" = refused, and the value stays
	}{
		{"add to nothing", multi, []any{map[string]any{"add": opt("1")}}, `[{"id":"1"}]`},
		{"add another", multi, []any{map[string]any{"add": opt("2")}}, `[{"id":"1"},{"id":"2"}]`},
		{"add one that is there, by its value", multi, []any{map[string]any{"add": map[string]any{"value": "mac"}}}, `[{"id":"1"},{"id":"2"}]`},
		{"remove and add", multi, []any{map[string]any{"remove": map[string]any{"value": "mac"}}, map[string]any{"add": opt("3")}}, `[{"id":"2"},{"id":"3"}]`},
		{"remove one that is not there", multi, []any{map[string]any{"remove": opt("1")}}, `[{"id":"2"},{"id":"3"}]`},
		{"an unknown option refuses the whole request", multi, []any{map[string]any{"remove": opt("2")}, map[string]any{"add": opt("9")}}, ""},
		{"an unknown operation", multi, []any{map[string]any{"edit": opt("1")}}, ""},
		{"set", multi, []any{map[string]any{"set": []any{opt("1")}}}, `[{"id":"1"}]`},
		{"set a number", number, []any{map[string]any{"set": 3}}, `3`},
		{"a number has no add", number, []any{map[string]any{"add": 4}}, ""},
	} {
		before, _ := json.Marshal(st.Issue("TAP-1").Custom[c.field])
		err := put(c.field, c.ops...)
		got, _ := json.Marshal(st.Issue("TAP-1").Custom[c.field])
		want := c.want
		if want == "" {
			want = string(before)
			if _, ok := AsFieldError(err); !ok {
				t.Errorf("%s: %v, want a refusal that names the field", c.name, err)
			}
		} else if err != nil {
			t.Errorf("%s: %v", c.name, err)
		}
		if string(got) != want {
			t.Errorf("%s: %s, want %s", c.name, got, want)
		}
	}
}
