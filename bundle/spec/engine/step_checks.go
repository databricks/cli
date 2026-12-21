package engine

import (
	"fmt"
	"maps"
	"reflect"
	"slices"
	"strings"

	"github.com/databricks/cli/bundle/spec/rt"
	"github.com/databricks/cli/bundle/terraform_dabs_map"
	"github.com/databricks/cli/libs/diag"
	"github.com/databricks/cli/libs/structs/structpath"
)

// inputText is the text of a string field as a file wrote it: the text of its reference when it
// had one, which the rounds have resolved by the time a step of the late stratum reads it, and
// else its value.
func (s *state) inputText(fm FieldMeta, value string) string {
	if fm.hasRef() {
		return s.meta.Refs[fm.Ref(s.meta)]
	}
	return value
}

// stepResourceEntries checks the entries of the resource maps by their key and by whether they
// have a value: an entry written with a null (Go validate.AllResourcesHaveValues), a key that
// holds the syntax of a path (validate.NoPathSyntaxInResourceKey), and a key with a star
// (validate.NoStarInResourceKey), in that order, each ending the phase when it reports an error.
// The two key checks are warnings for the commands that take a bundle down or only read it.
//
//spec:claims resources.*.*#check#3
//spec:claims resources.*.*#check#4
//spec:claims resources.*.*#check#5
//spec:claims resources.*.*#check#6
//spec:claims resources.*.*#check#7
//spec:calls type_singular
func (s *state) stepResourceEntries() {
	keys := s.resourceKeys()
	if len(keys) == 0 {
		return
	}
	n := len(s.diags)
	for _, r := range keys {
		if r.null {
			s.report(stepRule("resources.*.*#check#3"), diag.Error, fmt.Sprintf("%s %s is not defined", s.fn_type_singular(rt.Some(r.group)).V, r.key),
				Pos{}, "resources", r.group, r.key)
		}
	}
	if s.errorsSince(n) {
		return
	}
	soft := slices.Contains([]string{"destroy", "summary", "unbind"}, s.in.Command)
	syntax, star, sev := "resources.*.*#check#5", "resources.*.*#check#4", diag.Error
	if soft {
		syntax, star, sev = "resources.*.*#check#7", "resources.*.*#check#6", diag.Warning
	}
	// Go sorts the diagnostics of each of the two checks by path
	slices.SortFunc(keys, func(a, b resourceKey) int { return strings.Compare(a.path.String(), b.path.String()) })
	for _, r := range keys {
		if strings.ContainsAny(r.key, ".[") {
			s.report(stepRule(syntax), sev, fmt.Sprintf(`resource key %q must not contain "." or "["`, r.key), Pos{}, "resources", r.group, r.key)
		}
	}
	if s.errorsSince(n) {
		return
	}
	for _, r := range keys {
		if strings.Contains(r.key, "*") {
			s.facts.ResourceKeyHasStar = true
			s.report(stepRule(star), sev, fmt.Sprintf(`resource key %q contains "*", which is not allowed`, r.key), Pos{}, "resources", r.group, r.key)
		}
	}
}

// errorsSince reports whether an error was reported from diagnostic n on.
func (s *state) errorsSince(n int) bool {
	return slices.ContainsFunc(s.diags[n:], func(d Diagnostic) bool { return d.Severity == diag.Error })
}

// stepScripts checks the scripts as the files wrote them (Go validate.Scripts): a script has
// content, the content holds no reference, and a value of its env section refers only to what is
// resolved before a script runs.
//
//spec:claims scripts.*.content#check#1
//spec:claims scripts.*.content#check#2
//spec:claims scripts.*.env.*#check#1
func (s *state) stepScripts() {
	for _, k := range slices.Sorted(maps.Keys(s.cfg.Scripts)) {
		sc := s.cfg.Scripts[k]
		var m ScriptMeta
		if sm := s.root.ScriptsMeta[k]; sm != nil {
			m = *sm
		}
		content := s.inputText(m.F[fScript_Content], sc.Content)
		if content == "" {
			s.report(stepRule("scripts.*.content#check#1"), diag.Error, fmt.Sprintf("Script %s has no content", k), Pos{}, "scripts", k, "content")
			continue
		}
		if refs := rt.RefMatches(content); len(refs) > 0 {
			rule := stepRule("scripts.*.content#check#2")
			first := content[refs[0].Start:refs[0].End]
			s.report(rule, diag.Error, fmt.Sprintf("Found %s in script %s.content. Interpolation syntax ${...} is not supported in script content", first, k),
				Pos{}, "scripts", k, "content")
			s.detail(rule.detail(map[string]string{"key": k}))
		}
		for _, name := range slices.Sorted(maps.Keys(sc.Env)) {
			for _, ref := range rt.Refs(s.inputText(m.EnvMeta[name], sc.Env[name])) {
				if prefix, _, _ := strings.Cut(ref, "."); slices.Contains([]string{"bundle", "workspace", "var", "variables"}, prefix) {
					continue
				}
				s.report(stepRule("scripts.*.env.*#check#1"), diag.Error,
					fmt.Sprintf("${%s} cannot be used in scripts.%s.env.%s; only ${bundle.*}, ${workspace.*}, and ${var.*} are resolved before scripts execute", ref, k, name),
					Pos{}, "scripts", k, "env", name)
			}
		}
	}
}

