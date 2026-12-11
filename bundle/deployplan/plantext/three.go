package plantext

// diffThree renders the old, the new and the remote value of a field whose
// config and remote value both differ from the last deploy, in different
// ways. The new value is what deploy sets, so both other values are compared
// with it: the old one shows what the config changes, the remote one what
// deploy overwrites in the workspace. Text that all three share is cut at the
// same places in each, so that they line up piece by piece. It reports false
// when the values are not similar enough to show as edits of one another.
func diffThree(before, after, remote value) (beforeSpans, afterSpans, remoteSpans line, ok bool) {
	a, quotedA, okA := comparable(before)
	b, quotedB, okB := comparable(after)
	c, quotedC, okC := comparable(remote)
	if !okA || !okB || !okC || quotedA != quotedB || quotedB != quotedC {
		return nil, nil, nil, false
	}
	quoted := quotedB
	blocksA, blocksC := matchingBlocks(a, b), matchingBlocks(c, b)
	if !similar(blocksA, a, b) || !similar(blocksC, c, b) {
		return nil, nil, nil, false
	}

	// For each position of the new value: whether the old and the remote value
	// have it, and the runs of text that all three share. A run ends at every
	// block boundary of either, so that it maps into one block of each.
	inA, inC := covered(blocksA, len(b)), covered(blocksC, len(b))
	boundary := make([]bool, len(b)+1)
	for _, blocks := range [][]match{blocksA, blocksC} {
		for _, m := range blocks {
			boundary[m.j], boundary[m.j+m.n] = true, true
		}
	}
	elide := max(len(a), len(b), len(c)) > elideOver
	var runs []sharedRun
	p := 0
	for p < len(b) {
		if !inA[p] || !inC[p] {
			p++
			continue
		}
		start := p
		for p++; p < len(b) && inA[p] && inC[p] && !boundary[p]; p++ {
		}
		atStart := start == 0 && mapPosition(blocksA, start) == 0 && mapPosition(blocksC, start) == 0
		atEnd := p == len(b) && mapPosition(blocksA, p-1)+1 == len(a) && mapPosition(blocksC, p-1)+1 == len(c)
		runs = append(runs, sharedRun{start, p, commonParts(b[start:p], elide, atStart, atEnd)})
	}

	beforeSpans = renderAgainst(a, blocksA, b, runs, quoted, styleBoldRed, styleNone)
	remoteSpans = renderAgainst(c, blocksC, b, runs, quoted, styleNone, styleNone).restyled(styleNone)
	afterSpans = renderNew(b, inA, runs, quoted)
	return beforeSpans, afterSpans, remoteSpans, true
}

// sharedRun is a run of text that the old, the new and the remote value
// share, at new[start:end], and the pieces of it that are shown.
type sharedRun struct {
	start, end int
	parts      [][]rune
}

// comparable returns the text diffThree compares for v: a string's own
// characters, or the printed form of an object or a list.
func comparable(v value) (text []rune, quoted, ok bool) {
	switch raw := v.raw.(type) {
	case string:
		return []rune(raw), true, true
	case map[string]any, []any:
		return []rune(v.text), false, true
	default:
		return nil, false, false
	}
}

// covered reports, for each position of the new value, whether a block maps
// it to the other value.
func covered(blocks []match, n int) []bool {
	result := make([]bool, n)
	for _, m := range blocks {
		for k := m.j; k < m.j+m.n; k++ {
			result[k] = true
		}
	}
	return result
}

// mapPosition returns the position in the other value of position p of the new
// value, which a block covers.
func mapPosition(blocks []match, p int) int {
	for _, m := range blocks {
		if p >= m.j && p < m.j+m.n {
			return m.i + p - m.j
		}
	}
	return -1
}

// sharedSpans renders the part of a shared run that lies at new[from:to].
func sharedSpans(run sharedRun, from, to int, quoted bool) line {
	var spans line
	offset := run.start
	for _, part := range run.parts {
		if part == nil {
			spans = append(spans, span{ellipsis, styleDim})
			continue
		}
		// A kept piece is the head or the tail of the run, or all of it.
		begin := run.start
		if offset != run.start || len(run.parts) > 1 && run.parts[0] == nil {
			begin = run.end - len(part)
		}
		if begin >= from && begin+len(part) <= to {
			spans = append(spans, span{partText(part, quoted), styleNone})
		}
		offset = begin + len(part)
	}
	return spans
}

// renderAgainst renders v, whose blocks map it to the new value: text v does
// not share with the new value in changed, the rest in common, cut where the
// shared runs are cut.
func renderAgainst(v []rune, blocks []match, b []rune, runs []sharedRun, quoted bool, changed, common style) line {
	var spans line
	if quoted {
		spans = append(spans, span{`"`, styleNone})
	}
	i := 0
	for _, m := range append(blocks, match{len(v), len(b), 0}) {
		if m.i > i {
			spans = append(spans, span{partText(limitPart(v[i:m.i]), quoted), changed})
		}
		spans = append(spans, renderRange(b, m.j, m.j+m.n, runs, quoted, func(int) style { return common })...)
		i = m.i + m.n
	}
	if quoted {
		spans = append(spans, span{`"`, styleNone})
	}
	return spans
}

// renderNew renders the new value: text the old value lacks in bold green.
func renderNew(b []rune, inA []bool, runs []sharedRun, quoted bool) line {
	var spans line
	if quoted {
		spans = append(spans, span{`"`, styleNone})
	}
	spans = append(spans, renderRange(b, 0, len(b), runs, quoted, func(p int) style {
		if inA[p] {
			return styleNone
		}
		return styleBoldGreen
	})...)
	if quoted {
		spans = append(spans, span{`"`, styleNone})
	}
	return spans
}

// renderRange renders new[from:to]: the shared runs as they are cut, and the
// text between them in the style styleAt gives each position.
func renderRange(b []rune, from, to int, runs []sharedRun, quoted bool, styleAt func(int) style) line {
	var spans line
	p := from
	for _, run := range runs {
		if run.end <= from || run.start >= to {
			continue
		}
		spans = append(spans, plainRange(b, p, run.start, quoted, styleAt)...)
		spans = append(spans, sharedSpans(run, from, to, quoted)...)
		p = run.end
	}
	return append(spans, plainRange(b, p, to, quoted, styleAt)...)
}

// plainRange renders new[from:to], which no shared run covers, one span per
// style.
func plainRange(b []rune, from, to int, quoted bool, styleAt func(int) style) line {
	var spans line
	for p := from; p < to; {
		s := styleAt(p)
		end := p + 1
		for end < to && styleAt(end) == s {
			end++
		}
		text := b[p:end]
		if s != styleNone && s != styleDim {
			text = limitPart(text)
		}
		spans = append(spans, span{partText(text, quoted), s})
		p = end
	}
	return spans
}
