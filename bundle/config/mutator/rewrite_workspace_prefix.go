package mutator

import (
	"context"
	"fmt"
	"slices"
	"strings"

	"github.com/databricks/cli/bundle"
	"github.com/databricks/cli/bundle/config/variable"
	"github.com/databricks/cli/bundle/direct/dresources"
	"github.com/databricks/cli/libs/diag"
	"github.com/databricks/cli/libs/dyn"
)

// workspacePathNames are the workspace paths that PrependWorkspacePrefix prefixes.
var workspacePathNames = []string{"root_path", "file_path", "artifact_path", "state_path", "resource_path"}

const workspacePrefixDetail = "For more information, please refer to: https://docs.databricks.com/en/release-notes/dev-tools/bundles.html#workspace-paths"

// workspacePathRewrite replaces pattern, "/Workspace" or "/Workspace/" followed by
// a reference, with the reference alone.
type workspacePathRewrite struct {
	pattern     string
	replacement string
}

// workspacePathRewrites lists the rewrites for the workspace paths. A slice (not
// a map) keeps the rewrite and warning order deterministic when multiple
// patterns occur in the same string.
func workspacePathRewrites(names []string) []workspacePathRewrite {
	var rewrites []workspacePathRewrite
	for _, name := range names {
		ref := "${workspace." + name + "}"
		rewrites = append(rewrites,
			workspacePathRewrite{"/Workspace/" + ref, ref},
			workspacePathRewrite{"/Workspace" + ref, ref},
		)
	}
	return rewrites
}

func workspacePrefixDiagnostic(p dyn.Path, v dyn.Value, summary string) diag.Diagnostic {
	return diag.Diagnostic{
		Severity:  diag.Warning,
		Summary:   summary,
		Detail:    workspacePrefixDetail,
		Locations: v.Locations(),
		Paths:     dyn.ToStructPaths(p),
	}
}

// forEachString calls fn for every string under the top-level key (the whole
// configuration if key is empty) and replaces the string with what fn returns.
func forEachString(b *bundle.Bundle, key string, fn func(root dyn.Value, p dyn.Path, v dyn.Value, s string) string) error {
	return b.Config.Mutate(func(root dyn.Value) (dyn.Value, error) {
		return dyn.Walk(root, func(p dyn.Path, v dyn.Value) (dyn.Value, error) {
			if key != "" && len(p) > 0 && p[0].Key() != key {
				return v, dyn.ErrSkip
			}
			s, ok := v.AsString()
			if !ok {
				return v, nil
			}
			newS := fn(root, p, v, s)
			if newS == s {
				return v, nil
			}
			return dyn.NewValue(newS, v.Locations()), nil
		})
	})
}

type rewriteWorkspacePrefix struct{}

// RewriteWorkspacePrefix finds any strings in bundle configuration that have
// workspace prefix plus workspace path variable used and removes workspace prefix from it.
func RewriteWorkspacePrefix() bundle.Mutator {
	return &rewriteWorkspacePrefix{}
}

func (m *rewriteWorkspacePrefix) Name() string {
	return "RewriteWorkspacePrefix"
}

func (m *rewriteWorkspacePrefix) Apply(ctx context.Context, b *bundle.Bundle) diag.Diagnostics {
	// The patterns must cover every path that PrependWorkspacePrefix prefixes,
	// otherwise interpolation produces a doubled "/Workspace/Workspace/..." path.
	rewrites := workspacePathRewrites(workspacePathNames)
	var diags diag.Diagnostics
	err := forEachString(b, "", func(_ dyn.Value, p dyn.Path, v dyn.Value, s string) string {
		newS := s
		for _, rw := range rewrites {
			if !strings.Contains(newS, rw.pattern) {
				continue
			}
			newS = strings.ReplaceAll(newS, rw.pattern, rw.replacement)
			summary := fmt.Sprintf("substring %q found in %q. Please update this to %q.", rw.pattern, s, newS)
			// A sensitive field or variable can hold a secret.
			if dresources.IsSensitiveResourceField(p) || isSensitiveVariablePath(b, p) {
				summary = fmt.Sprintf("substring %q found in a sensitive field. Please update it to use %q instead.", rw.pattern, rw.replacement)
			}
			diags = append(diags, workspacePrefixDiagnostic(p, v, summary))
		}
		return newS
	})
	if err != nil {
		return diag.FromErr(err)
	}
	return diags
}

