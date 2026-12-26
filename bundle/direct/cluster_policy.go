package direct

import (
	"context"
	"errors"
	"maps"
	"reflect"
	"slices"
	"strings"
	"sync"

	"github.com/databricks/cli/bundle/deployplan"
	"github.com/databricks/cli/bundle/direct/dresources"
	"github.com/databricks/cli/bundle/direct/dstate"
	"github.com/databricks/cli/libs/clusterpolicy"
	"github.com/databricks/cli/libs/dagrun"
	"github.com/databricks/cli/libs/diag"
	"github.com/databricks/cli/libs/httptransport"
	"github.com/databricks/cli/libs/logdiag"
	"github.com/databricks/cli/libs/structs/structaccess"
	"github.com/databricks/cli/libs/structs/structpath"
	"github.com/databricks/cli/libs/structs/structwalk"
	"github.com/databricks/databricks-sdk-go/service/compute"
)

// clusterPolicyGate is the gate of the ignore_remote_additions rules on cluster specs.
const clusterPolicyGate = "policy_id"

// remoteClusterPolicyPrefix names the plan-only graph node that reads a cluster policy the
// bundle doesn't manage, so that the resources using it are planned after the read. These
// nodes are never plan entries; they are outside "resources.", so no plan entry can share a
// name with one.
const remoteClusterPolicyPrefix = "remote.cluster_policies."

// clusterPolicies finds the definitions a plan checks remote-only cluster values against.
//
// A policy the bundle manages is checked against the definition this deploy leaves it with,
// which planned returns with the policy's definition before the deploy, so removing an
// element from the policy and its leftover value from the jobs takes one deploy. Any other
// policy is read from the workspace, once per plan, warning about a failed read once per
// policy when warn is set. keys maps the ID of each policy that stays in the bundle to its
// resource key.
type clusterPolicies struct {
	loader  *clusterpolicy.Loader
	planned plannedClusterPolicy
	warn    bool
	keys    map[string]string
	// inBundle reports whether the bundle policy at key stays in the bundle.
	inBundle func(key string) bool
	// workspace holds the bundle policies that the resource being planned names by literal ID
	// without depending on them, because the dependency would close a cycle (see
	// addClusterPolicyDependsOn): they are read from the workspace like any other policy.
	workspace map[string]bool
	cache     *clusterPolicyCache
}

// plannedClusterPolicy returns the definition the bundle's policy at key has after this
// deploy, and the one it has before; current is empty for a policy this deploy creates.
type plannedClusterPolicy func(key string) (planned, current string, known bool)

type clusterPolicyCache struct {
	mu       sync.Mutex
	reported map[string]bool
	parsed   map[string]plannedDefinition
}

type plannedDefinition struct {
	definition clusterpolicy.Definition
	current    clusterpolicy.Definition
	known      bool
}

func newClusterPolicies(loader *clusterpolicy.Loader, planned plannedClusterPolicy, warn bool, keys map[string]string, inBundle func(key string) bool) *clusterPolicies {
	return &clusterPolicies{
		loader:   loader,
		planned:  planned,
		warn:     warn,
		keys:     keys,
		inBundle: inBundle,
		cache: &clusterPolicyCache{
			reported: make(map[string]bool),
			parsed:   make(map[string]plannedDefinition),
		},
	}
}

// forResource returns the view of p that the resource planned at entry, with the given
// config value, checks its cluster specs with.
func (p *clusterPolicies) forResource(entry *deployplan.PlanEntry, value any, cfg *dresources.ResourceLifecycleConfig) *clusterPolicies {
	workspace := make(map[string]bool)
	for _, policyID := range clusterPolicyIDs(cfg, value) {
		if key, ok := p.keys[policyID]; ok && !dependsOnClusterPolicy(entry, key) {
			workspace[policyID] = true
		}
	}
	if len(workspace) == 0 {
		return p
	}
	view := *p
	view.workspace = workspace
	return &view
}

// dependsOnClusterPolicy reports whether the resource planned at entry is planned after the
// bundle's policy at key, through a reference to it or clusterPolicyDependsOn.
func dependsOnClusterPolicy(entry *deployplan.PlanEntry, key string) bool {
	return slices.ContainsFunc(entry.DependsOn, func(dep deployplan.DependsOnEntry) bool { return dep.Node == key })
}

