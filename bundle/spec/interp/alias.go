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
	old string
	sev byte
	msg string
	// detail is the detail clause of the report; it has no holes.
	detail string
	phase  phase
	// guard is the when clause: the old name is reported only where it holds. selectGuard is set when
	// it reads the selected target, so the report waits for the selection.
	guard       dspec.Expr
	selectGuard bool
	// bothOld is the annotation `both: old`: the old name's value replaces a value of the field.
	bothOld bool
	// noPath and noLoc are the annotations `path: none` and `location: none` of the report.
	noPath, noLoc bool
}

// compileAlias reads an alias rule. An alias whose field is not a field of the config (var.*, the short
// form of a reference) is handled by the reference resolver and is not a rule here.
func (in *Interp) compileAlias(r dspec.Rule) {
	body, guard, _ := strings.Cut(dspec.SplitTail(r.Text), " when ")
	words := strings.Fields(body)
	if len(words) != 1 || strings.HasPrefix(r.Field, "var.") {
		in.skipped["alias of a reference root: the resolver reads it"]++
		return
	}
	a := &aliasRule{Line: r.Line, Marker: dspec.Marker(r.Text), old: words[0], phase: phaseLoad, bothOld: dspec.BothOld(r.Text), noPath: dspec.NoPath(r.Text), noLoc: dspec.NoLocation(r.Text)}
	if guard = strings.TrimSpace(guard); guard != "" {
		// The when clause is of the report: the old name is folded in any case.
		g, err := in.parse(guard)
		if err != nil {
			in.skipped["does not parse: "+err.Error()]++
			return
		}
		a.guard = g
		a.selectGuard = textHasAny(guard, "bundle.target", "tgt", "target_name")
	}
	// An old name of a resource field is folded in Initialize, where Go rewrites it (for example
	// model_serving_endpoint_fixups.go); an old name of a root field at load (DefaultMutators).
	for _, h := range expandHeader(r.Field, in.resourceTypes) {
		if strings.HasPrefix(h, "resources.") {
			a.phase = phasePost
		}
		a.pats = append(a.pats, compilePattern(h))
	}
	a.sev, a.msg = dspec.Severity(r.Text)
	a.detail = strings.ReplaceAll(dspec.Detail(r.Text), `\n`, "\n")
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
				if name, ok := strings.CutPrefix(a.old, "parent."); ok {
					old = f[:len(f)-1].with(seg{Key: name})
				}
				v := in.written(old)
				if !v.IsSet() || referenceForTargets(old, v) {
					continue
				}
				in.Fired[a.Line]++
				if a.sev != 0 {
					sev := diag.Warning
					if a.sev == 'E' {
						sev = diag.Error
					}
					d := Diag{Severity: sev, Summary: a.msg, Detail: a.detail, Path: old, Loc: v.Loc, Rule: a.Rule}
					if a.noPath {
						d.Path = nil
					}
					if a.noLoc {
						d.Loc = Loc{}
					}
					if a.guard == nil {
						in.Diags = append(in.Diags, d)
					} else {
						in.aliasReports = append(in.aliasReports, aliasReport{rule: a, field: f, diag: d})
					}
				}
				if in.written(f).IsSet() && !a.bothOld {
					continue
				}
				in.setWritten(f, v)
				in.setWritten(old, nil)
			}
		}
	}
}

// referenceForTargets reports whether v is an environments section written as one whole reference. Go
// reads no target from it: its typed map is empty for a reference, so the rewrite to targets does not
// see it (environments_compat.go), and the reference stays in the tree as the value of environments.
func referenceForTargets(old path, v *Value) bool {
	return len(old) == 1 && old[0].Key == "environments" && v.K == scalar && isPureRef(v)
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
		if next.K != mapv && next.K != list {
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

// aliasReport is the report of an old name whose rule has a when clause: it is given when the clause
// holds, which is known once the rules can run.
type aliasReport struct {
	rule  *aliasRule
	field path
	diag  Diag
}

// reportAliases gives the guarded reports of old names. A clause that reads the selected target is of
// the target selection: it is not evaluated at the load stage.
func (in *Interp) reportAliases() {
	for _, r := range in.aliasReports {
		if r.rule.selectGuard && in.stage == engine.StageLoad {
			continue
		}
		ru := &rule{Rule: r.rule.Rule, kind: "alias", pats: r.rule.pats, guard: r.rule.guard}
		if in.guardOK(ru, r.field, in.written(r.field)) {
			in.Diags = append(in.Diags, r.diag)
		}
	}
	in.aliasReports = nil
}
