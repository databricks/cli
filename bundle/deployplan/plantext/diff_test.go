package plantext

import (
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
)

// markChanged returns a and b with the parts outside the blocks in brackets.
func markChanged(a, b []rune, blocks []match) (string, string) {
	var outA, outB strings.Builder
	i, j := 0, 0
	for _, m := range append(blocks, match{len(a), len(b), 0}) {
		if m.i > i {
			outA.WriteString("[" + string(a[i:m.i]) + "]")
		}
		if m.j > j {
			outB.WriteString("[" + string(b[j:m.j]) + "]")
		}
		outA.WriteString(string(a[m.i : m.i+m.n]))
		outB.WriteString(string(b[m.j : m.j+m.n]))
		i, j = m.i+m.n, m.j+m.n
	}
	return outA.String(), outB.String()
}

func TestMatchingBlocks(t *testing.T) {
	cases := []struct {
		name        string
		a           string
		b           string
		wantA       string
		wantB       string
		wantSimilar bool
	}{
		{
			name:        "identical",
			a:           "same text",
			b:           "same text",
			wantA:       "same text",
			wantB:       "same text",
			wantSimilar: true,
		},
		{
			name:  "both empty",
			a:     "",
			b:     "",
			wantA: "",
			wantB: "",
		},
		{
			name:  "one empty",
			a:     "",
			b:     "text",
			wantA: "",
			wantB: "[text]",
		},
		{
			name:        "common prefix",
			a:           "dbfs:/storage",
			b:           "dbfs:/storage_v2",
			wantA:       "dbfs:/storage",
			wantB:       "dbfs:/storage[_v2]",
			wantSimilar: true,
		},
		{
			name:        "common suffix",
			a:           "dev_catalog",
			b:           "prod_catalog",
			wantA:       "[dev]_catalog",
			wantB:       "[prod]_catalog",
			wantSimilar: true,
		},
		{
			name:        "change in the middle",
			a:           "pandas==2.1.0",
			b:           "pandas==2.2.0",
			wantA:       "pandas==2.[1].0",
			wantB:       "pandas==2.[2].0",
			wantSimilar: true,
		},
		{
			name:        "removed at the start and added at the end",
			a:           "ABCDE",
			b:           "BCDEF",
			wantA:       "[A]BCDE",
			wantB:       "BCDE[F]",
			wantSimilar: true,
		},
		{
			name:        "several changes",
			a:           "Nightly ETL for sales data",
			b:           "Hourly ETL for sales and returns data",
			wantA:       "[Night]ly ETL for sales data",
			wantB:       "[Hour]ly ETL for sales [and returns ]data",
			wantSimilar: true,
		},
		{
			name:        "text moved to the other end matches once",
			a:           "alpha-beta",
			b:           "beta-alpha",
			wantA:       "alpha[-beta]",
			wantB:       "[beta-]alpha",
			wantSimilar: true,
		},
		{
			name:  "a short match between unrelated values is not common text",
			a:     "LEGACY",
			b:     "ENHANCED",
			wantA: "[LEGACY]",
			wantB: "[ENHANCED]",
		},
		{
			name:  "a common prefix shorter than the minimum is not common text",
			a:     "4g",
			b:     "8g",
			wantA: "[4g]",
			wantB: "[8g]",
		},
		{
			name:  "two short matches do not add up",
			a:     "ab-cd",
			b:     "ab+cd",
			wantA: "[ab-cd]",
			wantB: "[ab+cd]",
		},
		{
			name:  "a match that covers less than half of the shorter value",
			a:     "the quick brown fox",
			b:     "a slow green turtle and the fox",
			wantA: "the [quick brown ]fox",
			wantB: "[a slow green turtle and ]the fox",
		},
		{
			name:        "the same character repeated",
			a:           "aaa",
			b:           "aaaaa",
			wantA:       "aaa",
			wantB:       "aaa[aa]",
			wantSimilar: true,
		},
		{
			name:        "a repeated run matches once",
			a:           "abcabc",
			b:           "abcabcabc",
			wantA:       "abcabc",
			wantB:       "abcabc[abc]",
			wantSimilar: true,
		},
		{
			name:        "characters outside ASCII are one character each",
			a:           "données brutes",
			b:           "données nettes",
			wantA:       "données [bru]tes",
			wantB:       "données [net]tes",
			wantSimilar: true,
		},
		{
			name:        "of two matches of the same length the first one wins",
			a:           "xyz-xyz",
			b:           "xyz",
			wantA:       "xyz[-xyz]",
			wantB:       "xyz",
			wantSimilar: true,
		},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			a, b := []rune(c.a), []rune(c.b)
			blocks := matchingBlocks(a, b)
			gotA, gotB := markChanged(a, b, blocks)
			assert.Equal(t, c.wantA, gotA)
			assert.Equal(t, c.wantB, gotB)
			assert.Equal(t, c.wantSimilar, similar(blocks, a, b))
		})
	}
}

// Past maxMatchArea the middle is not searched, so the cost stays bounded for a
// value such as a serialized dashboard. The common prefix and suffix still count.
func TestMatchingBlocksLargeValues(t *testing.T) {
	common := strings.Repeat("shared ", 200)
	a := []rune("start " + strings.Repeat("a", 600) + common + strings.Repeat("b", 600) + " end")
	b := []rune("start " + strings.Repeat("c", 600) + common + strings.Repeat("d", 600) + " end")

	blocks := matchingBlocks(a, b)

	assert.Equal(t, []match{{0, 0, 6}, {len(a) - 4, len(b) - 4, 4}}, blocks)
}

func TestLongestMatch(t *testing.T) {
	a, b := []rune("xxabcdxx"), []rune("yyabcdyyabcd")

	assert.Equal(t, match{2, 2, 4}, longestMatch(a, b, 0, len(a), 0, len(b)))
	// Only the given ranges are searched.
	assert.Equal(t, match{2, 8, 4}, longestMatch(a, b, 0, len(a), 3, len(b)))
	assert.Equal(t, match{3, 3, 3}, longestMatch(a, b, 3, len(a), 3, len(b)))
	assert.Equal(t, match{}, longestMatch(a, b, 0, 2, 0, 2))
}