// bundleKey returns the resource key of the bundle policy a cluster's policy_id refers to:
// an unresolved ${resources.cluster_policies.<name>.id} or .policy_id reference, such as for
// a policy this deploy creates or changes, or the ID of a policy in the state.
func (p *clusterPolicies) bundleKey(policyID string) (string, bool) {
	if path, ok := structpath.PureReferenceToPath(policyID); ok {
		if path.Len() != 4 || path.Prefix(2).String() != "resources.cluster_policies" {
			return "", false
		}
		if field := path.SkipPrefix(3).String(); field != "id" && field != "policy_id" {
			return "", false
		}
		key := path.Prefix(3).String()
		if !p.inBundle(key) {
			return "", false
		}
		return key, true
	}
	if p.workspace[policyID] {
		return "", false
	}
	key, ok := p.keys[policyID]
	return key, ok
}

// plannedDefinition parses the definition the bundle's policy at key has after this deploy,
// and the one it has before. The first is unknown for a policy based on a policy family that
// this deploy changes: the backend computes that definition.
func (p *clusterPolicies) plannedDefinition(key string) plannedDefinition {
	p.cache.mu.Lock()
	defer p.cache.mu.Unlock()
	if result, ok := p.cache.parsed[key]; ok {
		return result
	}
	var result plannedDefinition
	if planned, current, ok := p.planned(key); ok {
		definition, err := clusterpolicy.ParseDefinition(planned)
		result = plannedDefinition{definition: definition, known: err == nil}
		if current != "" {
			// An unreadable definition is one the backend would not have accepted: the
			// check then only skips values the new definition supplies.
			result.current, _ = clusterpolicy.ParseDefinition(current)
		}
	}
	p.cache.parsed[key] = result
	return result
}

// definitionStatus says whether a cluster's values can be checked against its policy.
type definitionStatus int

const (
	definitionKnown definitionStatus = iota
	// definitionUnknown: the definition this deploy leaves is the backend's to compute.
	definitionUnknown
	// definitionUnchecked: the policy could not be read, or policy_id refers to something
	// other than a bundle policy's ID.
	definitionUnchecked
)

// definition returns the definition a cluster's policy_id is checked against, queried from
// what the node the cluster depends on left: the planned state of the bundle's policy, or
// the read of the plan-only node for any other policy. For a bundle policy, it also returns
// the definition before this deploy, if the policy exists, and the policy's key in the bundle.
func (p *clusterPolicies) definition(ctx context.Context, policyID string) (planned plannedDefinition, key string, status definitionStatus) {
	if key, ok := p.bundleKey(policyID); ok {
		planned := p.plannedDefinition(key)
		if !planned.known {
			return plannedDefinition{}, key, definitionUnknown
		}
		return planned, key, definitionKnown
	}
	if structpath.IsPureReference(policyID) {
		return plannedDefinition{}, "", definitionUnchecked
	}
	definition, ok := p.get(ctx, policyID)
	if !ok {
		return plannedDefinition{}, "", definitionUnchecked
	}
	return plannedDefinition{definition: definition, known: true}, "", definitionKnown
}

// prefetch reads a policy the bundle doesn't manage; its plan-only graph node calls it.
// A failed read is reported when a value is checked against the policy.
func (p *clusterPolicies) prefetch(ctx context.Context, policyID string) {
	_, _ = p.loader.Get(ctx, policyID)
}

// clusterPolicyKeys maps the ID of each cluster policy in the state that stays in the bundle
// to its resource key. A policy this deploy deletes is left out: it is still in the
// workspace, so a cluster spec that names it by ID is checked against the workspace's copy.
// An ID that several keys are bound to is left out too: neither key names the policy.
func clusterPolicyKeys(state map[string]dstate.ResourceEntry, inBundle func(key string) bool) map[string]string {
	keys := make(map[string]string)
	shared := make(map[string]bool)
	for key, entry := range state {
		// A policy's permissions entry is under its key too, with ID /cluster-policies/<id>.
		name, ok := strings.CutPrefix(key, "resources.cluster_policies.")
		if !ok || strings.Contains(name, ".") || entry.ID == "" || !inBundle(key) {
			continue
		}
		if _, ok := keys[entry.ID]; ok {
			shared[entry.ID] = true
		}
		keys[entry.ID] = key
	}
	for id := range shared {
		delete(keys, id)
	}
	return keys
}

