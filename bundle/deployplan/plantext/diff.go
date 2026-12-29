package plantext

// minMatch is the shortest run of characters that counts as common text. Shorter
// matches are coincidences between unrelated values ("LEGACY" and "ENHANCED"
// share an "E"), and highlighting around them makes the result harder to read
// than coloring both values whole.
const minMatch = 3

// maxMatchArea bounds the quadratic search for common text, so that a large value
// such as a serialized dashboard costs no more than a small one. Above it, only
// the common prefix and suffix are found directly, and what lies between them is
// searched only if it fits.
const maxMatchArea = 512 * 512

// match is a run of n characters at a[i:] that equals the run at b[j:].
type match struct {
	i, j, n int
}

// matchingBlocks returns the runs of at least minMatch characters that a and b
// have in common, in order and without overlaps.
func matchingBlocks(a, b []rune) []match {
	// Small values are searched whole: taking the prefix and the suffix first
	// would claim characters that read better as part of a longer match.
	prefix, suffix := 0, 0
	if len(a)*len(b) > maxMatchArea {
		for prefix < len(a) && prefix < len(b) && a[prefix] == b[prefix] {
			prefix++
		}
		for suffix < len(a)-prefix && suffix < len(b)-prefix && a[len(a)-1-suffix] == b[len(b)-1-suffix] {
			suffix++
		}
	}

	var blocks []match
	if prefix > 0 {
		blocks = append(blocks, match{0, 0, prefix})
	}
	blocks = appendMatches(blocks, a, b, prefix, len(a)-suffix, prefix, len(b)-suffix, minMatch)
	if suffix > 0 {
		blocks = append(blocks, match{len(a) - suffix, len(b) - suffix, suffix})
	}

	result := blocks[:0]
	for _, m := range blocks {
		if m.n >= minMatch {
			result = append(result, m)
		}
	}
	return withEnds(result, a, b)
}

// withEnds adds the text that two values with a run in common also share at
// their start and at their end, however short: the closing bracket of two lists
// is the same text in the same place, not a coincidence.
func withEnds(blocks []match, a, b []rune) []match {
	if len(blocks) == 0 {
		return blocks
	}
	first, last := blocks[0], blocks[len(blocks)-1]
	prefix := 0
	for prefix < first.i && prefix < first.j && a[prefix] == b[prefix] {
		prefix++
	}
	ai, bj := last.i+last.n, last.j+last.n
	suffix := 0
	for suffix < len(a)-ai && suffix < len(b)-bj && a[len(a)-1-suffix] == b[len(b)-1-suffix] {
		suffix++
	}
	if prefix > 0 {
		blocks = append([]match{{0, 0, prefix}}, blocks...)
	}
	if suffix > 0 {
		blocks = append(blocks, match{len(a) - suffix, len(b) - suffix, suffix})
	}
	return blocks
}

// appendMatches appends the common runs of at least minRun elements of
// a[alo:ahi] and b[blo:bhi]: the longest one, then recursively those on its left
// and on its right. This is the method of Python's difflib, which favors long
// runs over the largest number of matched elements and so gives a result that
// reads well. The elements are characters, or the items of two lists.
func appendMatches[T comparable](blocks []match, a, b []T, alo, ahi, blo, bhi, minRun int) []match {
	if ahi-alo < minRun || bhi-blo < minRun || (ahi-alo)*(bhi-blo) > maxMatchArea {
		return blocks
	}
	m := longestMatch(a, b, alo, ahi, blo, bhi)
	if m.n < minRun {
		return blocks
	}
	blocks = appendMatches(blocks, a, b, alo, m.i, blo, m.j, minRun)
	blocks = append(blocks, m)
	return appendMatches(blocks, a, b, m.i+m.n, ahi, m.j+m.n, bhi, minRun)
}

// longestMatch returns the longest common run of a[alo:ahi] and b[blo:bhi]; of
// several, the one that starts earliest in a, then earliest in b.
func longestMatch[T comparable](a, b []T, alo, ahi, blo, bhi int) match {
	var best match
	// runs[j+1] is the length of the common run that ends at a[i] and b[j].
	runs := make([]int, bhi-blo+1)
	for i := alo; i < ahi; i++ {
		// Backwards, so that runs[j] still holds the value for a[i-1].
		for j := bhi - 1; j >= blo; j-- {
			if a[i] != b[j] {
				runs[j-blo+1] = 0
				continue
			}
			n := runs[j-blo] + 1
			runs[j-blo+1] = n
			start := match{i - n + 1, j - n + 1, n}
			if n > best.n || (n == best.n && (start.i < best.i || (start.i == best.i && start.j < best.j))) {
				best = start
			}
		}
	}
	return best
}

// similar reports whether the blocks cover enough of the shorter value to show
// the two values as an edit of one another. Otherwise they are shown as one
// value replaced by another.
func similar(blocks []match, a, b []rune) bool {
	common := 0
	for _, m := range blocks {
		common += m.n
	}
	return common >= minMatch && common*2 >= min(len(a), len(b))
}
