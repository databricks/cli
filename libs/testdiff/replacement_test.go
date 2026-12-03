package testdiff

import (
	"regexp"
	"testing"

	"github.com/stretchr/testify/assert"
)

func TestReplacement_Literal(t *testing.T) {
	var repls ReplacementsContext

	repls.Set(`foobar`, `[replacement]`)
	assert.Equal(t, `[replacement]`, repls.Replace(`foobar`))
}

func TestReplacement_NumericLiteralIsWordBounded(t *testing.T) {
	tests := []struct {
		name, literal, input, want string
	}{
		{"path segment", "21", "deployments/21", "deployments/[ID]"},
		{"quoted", "21", `"21"`, `"[ID]"`},
		{"inside a uuid", "21", "842521b7-a159-4c21-849b-24f82c5ce190", "[UUID]"},
		{"inside a longer number", "21", "3210 1213", "3210 1213"},
		{"next to a word character", "21", "job_21 v21", "job_21 v21"},
		{"timestamp field still matches", "21", "10:21:05", "10:[ID]:05"},
		{"non-numeric literal matches anywhere", "ab", "cabd", "c[ID]d"},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			var repls ReplacementsContext
			repls.SetWithOrder(tc.literal, "[ID]", -100)
			PrepareReplacementsUUID(t, &repls)
			assert.Equal(t, tc.want, repls.Replace(tc.input))
		})
	}
}

func TestReplacement_Encoded(t *testing.T) {
	var repls ReplacementsContext

	repls.Set(`foo"bar`, `[replacement]`)
	assert.Equal(t, `"[replacement]"`, repls.Replace(`"foo\"bar"`))
}

func TestReplacement_UUID(t *testing.T) {
	var repls ReplacementsContext

	PrepareReplacementsUUID(t, &repls)

	// A lone UUID stays unsuffixed.
	assert.Equal(t, "[UUID]", repls.Replace("123e4567-e89b-12d3-a456-426614174000"))
}

func TestReplacement_UUIDUnique(t *testing.T) {
	var repls ReplacementsContext

	PrepareReplacementsUUID(t, &repls)

	input := "a: 123e4567-e89b-12d3-a456-426614174000\n" +
		"b: 00000000-0000-0000-0000-000000000001\n" +
		"a again: 123e4567-e89b-12d3-a456-426614174000"
	expected := "a: [UUID][0]\n" +
		"b: [UUID][1]\n" +
		"a again: [UUID][0]"
	assert.Equal(t, expected, repls.Replace(input))
}

func TestReplacement_Distinct(t *testing.T) {
	rc := ReplacementsContext{Repls: []Replacement{
		{Old: regexp.MustCompile(`\d+`), New: "[NUMBER]", Distinct: true},
	}}

	got := rc.Replace("25\n35\n25")
	assert.Equal(t, "[NUMBER][0]\n[NUMBER][1]\n[NUMBER][0]", got)
}

func TestReplacement_DistinctSingleMatch(t *testing.T) {
	rc := ReplacementsContext{Repls: []Replacement{
		{Old: regexp.MustCompile(`\d+`), New: "[NUMBER]", Distinct: true},
	}}

	got := rc.Replace("25")
	assert.Equal(t, "[NUMBER]", got)
}

func TestReplacement_DistinctSingleValueRepeated(t *testing.T) {
	rc := ReplacementsContext{Repls: []Replacement{
		{Old: regexp.MustCompile(`\d+`), New: "[NUMBER]", Distinct: true},
	}}

	// A single distinct value, even repeated, stays unsuffixed: numbering only
	// adds signal when there is more than one distinct value to tell apart.
	got := rc.Replace("25\n25")
	assert.Equal(t, "[NUMBER]\n[NUMBER]", got)
}

func TestReplaceAppliesInOrder(t *testing.T) {
	input := "A"

	rc := ReplacementsContext{Repls: []Replacement{
		{Old: regexp.MustCompile("B"), New: "C", Order: 2},
		{Old: regexp.MustCompile("A"), New: "B", Order: 1},
	}}

	got := rc.Replace(input)
	assert.Equal(t, "C", got)
}

func TestReplacement_WholeWord(t *testing.T) {
	tests := []struct {
		name  string
		value string
		input string
		want  string
	}{
		{
			name:  "standalone",
			value: "339",
			input: "job 339 done",
			want:  "job [ID] done",
		},
		{
			name:  "inside hex string is not replaced",
			value: "339",
			input: "commit 33939489e027",
			want:  "commit 33939489e027",
		},
		{
			name:  "value with a letter inside a hex string is not replaced",
			value: "3a9",
			input: "commit 3a939489e027",
			want:  "commit 3a939489e027",
		},
		{
			name:  "inside a longer number is not replaced",
			value: "339",
			input: "id 3390",
			want:  "id 3390",
		},
		{
			name:  "whole text",
			value: "339",
			input: "339",
			want:  "[ID]",
		},
		{
			name:  "underscore is a separator",
			value: "339",
			input: "job_339",
			want:  "job_[ID]",
		},
		{
			name:  "dash is a separator",
			value: "339",
			input: "deploy-339",
			want:  "deploy-[ID]",
		},
		{
			name:  "slash is a separator",
			value: "339",
			input: "/339/x",
			want:  "/[ID]/x",
		},
		{
			name:  "adjacent matches separated by one character",
			value: "339",
			input: "339,339",
			want:  "[ID],[ID]",
		},
		{
			name:  "value ending with non-alnum has no check on that side",
			value: "/tmp/x/",
			input: "/tmp/x/abc /tmp/x/",
			want:  "[ID]abc [ID]",
		},
		{
			name:  "value starting with non-alnum has no check on that side",
			value: "-ab",
			input: "x-ab",
			want:  "x[ID]",
		},
		{
			name:  "rejected match does not hide a later one",
			value: "a.a",
			input: "ba.a.a",
			want:  "ba.[ID]",
		},
		{
			name:  "non-ASCII letter is a separator",
			value: "339",
			input: "é339",
			want:  "é[ID]",
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			var repls ReplacementsContext
			repls.SetWholeWordWithOrder(tt.value, "[ID]", 0)
			assert.Equal(t, tt.want, repls.Replace(tt.input))
		})
	}
}

func TestReplacement_WholeWordJSON(t *testing.T) {
	var repls ReplacementsContext

	repls.SetWholeWordWithOrder(`a"1`, "[V]", 0)
	// The JSON-encoded form of the value, a\"1, is matched inside JSON output.
	assert.Equal(t, `"[V]"`, repls.Replace(`"a\"1"`))
	assert.Equal(t, `"xa\"1"`, repls.Replace(`"xa\"1"`))
}

func TestReplacement_PlainLiteralUnchanged(t *testing.T) {
	// Values from the harness (Set) that are not all digits keep matching inside longer strings,
	// e.g. paths and versions.
	var repls ReplacementsContext

	repls.Set("ab1", "[ID]")
	assert.Equal(t, "x[ID]y", repls.Replace("xab1y"))
}
