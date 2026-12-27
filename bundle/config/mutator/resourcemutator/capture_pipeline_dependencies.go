package resourcemutator

import (
	"context"
	"fmt"
	"maps"
	"reflect"
	"slices"
	"strings"

	"github.com/databricks/cli/bundle"
	"github.com/databricks/cli/bundle/config"
	"github.com/databricks/cli/bundle/config/resources"
	"github.com/databricks/cli/bundle/config/walk"
	"github.com/databricks/cli/bundle/direct/dresources"
	"github.com/databricks/cli/libs/diag"
	"github.com/databricks/cli/libs/structs/structpath"
	"github.com/databricks/cli/libs/structs/structvar"
)

type capturePipelineDependencies struct{}

// CapturePipelineDependencies makes a pipeline wait for the grants and permissions of the resources
// it refers to, directly or through lifecycle.depends_on, so a pipeline is not created before the
// privileges it depends on are in place. An entry that would make the pipeline wait on itself is
// skipped, e.g. when an app refers to the pipeline and its service principal is granted on the
// pipeline's schema.
func CapturePipelineDependencies() bundle.Mutator {
	return &capturePipelineDependencies{}
}

func (m *capturePipelineDependencies) Name() string {
	return "CapturePipelineDependencies"
}

func (m *capturePipelineDependencies) Apply(ctx context.Context, b *bundle.Bundle) diag.Diagnostics {
	// Pipelines are visited in a fixed order, so the same entries are added on every run.
	for _, key := range slices.Sorted(maps.Keys(b.Config.Resources.Pipelines)) {
		p := b.Config.Resources.Pipelines[key]
		// Python-generated configs can contain null resource entries.
		if p == nil {
			continue
		}
		node := "resources.pipelines." + key
		// The resource key rules (bundle/config/rules/resource_keys.go) report a key that does not parse, such as "p[x]".
		if _, err := structpath.ParsePath(node); err != nil {
			continue
		}
		deps, err := directDependencies(b, node)
		if err != nil {
			return diag.FromErr(err)
		}
		// A schema or volume is only usable with privileges on its catalog and schema too.
		candidates := slices.Clone(deps)
		for _, dep := range deps {
			parents, err := ucParents(b, dep)
			if err != nil {
				return diag.FromErr(err)
			}
			candidates = append(candidates, parents...)
		}
		for _, dep := range candidates {
			for _, sub := range []string{".grants", ".permissions"} {
				target := dep + sub
				if !hasPrivileges(b, target) || slices.Contains(deps, target) {
					continue
				}
				waits, err := reaches(b, target, node)
				if err != nil {
					return diag.FromErr(err)
				}
				if waits {
					continue
				}
				deps = append(deps, target)
				p.Lifecycle.DependsOn = append(p.Lifecycle.DependsOn, resources.DependsOn{Resource: strings.TrimPrefix(target, "resources.")})
			}
		}
	}
	return nil
}

// hasPrivileges reports whether the node is a grants or permissions list with entries. An empty list
// grants nothing and at most revokes earlier grants, so a pipeline gains nothing by waiting for it.
func hasPrivileges(b *bundle.Bundle, node string) bool {
	path, err := structpath.ParsePath(node)
	if err != nil {
		return false
	}
	for range b.Config.View().Lookup(path).Sequence() {
		return true
	}
	return false
}

// directDependencies returns the nodes that the resource, or the grants or permissions, at node refers
// to, plus the nodes in its lifecycle.depends_on. Nodes are named as in the deployment plan, e.g.
// "resources.schemas.foo.grants". References from nested grants or permissions belong to those nodes,
// not to the resource.
func directDependencies(b *bundle.Bundle, node string) ([]string, error) {
	path, err := structpath.ParsePath(node)
	if err != nil {
		return nil, fmt.Errorf("parsing %q: %w", node, err)
	}

	deps, err := referencedNodes(b, node, nil)
	if err != nil {
		return nil, err
	}

	if path.Len() == 3 {
		res, _, err := b.Config.Resources.ResolveKey(strings.TrimPrefix(node, "resources."))
		// Python-generated configs can contain null resource entries.
		if err == nil && !reflect.ValueOf(res).IsNil() {
			for _, dep := range res.GetLifecycle().GetDependsOn() {
				// An entry that does not resolve is reported by validate.LifecycleDependsOn.
				target, err := b.Config.Resources.ResolveDependsOn(dep.Resource)
				if err != nil {
					continue
				}
				// The resource key rules (bundle/config/rules/resource_keys.go) report a key that does not parse, such as "p[x]".
				if _, err := structpath.ParsePath(target); err != nil {
					continue
				}
				deps = append(deps, target)
			}
		}
	}

	// The planner gives grants and permissions an edge to their owner, which the references above do
	// not include. Waiting on the grants means waiting on the owner.
	if path.Len() == 4 && (strings.HasSuffix(node, ".grants") || strings.HasSuffix(node, ".permissions")) {
		deps = append(deps, path.Prefix(3).KeyString())
	}
	return deps, nil
}