// isSensitiveVariablePath reports whether p is in a variable marked "sensitive: true".
func isSensitiveVariablePath(b *bundle.Bundle, p dyn.Path) bool {
	if len(p) < 2 || p[0].Key() != "variables" {
		return false
	}
	v, ok := b.Config.Variables[p[1].Key()]
	return ok && v.Sensitive != nil && *v.Sensitive
}

type warnDoubledWorkspacePrefixInVariables struct{}

// WarnDoubledWorkspacePrefixInVariables warns about the variable values set from the
// environment or a variables file that write "/Workspace" in front of a workspace
// path that already starts with "/Workspace/". RewriteWorkspacePrefix runs before
// SetVariables and doesn't see these values.
//
// It only warns: the value is left as it is, since a change to the path it
// resolves to can change what an existing deployment points to. It runs before
// references are resolved, so it follows them to decide.
func WarnDoubledWorkspacePrefixInVariables() bundle.Mutator {
	return &warnDoubledWorkspacePrefixInVariables{}
}

func (m *warnDoubledWorkspacePrefixInVariables) Name() string {
	return "WarnDoubledWorkspacePrefixInVariables"
}

func (m *warnDoubledWorkspacePrefixInVariables) Apply(ctx context.Context, b *bundle.Bundle) diag.Diagnostics {
	fromOutside := map[string]bool{}
	for name, prov := range b.Config.VariableProvenance() {
		if prov.Winner.Kind == variable.OriginEnvironment || prov.Winner.Kind == variable.OriginOverridesFile {
			fromOutside[name] = true
		}
	}
	if len(fromOutside) == 0 {
		return nil
	}

	var diags diag.Diagnostics
	err := forEachString(b, "variables", func(root dyn.Value, p dyn.Path, v dyn.Value, s string) string {
		if len(p) < 3 || p[2].Key() != "value" || !fromOutside[p[1].Key()] {
			return s
		}
		for _, d := range doubledWorkspacePrefixes(root, s) {
			// The value is not quoted: it can hold a secret.
			diags = append(diags, workspacePrefixDiagnostic(p, v, fmt.Sprintf(
				"substring %q found in variable %q resolves to a path that starts with /Workspace/Workspace. Please update it to use %q instead.",
				d.pattern, p[1].Key(), d.replacement)))
		}
		return s
	})
	if err != nil {
		return diag.FromErr(err)
	}
	return diags
}

type warnDoubledWorkspacePrefixInResources struct{}

// WarnDoubledWorkspacePrefixInResources warns about strings in resources that write
// "/Workspace" in front of a reference whose value already starts with "/Workspace/",
// so that the path resolves to "/Workspace/Workspace/...". This covers resources
// defined or changed in Python and references through variables, which
// RewriteWorkspacePrefix doesn't see or can't decide.
//
// It runs right before references in resources resolve, once the values they read
// are resolved. It only warns: the string is left as it is, since a change to a
// resolved path can recreate a resource, start a run, or change a value that
// another resource or field uses.
func WarnDoubledWorkspacePrefixInResources() bundle.Mutator {
	return &warnDoubledWorkspacePrefixInResources{}
}

func (m *warnDoubledWorkspacePrefixInResources) Name() string {
	return "WarnDoubledWorkspacePrefixInResources"
}