// policyReasonDetails renders ReasonDetails for ReasonSetByPolicy: "policy", the kind of
// element that supplies the value (left out when its parts come from several kinds or from
// backend defaults), the policy's name in the bundle if it has one, and its ID. A policy this
// deploy creates has a name but no ID yet.
func policyReasonDetails(valueType, key, policyID string) string {
	parts := []string{"policy"}
	if valueType != "" {
		parts = append(parts, valueType)
	}
	if key != "" {
		parts = append(parts, "key="+strings.TrimPrefix(key, "resources.cluster_policies."))
	}
	if !structpath.IsPureReference(policyID) {
		parts = append(parts, "id="+policyID)
	}
	return strings.Join(parts, " ")
}

func (p *clusterPolicies) get(ctx context.Context, policyID string) (clusterpolicy.Definition, bool) {
	// The loader reads each policy once and shares it between nodes, so the read has no node key.
	definition, err := p.loader.Get(httptransport.WithResourceKey(ctx, ""), policyID)
	if err == nil {
		return definition, true
	}
	if !p.warn {
		return nil, false
	}
	p.cache.mu.Lock()
	defer p.cache.mu.Unlock()
	if !p.cache.reported[policyID] {
		p.cache.reported[policyID] = true
		logdiag.LogDiag(ctx, diag.Warningf("cannot check cluster settings against cluster policy %s, so settings the bundle does not declare are not reported as drift: %s", policyID, errors.Unwrap(err))[0])
	}
	return nil, false
}

// classifyPolicyAddition classifies a remote-only value at path inside a cluster spec gated
// on a policy. relPath is the value's path relative to the spec.
//
// The value is skipped as ReasonSetByPolicy only when every leaf of it is supplied by the policy
// or is a backend default, as in a custom_tags map with both a policy tag and the tag the
// backend adds to single-node clusters. Anything else is drift, such as a value left behind
// by a policy element that was removed since: the update sends the spec as configured, which
// drops it, and the backend applies the current policy again. When the policy cannot be read,
// the value is skipped as remote_addition, as it was before policies were read.
func (p *clusterPolicies) classifyPolicyAddition(ctx context.Context, cfg *dresources.ResourceLifecycleConfig, policyID string, spec any, path, relPath *structpath.PathNode, remote any) (reason, details string, ok bool) {
	// A policy installs its libraries on the clusters that use it, but lists them outside its
	// definition, so the definition cannot tell them from libraries a job run installed.
	if key, ok := relPath.Prefix(1).StringKey(); ok && key == "libraries" {
		return deployplan.ReasonRemoteAddition, "", true
	}
	planned, key, status := p.definition(ctx, policyID)
	switch status {
	case definitionUnknown:
		// The definition this deploy leaves is the backend's to compute: report the value,
		// and the update lets the backend apply the policy again.
		return "", "", false
	case definitionUnchecked:
		return deployplan.ReasonRemoteAddition, "", true
	case definitionKnown:
	}
	definition := planned.definition
	// apply_policy_default_values is input-only: the remote spec never has it.
	applyDefaults, _ := structaccess.Get(spec, structpath.NewStringKey(nil, "apply_policy_default_values"))
	// Only the plan accepts any version here: config-remote-sync must still write back a
	// version picked in the UI. A version rule this deploy changes does not rewrite the job's
	// version, so the version is reported then. The resolved version cannot be compared, so a
	// version left by an earlier rule goes unnoticed in any later plan: after a failed job
	// update, a deploy of the policy alone, an edit outside the bundle or a literal-ID cycle.
	if valueType, ok := definition.ResolvesSparkVersion(applyDefaults == true); ok && relPath.String() == "spark_version" {
		if planned.current != nil && definition.ElementChanged(relPath, applyDefaults == true, planned.current) {
			return "", "", false
		}
		return deployplan.ReasonSetByPolicy, policyReasonDetails(valueType, key, policyID), true
	}
	types := make(map[string]bool)
	backendDefault := false
	supplied := true
	_ = structwalk.Walk(remote, func(leafPath *structpath.PathNode, value any, _ *reflect.StructField) {
		if !supplied {
			return
		}
		leafRelPath, leafValue := appendPath(relPath, leafPath), normalizeScalar(value)
		if valueType, ok := definition.PolicyValueType(leafRelPath, leafValue, applyDefaults == true); ok {
			// A value a fixed element doesn't match was left by an earlier version of the
			// policy: report it, so the update lets the backend apply the current one.
			if definition.ConflictsWithFixedValue(leafRelPath, leafValue, applyDefaults == true) {
				supplied = false
				return
			}
			types[valueType] = true
			return
		}
		backendDefault = true
		supplied = cfg.IsBackendDefault(appendPath(path, leafPath), value)
	})
	if !supplied {
		return "", "", false
	}
	if len(types) == 1 && !backendDefault {
		for valueType := range types {
			return deployplan.ReasonSetByPolicy, policyReasonDetails(valueType, key, policyID), true
		}
	}
	return deployplan.ReasonSetByPolicy, policyReasonDetails("", key, policyID), true
}

