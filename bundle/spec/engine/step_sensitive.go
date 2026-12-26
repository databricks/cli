package engine

import (
	"fmt"
	"slices"

	"github.com/databricks/cli/bundle/direct/dresources"
	"github.com/databricks/cli/bundle/spec/rt"
	"github.com/databricks/cli/libs/diag"
)

// sensitiveVariables marks as sensitive every variable that a sensitive field of a resource
// refers to, such as the value of a secret (Go validate/sensitive_variable_references.go
// inferSensitiveVariables). The references are read as written: it runs before any reference of
// the resources is resolved, as part of the step of the variable inputs, which Go runs just before.
func (s *state) sensitiveVariables() {
	if len(s.cfg.Variables) == 0 {
		return
	}
	type site struct {
		path  []pathPart
		names []string
	}
	var sites []site
	s.refSites(func(text string) {
		var names []string
		for _, ref := range rt.Refs(text) {
			if segs := rt.RefSegs(ref); len(segs) >= 2 && (segs[0].Key == "var" || segs[0].Key == "variables") && s.cfg.Variables[segs[1].Key] != nil {
				names = append(names, segs[1].Key)
			}
		}
		if len(names) > 0 {
			sites = append(sites, site{path: slices.Clone(s.refPath), names: names})
		}
	})
	sensitive := func(name string) bool {
		v := s.cfg.Variables[name]
		return v.Sensitive != nil && *v.Sensitive
	}
	for _, at := range sites {
		if !sensitiveResourceField(at.path) {
			continue
		}
		for _, name := range at.names {
			if sensitive(name) {
				continue
			}
			yes := true
			s.cfg.Variables[name].Sensitive = &yes
			if m := s.root.VariablesMeta[name]; m != nil {
				m.F[fVariable_Sensitive].wrote(s.meta)
			}
			s.ver[fRoot_Variables]++
		}
	}
	// A sensitive variable is referred to only from a sensitive field of a resource or from the
	// definition of another sensitive variable: one error per reference anywhere else.
	rule := stepRule("variables.*.sensitive#check#1")
	for _, at := range sites {
		if sensitiveResourceField(at.path) || len(at.path) >= 2 && at.path[0].key == "variables" && s.cfg.Variables[at.path[1].text()] != nil && sensitive(at.path[1].text()) {
			continue
		}
		parts := make([]any, len(at.path))
		for i, p := range at.path {
			if p.isIndex {
				parts[i] = p.index
			} else {
				parts[i] = p.text()
			}
		}
		for _, name := range at.names {
			if sensitive(name) {
				s.report(rule, diag.Error, fmt.Sprintf("Sensitive variable %q is used in a non-sensitive field", name), Pos{}, parts...)
				s.detail(rule.detail(map[string]string{"key": name}))
			}
		}
	}
}

// sensitiveResourceField reports whether the path of a field below resources.<type>.<key> is one
// its resource type declares as sensitive (Go dresources.IsSensitiveResourceField).
func sensitiveResourceField(p []pathPart) bool {
	if len(p) < 4 || p[0].key != "resources" {
		return false
	}
	field := structPaths(p[3:])[0]
	for _, rule := range dresources.GetResourceConfig(p[1].key).SensitiveFields {
		if field.HasPatternPrefix(rule.Field) {
			return true
		}
	}
	return false
}