func (m *warnDoubledWorkspacePrefixInResources) Apply(ctx context.Context, b *bundle.Bundle) diag.Diagnostics {
	var diags diag.Diagnostics
	err := forEachString(b, "resources", func(root dyn.Value, p dyn.Path, v dyn.Value, s string) string {
		for _, d := range doubledWorkspacePrefixes(root, s) {
			summary := fmt.Sprintf("substring %q found in %q resolves to a path that starts with /Workspace/Workspace. Please update it to use %q instead.", d.pattern, s, d.replacement)
			// A sensitive field can hold a secret.
			if dresources.IsSensitiveResourceField(p) {
				summary = fmt.Sprintf("substring %q found in a sensitive field resolves to a path that starts with /Workspace/Workspace. Please update it to use %q instead.", d.pattern, d.replacement)
			}
			diags = append(diags, workspacePrefixDiagnostic(p, v, summary))
		}
		return s
	})
	if err != nil {
		return diag.FromErr(err)
	}
	return diags
}

// doubledWorkspacePrefixes returns, once each, the "/Workspace" + reference patterns
// in s where "/Workspace" starts a path and the reference, to a variable or a
// workspace path, resolves to a path that starts with "/Workspace/".
func doubledWorkspacePrefixes(root dyn.Value, s string) []workspacePathRewrite {
	const prefix = "/Workspace"
	var found []workspacePathRewrite
	for i := 0; ; {
		j := strings.Index(s[i:], prefix)
		if j < 0 {
			return found
		}
		start := i + j
		i = start + len(prefix)

		// Only a "/Workspace" that starts a path, not one inside "/a/Workspace" or "dbfs:/Workspace".
		if start > 0 && isPathByte(s[start-1]) {
			continue
		}
		sep := ""
		if strings.HasPrefix(s[i:], "/${") {
			sep = "/"
		} else if !strings.HasPrefix(s[i:], "${") {
			continue
		}
		ref, _, ok := strings.Cut(s[i+len(sep)+2:], "}")
		if !ok || !referenceResolvesUnderWorkspace(root, ref, 0) {
			continue
		}
		wrapped := "${" + ref + "}"
		rw := workspacePathRewrite{prefix + sep + wrapped, wrapped}
		if !slices.Contains(found, rw) {
			found = append(found, rw)
		}
	}
}

// isPathByte reports whether c can come right before a "/Workspace" that is part
// of a longer path, as in "/data/Workspace", "dbfs:/Workspace" or "${var.base}/Workspace".
func isPathByte(c byte) bool {
	return c == '/' || c == '.' || c == '_' || c == '-' || c == '~' || c == ':' || c == '}' ||
		('a' <= c && c <= 'z') || ('A' <= c && c <= 'Z') || ('0' <= c && c <= '9')
}

// referenceResolvesUnderWorkspace reports whether the reference, to a variable
// (also a field or element of a complex one) or a workspace path, resolves to a
// string that starts with "/Workspace/". It follows a reference that starts the value.
func referenceResolvesUnderWorkspace(root dyn.Value, ref string, depth int) bool {
	// A longer chain or a cycle is reported by variable resolution; this only warns.
	if depth > 10 {
		return false
	}
	if rest, ok := strings.CutPrefix(ref, "var."); ok {
		name, field := rest, ""
		if k := strings.IndexAny(rest, ".["); k >= 0 {
			name, field = rest[:k], rest[k:]
		}
		ref = "variables." + name + ".value" + field
	} else if !strings.HasPrefix(ref, "variables.") && !strings.HasPrefix(ref, "workspace.") {
		return false
	}
	p, err := dyn.NewPathFromString(ref)
	if err != nil {
		return false
	}
	v, err := dyn.GetByPath(root, p)
	if err != nil {
		return false
	}
	s, ok := v.AsString()
	if !ok {
		return false
	}
	if s == "/Workspace" || strings.HasPrefix(s, "/Workspace/") || strings.HasPrefix(s, "/Workspace${") {
		return true
	}
	if inner, ok := strings.CutPrefix(s, "${"); ok {
		if next, _, ok := strings.Cut(inner, "}"); ok {
			return referenceResolvesUnderWorkspace(root, next, depth+1)
		}
	}
	return false
}