// stepSecretValues checks the value of every secret as a file wrote it (Go
// ValidateSecretValueIsVariable): it is a string, one whole reference, and when the reference
// names a variable, one without a default.
//
//spec:claims secrets.*.value#check#1
//spec:claims secrets.*.value#check#2
//spec:claims secrets.*.value#check#3
//spec:claims secrets.*.value#check#4
func (s *state) stepSecretValues() {
	rm := s.root.ResourcesMeta
	if rm == nil {
		return
	}
	for _, k := range slices.Sorted(maps.Keys(s.cfg.Resources.Secrets)) {
		sec, m := s.cfg.Resources.Secrets[k], rm.SecretsMeta[k]
		if sec == nil || m == nil {
			continue
		}
		fm := m.F[fSecret_Value]
		path := []any{"resources", "secrets", k, "value"}
		holes := map[string]string{"key": k}
		if fm.Pres() != Set {
			rule := stepRule("secrets.*.value#check#1")
			s.report(rule, diag.Error, "Secret value must be a string", Pos{}, path...)
			s.detail(rule.detail(holes))
			continue
		}
		value := s.inputText(fm, sec.Value)
		if !rt.IsPure(value) {
			rule := stepRule("secrets.*.value#check#2")
			s.report(rule, diag.Error, "Secret value must be a variable reference", Pos{}, path...)
			s.detail(rule.detail(holes))
			continue
		}
		segs := rt.RefSegs(rt.Refs(value)[0])
		if len(segs) < 2 || segs[1].IsIndex {
			continue
		}
		name := segs[1].Key
		v := s.cfg.Variables[name]
		if v == nil || !v.HasDefault() {
			continue
		}
		switch {
		case segs[0].Key == "var":
			rule := stepRule("secrets.*.value#check#3")
			s.report(rule, diag.Error, "Variable used for secret value must not have a default value", Pos{}, path...)
			holes["segments(.@userconfig)[1]"] = name
			s.detail(rule.detail(holes))
			// the place of the default comes first
			d := &s.diags[len(s.diags)-1]
			d.Locations = append(s.meta.Locate(pathOf([]any{"variables", name, "default"})), d.Locations...)
		case segs[0].Key == "variables" && len(segs) >= 3 && segs[2].Key == "value":
			s.report(stepRule("secrets.*.value#check#4"), diag.Warning,
				"secret comes from a variable that has a default, so it is written in the config; Go rejects this only for the ${var.X} spelling", Pos{}, path...)
		}
	}
}

// stepPostgresDataApis checks that a Data API writes a setting besides its parent and its
// lifecycle (Go validate.PostgresDataApiSettings).
//
//spec:claims postgres_data_apis.*#check#1
func (s *state) stepPostgresDataApis() {
	rm := s.root.ResourcesMeta
	if rm == nil {
		return
	}
	for _, k := range slices.Sorted(maps.Keys(s.cfg.Resources.PostgresDataApis)) {
		m := rm.PostgresDataApisMeta[k]
		if s.cfg.Resources.PostgresDataApis[k] == nil || m == nil {
			continue
		}
		setting := false
		for f := range m.F {
			if f != fPostgresDataApi_Parent && f != fPostgresDataApi_Lifecycle && m.F[f].hasInput(s.meta) {
				setting = true
			}
		}
		if !setting {
			s.report(stepRule("postgres_data_apis.*#check#1"), diag.Error,
				"postgres_data_apis."+k+": at least one Data API setting besides parent is required, for example db_schemas", Pos{}, "resources", "postgres_data_apis", k)
		}
	}
}

