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

func TestReplaceParts_NumbersDistinctValuesAcrossParts(t *testing.T) {
	rc := ReplacementsContext{Repls: []Replacement{
		{Old: regexp.MustCompile(`\d+`), New: "[NUMBER]", Distinct: true},
	}}

	// The same value gets the same suffix in every part, as it would in one text.
	got := rc.ReplaceParts([]string{"25 and ", "35", " 25"})
	assert.Equal(t, []string{"[NUMBER][0] and ", "[NUMBER][1]", " [NUMBER][0]"}, got)
}

func TestReplaceParts_DoesNotMatchAcrossParts(t *testing.T) {
	rc := ReplacementsContext{Repls: []Replacement{
		{Old: regexp.MustCompile(`ab`), New: "X"},
	}}

	// A match is found within one part only, so "a" at the end of one part and "b"
	// at the start of the next are not a match.
	assert.Equal(t, []string{"a", "b"}, rc.ReplaceParts([]string{"a", "b"}))
	assert.Equal(t, []string{"X", "X"}, rc.ReplaceParts([]string{"ab", "ab"}))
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

func TestStream_NumbersDistinctValuesAcrossPieces(t *testing.T) {
	rc := ReplacementsContext{Repls: []Replacement{
		{Old: regexp.MustCompile(`\d+`), New: "[NUMBER]", Distinct: true},
	}}

	// Each piece is one run of the screen. The numbers follow the order the values
	// first appear in, across pieces, as they would in one text.
	s := rc.NewStream()
	assert.Equal(t, "[NUMBER][0] and ", s.Replace("25 and "))
	assert.Equal(t, "[NUMBER][1]", s.Replace("35"))
	assert.Equal(t, " [NUMBER][0]", s.Replace(" 25"))
}

func TestStream_IndexesALoneValue(t *testing.T) {
	rc := ReplacementsContext{Repls: []Replacement{
		{Old: regexp.MustCompile(`\d+`), New: "[NUMBER]", Distinct: true},
	}}

	// A piece cannot be renumbered once it is written, so a lone value is indexed
	// as soon as it is seen. ReplaceParts over the whole output leaves it bare.
	s := rc.NewStream()
	assert.Equal(t, "[NUMBER][0]", s.Replace("25"))
	assert.Equal(t, "[NUMBER][1]", s.Replace("35"))
	assert.Equal(t, "[NUMBER]", rc.Replace("25"))
}

func TestStream_AppliesReplacementsInOrder(t *testing.T) {
	// The rules are listed in the reverse of their Order. The one with the lower
	// Order must apply first, so "dog" becomes "cat" and then "[C]".
	rc := ReplacementsContext{Repls: []Replacement{
		{Old: regexp.MustCompile(`cat`), New: "[C]", Order: 0},
		{Old: regexp.MustCompile(`dog`), New: "cat", Order: -1},
	}}

	assert.Equal(t, "[C] and [C]", rc.NewStream().Replace("dog and cat"))
}

// A numbered expansion reads its submatches in the text around the match. Here
// \B fails at the start of "foo" alone, so matching the matched text again would
// drop the $1 capture; the expansion must see the match in place.
func TestReplacement_DistinctExpandsCapturesInContext(t *testing.T) {
	repls := ReplacementsContext{Repls: []Replacement{
		{Old: regexp.MustCompile(`\B(f)(o+)`), New: "[$1]", Distinct: true},
	}}

	assert.Equal(t, "x[f][0] x[f][1]", repls.Replace("xfoo xfo"))
}