// appendPath returns base followed by the nodes of rel. Map keys stay bracketed, as the
// backend_defaults patterns write them.
func appendPath(base, rel *structpath.PathNode) *structpath.PathNode {
	for _, node := range rel.AsSlice() {
		if key, ok := node.BracketString(); ok {
			base = structpath.NewBracketString(base, key)
		} else if key, ok := node.DotString(); ok {
			base = structpath.NewDotString(base, key)
		} else if index, ok := node.Index(); ok {
			base = structpath.NewIndex(base, index)
		}
	}
	return base
}

// normalizeScalar converts a typed cluster field value to the types clusterpolicy.ValueEquals
// compares against: string for enums such as compute.DataSecurityMode, int64 and float64 for
// numbers.
func normalizeScalar(value any) any {
	v := reflect.ValueOf(value)
	switch v.Kind() {
	case reflect.String:
		return v.String()
	case reflect.Bool:
		return v.Bool()
	case reflect.Int, reflect.Int8, reflect.Int16, reflect.Int32, reflect.Int64:
		return v.Int()
	case reflect.Uint, reflect.Uint8, reflect.Uint16, reflect.Uint32, reflect.Uint64:
		return int64(v.Uint())
	case reflect.Float32, reflect.Float64:
		return v.Float()
	default:
		return value
	}
}

// clusterPolicyDependsOn makes a resource depend on each bundle policy its cluster specs name
// by literal ID, like a spec that refers to the policy: the deploy that changes the policy
// updates the resource after it, so the backend applies the new policy, and the plan checks
// the resource against it.
func clusterPolicyDependsOn(cfg *dresources.ResourceLifecycleConfig, value any, policyKeys map[string]string) []deployplan.DependsOnEntry {
	var deps []deployplan.DependsOnEntry
	for _, policyID := range clusterPolicyIDs(cfg, value) {
		if key, ok := policyKeys[policyID]; ok {
			deps = append(deps, deployplan.DependsOnEntry{Node: key, Label: clusterPolicyGate})
		}
	}
	return deps
}

// addClusterPolicyEdges orders each cluster spec that names a policy the bundle doesn't
// manage after a plan-only node that reads the policy from the workspace, so its values are
// checked against a definition that is already known. A bundle policy is a dependency
// already, through a reference or clusterPolicyDependsOn, unless that would close a cycle.
func (b *DeploymentBundle) addClusterPolicyEdges(g *dagrun.Graph, plan *deployplan.Plan, policyKeys map[string]string) error {
	for _, resourceKey := range slices.Sorted(maps.Keys(plan.Plan)) {
		entry := plan.Plan[resourceKey]
		if entry.Action == deployplan.Delete {
			continue
		}
		adapter, err := b.getAdapterForKey(resourceKey)
		if err != nil {
			return err
		}
		sv, ok := b.StateCache.Load(resourceKey)
		if !ok {
			continue
		}
		for _, policyID := range clusterPolicyIDs(adapter.ResourceConfig(), sv.Value) {
			if key, inBundle := policyKeys[policyID]; inBundle && dependsOnClusterPolicy(entry, key) {
				continue
			}
			g.AddDirectedEdge(remoteClusterPolicyPrefix+policyID, resourceKey, clusterPolicyGate)
		}
	}
	return nil
}

