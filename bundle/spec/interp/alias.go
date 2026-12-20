package interp

import (
	"strings"

	"github.com/databricks/cli/bundle/spec/dspec"
	"github.com/databricks/cli/bundle/spec/engine"
	"github.com/databricks/cli/libs/diag"
)

// aliasRule is an alias rule of the spec: the old name of a field (LANG: "alias folds an old name in").
type aliasRule struct {
	Rule
	pats []pattern
	// old is the old name: a path, or "..x" for the field x in the same map.
	old   string
	sev   byte
	msg   string
	phase phase
}

// compileAlias reads an alias rule. An alias whose field is not a field of the config (var.*, the short
// form of a reference) is handled by the reference resolver and is not a rule here.
func (in *Interp) compileAlias(r dspec.Rule) {
	words := strings.Fields(dspec.SplitTail(r.Text))
	if len(words) != 1 || strings.HasPrefix(r.Field, "var.") {
		in.skipped["alias of a reference root: the resolver reads it"]++
		return
	}
	a := &aliasRule{Line: r.Line, Marker: dspec.Marker(r.Text), old: words[0], phase: phaseLoad}
	// An old name of a resource field is folded in Initialize, where Go rewrites it (for example
	// model_serving_endpoint_fixups.go); an old name of a root field at load (DefaultMutators).
	for _, h := range expandHeader(r.Field, in.resourceTypes) {
		if strings.HasPrefix(h, "resources.") {
			a.phase = phasePost
		}
		a.pats = append(a.pats, compilePattern(h))
	}
	a.sev, a.msg = dspec.Severity(r.Text)
	in.aliases = append(in.aliases, a)
}

// foldAliases moves the value written under an old name to its field, when the field itself is not
// written, and reports the old name when the rule has a severity. Both written is left as it is: a
// check of the field decides (targets and environments is an error).
func (in *Interp) foldAliases() {
	for _, a := range in.aliases {
		if a.phase == phasePost && in.stage != engine.StageInit {
			continue
		}
		for _, pt := range a.pats {
			for _, f := range pt.paths(in.tree) {
				old := parsePath(a.old)
				if name, ok := strings.CutPrefix(a.old, ".."); ok {
					old = f[:len(f)-1].with(seg{Key: name})
				}
				v := in.written(old)
				if !v.IsSet() {
					continue
				}
				if a.sev != 0 {
					sev := diag.Warning
					if a.sev == 'E' {
						sev = diag.Error
					}
					in.Diags = append(in.Diags, Diag{Severity: sev, Summary: a.msg, Path: old, Loc: v.Loc, Rule: a.Rule})
				}
				if in.written(f).IsSet() {
					continue
				}
				in.setWritten(f, v)
				in.setWritten(old, nil)
			}
		}
	}
}

// setWritten sets the value the files wrote at p, or removes it when v is nil. The maps on the way
// are made when they are missing.
func (in *Interp) setWritten(p path, v *Value) {
	cur := in.tree
	for _, s := range p[:len(p)-1] {
		if s.IsIdx {
			if cur.K != list || s.Idx >= len(cur.Elems) {
				return
			}
			cur = cur.Elems[s.Idx]
			continue
		}
		next := cur.Get(s.Key)
		if next.K != mapv {
			if v == nil {
				return
			}
			next = NewMap()
			cur.Set(s.Key, next)
		}
		cur = next
	}
	k := p[len(p)-1].Key
	if v != nil {
		cur.Set(k, v)
		return
	}
	cur.Delete(k)
}
