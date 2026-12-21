package engine

import (
	"github.com/databricks/cli/bundle/direct/dresources"
	"github.com/databricks/cli/bundle/spec/rt"
)

// sensitiveVariables marks as sensitive every variable that a sensitive field of a resource
// refers to, such as the value of a secret (Go validate/sensitive_variable_references.go
// inferSensitiveVariables). The references are read as written: it runs before any reference of
// the resources is resolved, as part of the step of the variable inputs, which Go runs just before.
func (s *state) sensitiveVariables() {
	if len(s.cfg.Variables) == 0 {
		return
	}
	s.refSites(func(text string) {
		p := s.refPath
		if len(p) < 4 || p[0].key != "resources" {
			return
		}
		var names []string
		for _, ref := range rt.Refs(text) {
			if segs := rt.RefSegs(ref); len(segs) >= 2 && (segs[0].Key == "var" || segs[0].Key == "variables") {
				if v := s.cfg.Variables[segs[1].Key]; v != nil && (v.Sensitive == nil || !*v.Sensitive) {
					names = append(names, segs[1].Key)
				}
			}
		}
		if len(names) == 0 || !sensitiveResourceField(p) {
			return
		}
		for _, name := range names {
			yes := true
			s.cfg.Variables[name].Sensitive = &yes
			if m := s.root.VariablesMeta[name]; m != nil {
				m.F[fVariable_Sensitive].wrote(s.meta)
			}
			s.ver[fRoot_Variables]++
		}
	})
}

// sensitiveResourceField reports whether the path of a field below resources.<type>.<key> is one
// its resource type declares as sensitive (Go dresources.IsSensitiveResourceField).
func sensitiveResourceField(p []pathPart) bool {
	field := structPaths(p[3:])[0]
	for _, rule := range dresources.GetResourceConfig(p[1].key).SensitiveFields {
		if field.HasPatternPrefix(rule.Field) {
			return true
		}
	}
	return false
}