// referencedNodes returns the nodes that the fields of the resource at node refer to. keep receives
// each field's path relative to node, and a field is only considered when it returns true; nil keeps
// every field. References from nested grants or permissions are left out, they belong to those nodes.
func referencedNodes(b *bundle.Bundle, node string, keep func(rel *structpath.PathNode) bool) ([]string, error) {
	path, err := structpath.ParsePath(node)
	if err != nil {
		return nil, fmt.Errorf("parsing %q: %w", node, err)
	}

	var deps []string
	// A node that is not in the config has no references.
	if path.Len() < 3 {
		return nil, nil
	}
	if _, ok := b.Config.Resources.GetResource(path.KeyAt(1), path.KeyAt(2)); !ok {
		return nil, nil
	}
	add := func(full *structpath.PathNode, s string) {
		if err != nil || !full.HasPrefix(path) {
			return
		}
		if src, typ := config.GetNodeAndType(full); typ == "" || src.KeyString() != node {
			return
		}
		ref, ok := structvar.NewRef(s)
		if !ok {
			return
		}
		if keep != nil && !keep(full.SkipPrefix(path.Len())) {
			return
		}
		for _, r := range ref.References() {
			refPath, parseErr := structpath.ParsePath(r)
			if parseErr != nil {
				err = fmt.Errorf("parsing %q: %w", r, parseErr)
				return
			}
			if target, typ := config.GetNodeAndType(refPath); typ != "" {
				deps = append(deps, target.KeyString())
			}
		}
	}
	// The walk covers the whole resource: add keeps the strings under node.
	walk.ResourceStringsOf(&b.Config, path.KeyAt(1), path.KeyAt(2), walk.WithReferences, func(n *walk.Node, s string) (string, bool) {
		add(n.Path(), s)
		return "", false
	})
	for p, ref := range b.Config.ReferencesUnder(path) {
		add(p, ref)
	}
	if err != nil {
		return nil, err
	}
	return deps, nil
}

// parentNodes returns the catalogs and schemas that the schema or volume at node refers to in its
// parent ID fields. Other references, e.g. from a comment, do not make a parent. The fields are the
// parent_id_fields of the resource's lifecycle config in dresources/configs. They are top-level, so
// a field matches on its first key. The path is not parsed: a map key such as a property name can
// hold characters that are not valid in a field path, and that must not fail the walk.
func parentNodes(b *bundle.Bundle, node string) ([]string, error) {
	rules := dresources.GetResourceConfig(config.GetResourceTypeFromKey(node)).ParentIDFields
	return referencedNodes(b, node, func(rel *structpath.PathNode) bool {
		if rel.Len() == 0 {
			return false
		}
		key, ok := rel.Prefix(1).StringKey()
		if !ok || key == "" {
			return false
		}
		return slices.ContainsFunc(rules, func(r dresources.FieldRule) bool {
			return r.Field.String() == key
		})
	})
}

// ucParents returns the catalogs and schemas that a schema or volume lives in, transitively, e.g. the
// schema and the catalog of a volume. Their grants are needed to use the object. Each node is visited
// once, so a schema that refers back to itself, directly or through another schema, does not loop.
func ucParents(b *bundle.Bundle, node string) ([]string, error) {
	var parents []string
	visited := map[string]bool{node: true}
	stack := []string{node}
	for len(stack) > 0 {
		n := stack[len(stack)-1]
		stack = stack[:len(stack)-1]
		if !isUCObject(n) {
			continue
		}
		deps, err := parentNodes(b, n)
		if err != nil {
			return nil, err
		}
		for _, dep := range deps {
			if !isUCContainer(dep) || visited[dep] {
				continue
			}
			visited[dep] = true
			parents = append(parents, dep)
			stack = append(stack, dep)
		}
	}
	return parents, nil
}

func isUCObject(node string) bool {
	return isTopLevelOf(node, "resources.schemas.") || isTopLevelOf(node, "resources.volumes.")
}

func isUCContainer(node string) bool {
	return isTopLevelOf(node, "resources.catalogs.") || isTopLevelOf(node, "resources.schemas.")
}

// isTopLevelOf reports whether node is a resource of the given type, e.g. "resources.schemas.foo"
// but not "resources.schemas.foo.grants".
func isTopLevelOf(node, prefix string) bool {
	rest, ok := strings.CutPrefix(node, prefix)
	return ok && rest != "" && !strings.Contains(rest, ".")
}

// reaches reports whether from is to or depends on it, directly or through other nodes. It is the
// guard against a cycle: a pipeline must not wait on a node that waits on the pipeline. It is only
// called for candidate entries, since directDependencies re-walks the whole resource on every visit.
func reaches(b *bundle.Bundle, from, to string) (bool, error) {
	visited := make(map[string]bool)
	stack := []string{from}
	for len(stack) > 0 {
		n := stack[len(stack)-1]
		stack = stack[:len(stack)-1]
		if n == to {
			return true, nil
		}
		if visited[n] {
			continue
		}
		visited[n] = true
		next, err := directDependencies(b, n)
		if err != nil {
			return false, err
		}
		stack = append(stack, next...)
	}
	return false, nil
}