// stepAppSources checks the source of every app (Go apps.Validate): an app has a source code path
// or a git source, not both, and no two apps have the same path.
//
//spec:claims apps.*#check#1
//spec:claims apps.*#check#2
//spec:claims apps.*#check#3
//spec:reads resources.apps.*.source_code_path
func (s *state) stepAppSources() {
	all := s.cfg.Resources.Apps
	keys := slices.Sorted(maps.Keys(all))
	for _, k := range keys {
		app := all[k]
		if app == nil {
			continue
		}
		holes := map[string]string{"key": k}
		switch {
		case app.SourceCodePath == "" && app.GitSource == nil:
			rule := stepRule("apps.*#check#1")
			s.report(rule, diag.Error, "Missing app source code path or git source", Pos{}, "resources", "apps", k)
			s.detail(rule.detail(holes))
		case app.SourceCodePath != "" && app.GitSource != nil:
			rule := stepRule("apps.*#check#2")
			s.report(rule, diag.Error, "Both source_code_path and git_source fields are set", Pos{}, "resources", "apps", k)
			s.detail(rule.detail(holes))
		case app.SourceCodePath != "":
			for _, other := range keys {
				if o := all[other]; other != k && o != nil && o.SourceCodePath == app.SourceCodePath {
					rule := stepRule("apps.*#check#3")
					s.report(rule, diag.Error, "Duplicate app source code path", Pos{}, "resources", "apps", k)
					holes["keys(resources.apps).filter(k, k != key && resources.apps[k].source_code_path == .source_code_path)[0]"] = other
					s.detail(rule.detail(holes))
					break
				}
			}
		}
	}
}

// stepLifecycleDependsOn checks the resources a resource says it depends on (Go
// validate.LifecycleDependsOn): each names an existing resource, and none names the resource
// itself. The name is resolved by the config package's own lookup, as Go resolves it.
//
//spec:claims resources.*.*.lifecycle.depends_on[*].resource#check#1
//spec:claims resources.*.*.lifecycle.depends_on[*].resource#check#2
func (s *state) stepLifecycleDependsOn() {
	n := len(s.diags)
	for _, group := range s.cfg.Resources.AllResources() {
		plural := group.Description.PluralName
		for _, key := range slices.Sorted(maps.Keys(group.Resources)) {
			resource := group.Resources[key]
			if reflect.ValueOf(resource).IsNil() {
				continue
			}
			for i, dep := range resource.GetLifecycle().GetDependsOn() {
				target, err := s.cfg.Resources.ResolveDependsOn(dep.Resource)
				path := []any{"resources", plural, key, "lifecycle", "depends_on", i, "resource"}
				switch {
				case err != nil:
					s.report(stepRule("resources.*.*.lifecycle.depends_on[*].resource#check#1"), diag.Error, "invalid lifecycle.depends_on: "+err.Error(), Pos{}, path...)
				case target == "resources."+plural+"."+key:
					s.report(stepRule("resources.*.*.lifecycle.depends_on[*].resource#check#2"), diag.Error,
						fmt.Sprintf("invalid lifecycle.depends_on: resource %q cannot depend on itself", dep.Resource), Pos{}, path...)
				}
			}
		}
	}
	// Go sorts the diagnostics of this check by path
	slices.SortStableFunc(s.diags[n:], func(a, b Diagnostic) int { return strings.Compare(a.Paths[0].String(), b.Paths[0].String()) })
}

// stepTFOnlyReferences rejects a reference to a field of a resource that only the Terraform
// provider had (Go validate.TFOnlyReferences): one error per reference, at the string that holds
// it. The references to resources are still in the tree: they are resolved at deploy.
//
//spec:claims resources.**#check#1
func (s *state) stepTFOnlyReferences() {
	rule := stepRule("resources.**#check#1")
	s.refSites(func(text string) {
		for _, ref := range rt.Refs(text) {
			segs := rt.RefSegs(ref)
			if len(segs) < 4 || segs[0].Key != "resources" || segs[1].IsIndex {
				continue
			}
			fields, ok := terraform_dabs_map.TerraformOnlyFields[segs[1].Key]
			if !ok || len(fields) == 0 {
				continue
			}
			field, err := structpath.ParsePath(rt.RefPath(segs[3:]))
			if err != nil || !fields.Contains(field) {
				continue
			}
			s.facts.HasTfOnlyReferences = true
			d := Diagnostic{Diagnostic: diag.Diagnostic{
				Severity: diag.Error,
				Summary:  fmt.Sprintf("%q: Terraform-only field; cross-resource references to Terraform-only fields are not supported by the direct engine", ref),
			}, Rule: rule}
			if locs := s.meta.Locate(structPaths(s.refPath)[0]); len(locs) > 0 {
				d.Locations = locs[:1]
			}
			s.diags = append(s.diags, d)
		}
	})
}
