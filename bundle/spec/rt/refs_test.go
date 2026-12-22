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

func loadRefVectors(t *testing.T) []refVector {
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
	return file.Vectors
}

func TestRefGrammarVectors(t *testing.T) {
	for _, v := range loadRefVectors(t) {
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

// The vectors also fix the path syntax: every reference of a vector splits and joins back.
func TestRefSegsOnVectors(t *testing.T) {
	for _, v := range loadRefVectors(t) {
		for _, ref := range Refs(v.Input) {
			if got := RefPath(RefSegs(ref)); got != ref {
				t.Errorf("%s: RefPath(RefSegs(%q)) = %q", v.ID, ref, got)
			}
		}
	}
}

func TestRefMatchesSkipEscapes(t *testing.T) {
	got := RefMatches("$${a.b} ${a.b} x ${c.e[0].d}")
	want := []RefMatch{{Start: 8, End: 14, Path: "a.b"}, {Start: 17, End: 28, Path: "c.e[0].d"}}
	if !slices.Equal(got, want) {
		t.Errorf("RefMatches = %v, want %v", got, want)
	}
	if RefMatches("plain $ {x}") != nil {
		t.Error("no reference: want nil")
	}
}

func TestRefSegs(t *testing.T) {
	segs := RefSegs("var.x[0][12].y-z")
	want := []RefSeg{{Key: "var"}, {Key: "x"}, {Index: 0, IsIndex: true}, {Index: 12, IsIndex: true}, {Key: "y-z"}}
	if !slices.Equal(segs, want) {
		t.Errorf("RefSegs = %v, want %v", segs, want)
	}
	if got := RefPath(segs); got != "var.x[0][12].y-z" {
		t.Errorf("RefPath = %q", got)
	}
}

// Suggest follows libs/dyn/suggest.go: keys within two edits, nearest first, ties in the given order.
func TestSuggest(t *testing.T) {
	cases := []struct {
		keys []string
		name string
		want []string
	}{
		{[]string{"host", "hosts", "port"}, "hst", []string{"host", "hosts"}},
		{[]string{"hosts", "host"}, "hst", []string{"host", "hosts"}},
		{[]string{"root_path", "state_path", "file_path"}, "stot_path", []string{"root_path", "state_path"}},
		{[]string{"alpha"}, "omega", nil},
	}
	for _, c := range cases {
		if got := Suggest(c.keys, c.name); !slices.Equal(got, c.want) {
			t.Errorf("Suggest(%v, %q) = %v, want %v", c.keys, c.name, got, c.want)
		}
	}
}