// addClusterPolicyDependsOn adds the dependencies clusterPolicyDependsOn found, by resource
// key, in sorted order, on the policies that stay in the plan. A dependency that would
// close a cycle is left out, such as one on a
// policy whose definition refers to the resource: before the policy existed in the bundle,
// a literal ID added none, and the resource then checks that policy against its workspace
// copy instead.
func addClusterPolicyDependsOn(p *deployplan.Plan, deps map[string][]deployplan.DependsOnEntry) {
	for _, resourceKey := range slices.Sorted(maps.Keys(deps)) {
		entry := p.Plan[resourceKey]
		for _, dep := range deps[resourceKey] {
			if p.Plan[dep.Node] == nil || slices.Contains(entry.DependsOn, dep) || dependsOnTransitively(p, dep.Node, resourceKey) {
				continue
			}
			entry.DependsOn = append(entry.DependsOn, dep)
		}
		sortDependsOn(entry.DependsOn)
	}
}

// dependsOnTransitively reports whether the plan entry at from depends on the one at to,
// directly or through other entries.
func dependsOnTransitively(p *deployplan.Plan, from, to string) bool {
	seen := map[string]bool{from: true}
	stack := []string{from}
	for len(stack) > 0 {
		key := stack[len(stack)-1]
		stack = stack[:len(stack)-1]
		if key == to {
			return true
		}
		entry := p.Plan[key]
		if entry == nil {
			continue
		}
		for _, dep := range entry.DependsOn {
			if !seen[dep.Node] {
				seen[dep.Node] = true
				stack = append(stack, dep.Node)
			}
		}
	}
	return false
}

// clusterPolicyIDs returns the literal policy IDs the cluster specs in a resource's config
// name, in sorted order. A ${resources.cluster_policies.<name>.id} reference is left out.
func clusterPolicyIDs(cfg *dresources.ResourceLifecycleConfig, value any) []string {
	ids := make(map[string]bool)
	for _, rule := range cfg.IgnoreRemoteAdditions {
		if rule.WhenSet.String() != clusterPolicyGate {
			continue
		}
		_ = structwalk.Walk(value, func(path *structpath.PathNode, leaf any, _ *reflect.StructField) {
			if path.Len() != rule.Field.Len()+rule.WhenSet.Len() || !path.HasPatternPrefix(rule.Field) {
				return
			}
			if path.SkipPrefix(rule.Field.Len()).String() != clusterPolicyGate {
				return
			}
			if id, ok := leaf.(string); ok && id != "" && !structpath.IsPureReference(id) {
				ids[id] = true
			}
		})
	}
	return slices.Sorted(maps.Keys(ids))
}

// plannedClusterPolicyDefinition returns the definition the bundle's policy at key has after
// this deploy, and the one it has before (see plannedClusterPolicy). The first is its
// definition from the config, with the references the plan resolved. A policy based on a
// policy family has no definition in the config; the backend computes it, so it is known
// only while its family and overrides are unchanged, from the policy's own read.
func (b *DeploymentBundle) plannedClusterPolicyDefinition(plan *deployplan.Plan, key string) (planned, current string, known bool) {
	sv, _ := b.StateCache.Load(key)
	policy := sv.Value.(*compute.CreatePolicy)
	// The policy's plan entry stores no remote state for a policy this deploy creates.
	if remote, _ := b.RemoteStateCache.Load(key); remote != nil {
		current = remote.(*compute.Policy).Definition
	}
	if policy.Definition != "" {
		return policy.Definition, current, true
	}
	entry, err := plan.ReadLockEntry(key)
	if err != nil {
		return "", "", false
	}
	unchanged := entry.Action != deployplan.Create && !policyFamilyChanged(entry.Changes)
	plan.ReadUnlockEntry(key)
	if !unchanged {
		return "", "", false
	}
	return current, current, true
}

// policyFamilyChanged reports whether a policy's plan changes what its family-based
// definition is computed from. Other changes, such as a rename, keep the definition.
func policyFamilyChanged(changes deployplan.Changes) bool {
	for _, field := range []string{"policy_family_id", "policy_family_definition_overrides"} {
		if ch, ok := changes[field]; ok && ch.Action != deployplan.Skip {
			return true
		}
	}
	return false
}
