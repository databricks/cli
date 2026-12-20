package rt

import (
	"encoding/json"
	"os"
	"slices"
	"testing"
)

// The vectors are the contract of the reference grammar, shared with libs/dyn/dynvar (ref.go).
type refVector struct {
	ID         string   `json:"id"`
	Input      string   `json:"input"`
	Match      bool     `json:"match"`
	References []string `json:"references"`
	Pure       bool     `json:"pure"`
	Path       string   `json:"path"`
}

func TestRefGrammarVectors(t *testing.T) {
	data, err := os.ReadFile("../../../libs/dyn/dynvar/testdata/reference_vectors.json")
	if err != nil {
		t.Fatal(err)
	}
	var file struct {
		Vectors []refVector `json:"vectors"`
	}
	if err := json.Unmarshal(data, &file); err != nil {
		t.Fatal(err)
	}
	if len(file.Vectors) == 0 {
		t.Fatal("no vectors")
	}
	for _, v := range file.Vectors {
		refs := Refs(v.Input)
		if (len(refs) > 0) != v.Match {
			t.Errorf("%s: match = %v, want %v (refs %q)", v.ID, len(refs) > 0, v.Match, refs)
		}
		if v.References != nil && !slices.Equal(refs, v.References) {
			t.Errorf("%s: references = %q, want %q", v.ID, refs, v.References)
		}
		if IsPure(v.Input) != v.Pure {
			t.Errorf("%s: pure = %v, want %v", v.ID, IsPure(v.Input), v.Pure)
		}
		if v.Pure && len(refs) == 1 && refs[0] != v.Path {
			t.Errorf("%s: path = %q, want %q", v.ID, refs[0], v.Path)
		}
	}
}

func TestResolveOnceEscapesAndLookups(t *testing.T) {
	lookup := func(path string) (Opt[string], bool) {
		switch path {
		case "bundle.name":
			return Some("x"), true
		case "var.empty":
			return Opt[string]{}, true
		}
		return Opt[string]{}, false
	}
	cases := []struct{ in, want string }{
		{"a ${bundle.name} b", "a x b"},
		{"$${bundle.name}", "$${bundle.name}"},
		{"${bundle.name}${bundle.name}", "xx"},
		{"${bundle.other} ${var.empty}", "${bundle.other} ${var.empty}"},
		{"plain", "plain"},
	}
	for _, c := range cases {
		if got := ResolveOnce(c.in, lookup); got != c.want {
			t.Errorf("ResolveOnce(%q) = %q, want %q", c.in, got, c.want)
		}
	}
}

func TestResolveAnyCopiesOnlyChanged(t *testing.T) {
	lookup := func(path string) (Opt[string], bool) { return Some("v"), path == "bundle.name" }
	in := map[string]any{"a": "${bundle.name}", "b": []any{"${bundle.name}", "c"}, "d": "plain"}
	out, changed := ResolveAny(in, lookup)
	if !changed {
		t.Fatal("want changed")
	}
	got := out.(map[string]any)
	if got["a"] != "v" || got["b"].([]any)[0] != "v" || got["b"].([]any)[1] != "c" || got["d"] != "plain" {
		t.Errorf("ResolveAny = %v", got)
	}
	if in["a"] != "${bundle.name}" {
		t.Errorf("input modified: %v", in)
	}
	if _, changed := ResolveAny(map[string]any{"d": "plain"}, lookup); changed {
		t.Error("no reference: want unchanged")
	}
}
