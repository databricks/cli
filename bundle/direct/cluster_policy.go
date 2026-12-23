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
// nodes are never plan entries.
const remoteClusterPolicyPrefix = "resources.cluster_policies.__remote_"

// clusterPolicies finds the definitions a plan checks remote-only cluster values against.
//
// A policy the bundle manages is checked against the definition this deploy leaves it with,
// which planned returns, so removing an element from the policy and its leftover value from
// the jobs takes one deploy. Any other policy is read from the workspace, once per plan,
// warning about a failed read once per policy when warn is set. keys maps the ID of each
// policy in the state to its resource key.
type clusterPolicies struct {
	loader  *clusterpolicy.Loader
	planned func(key string) (string, bool)
	warn    bool
	keys    map[string]string

	mu       sync.Mutex
	reported map[string]bool
	parsed   map[string]plannedDefinition
}

type plannedDefinition struct {
	definition clusterpolicy.Definition
	known      bool
}

func newClusterPolicies(loader *clusterpolicy.Loader, planned func(string) (string, bool), warn bool, keys map[string]string) *clusterPolicies {
	return &clusterPolicies{
		loader:   loader,
		planned:  planned,
		warn:     warn,
		keys:     keys,
		reported: make(map[string]bool),
		parsed:   make(map[string]plannedDefinition),
	}
}

// bundleKey returns the resource key of the bundle policy a cluster's policy_id refers to:
// an unresolved ${resources.cluster_policies.<name>.id} for a policy this deploy creates, or
// the ID of a policy in the state.
func (p *clusterPolicies) bundleKey(policyID string) (string, bool) {
	if path, ok := structpath.PureReferenceToPath(policyID); ok {
		if path.Len() == 4 && path.Prefix(2).String() == "resources.cluster_policies" && path.SkipPrefix(3).String() == "id" {
			return path.Prefix(3).String(), true
		}
		return "", false
	}
	key, ok := p.keys[policyID]
	return key, ok
}

// plannedDefinition parses the definition the bundle's policy at key has after this deploy.
// It is unknown for a policy based on a policy family that this deploy changes: the backend
// computes that definition.
func (p *clusterPolicies) plannedDefinition(key string) (clusterpolicy.Definition, bool) {
	p.mu.Lock()
	defer p.mu.Unlock()
	if result, ok := p.parsed[key]; ok {
		return result.definition, result.known
	}
	var result plannedDefinition
	if text, ok := p.planned(key); ok {
		definition, err := clusterpolicy.ParseDefinition(text)
		result = plannedDefinition{definition: definition, known: err == nil}
	}
	p.parsed[key] = result
	return result.definition, result.known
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
// the read of the plan-only node for any other policy. key is the policy's key in the bundle.
func (p *clusterPolicies) definition(ctx context.Context, policyID string) (clusterpolicy.Definition, string, definitionStatus) {
	if key, ok := p.bundleKey(policyID); ok {
		definition, known := p.plannedDefinition(key)
		if !known {
			return nil, key, definitionUnknown
		}
		return definition, key, definitionKnown
	}
	if structpath.IsPureReference(policyID) {
		return nil, "", definitionUnchecked
	}
	definition, ok := p.get(ctx, policyID)
	if !ok {
		return nil, "", definitionUnchecked
	}
	return definition, "", definitionKnown
}

// prefetch reads a policy the bundle doesn't manage; its plan-only graph node calls it.
// A failed read is reported when a value is checked against the policy.
func (p *clusterPolicies) prefetch(ctx context.Context, policyID string) {
	_, _ = p.loader.Get(ctx, policyID)
}

// clusterPolicyKeys maps the ID of each cluster policy in the state to its resource key. An
// ID that several keys are bound to is left out: neither key names the policy.
func clusterPolicyKeys(state map[string]dstate.ResourceEntry) map[string]string {
	keys := make(map[string]string)
	shared := make(map[string]bool)
	for key, entry := range state {
		if !strings.HasPrefix(key, "resources.cluster_policies.") || entry.ID == "" {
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
	p.mu.Lock()
	defer p.mu.Unlock()
	if !p.reported[policyID] {
		p.reported[policyID] = true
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
	definition, key, status := p.definition(ctx, policyID)
	switch status {
	case definitionUnknown:
		// The definition this deploy leaves is the backend's to compute: report the value,
		// and the update lets the backend apply the policy again.
		return "", "", false
	case definitionUnchecked:
		return deployplan.ReasonRemoteAddition, "", true
	case definitionKnown:
	}
	// apply_policy_default_values is input-only: the remote spec never has it.
	applyDefaults, _ := structaccess.Get(spec, structpath.NewStringKey(nil, "apply_policy_default_values"))
	// Only the plan accepts any version here: config-remote-sync must still write back a
	// version picked in the UI.
	if valueType, ok := definition.ResolvesSparkVersion(applyDefaults == true); ok && relPath.String() == "spark_version" {
		return deployplan.ReasonSetByPolicy, policyReasonDetails(valueType, key, policyID), true
	}
	types := make(map[string]bool)
	backendDefault := false
	supplied := true
	_ = structwalk.Walk(remote, func(leafPath *structpath.PathNode, value any, _ *reflect.StructField) {
		if !supplied {
			return
		}
		if valueType, ok := definition.PolicyValueType(appendPath(relPath, leafPath), normalizeScalar(value), applyDefaults == true); ok {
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
// by literal ID.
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
// already, through a reference or clusterPolicyDependsOn.
func (b *DeploymentBundle) addClusterPolicyEdges(g *dagrun.Graph, plan *deployplan.Plan, policyKeys map[string]string) error {
	for _, resourceKey := range slices.Sorted(maps.Keys(plan.Plan)) {
		if plan.Plan[resourceKey].Action == deployplan.Delete {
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
			if _, inBundle := policyKeys[policyID]; inBundle {
				continue
			}
			g.AddDirectedEdge(remoteClusterPolicyPrefix+policyID, resourceKey, clusterPolicyGate)
		}
	}
	return nil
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
// this deploy: its definition from the config, with the references the plan resolved. A
// policy based on a policy family has no definition in the config; the backend computes it,
// so it is known only while the policy is unchanged, from the policy's own read.
func (b *DeploymentBundle) plannedClusterPolicyDefinition(plan *deployplan.Plan, key string) (string, bool) {
	sv, ok := b.StateCache.Load(key)
	if !ok {
		return "", false
	}
	policy, ok := sv.Value.(*compute.CreatePolicy)
	if !ok {
		return "", false
	}
	if policy.Definition != "" {
		return policy.Definition, true
	}
	entry, err := plan.ReadLockEntry(key)
	if err != nil || entry == nil {
		return "", false
	}
	unchanged := entry.Action == deployplan.Skip || entry.StateOnly
	plan.ReadUnlockEntry(key)
	if !unchanged {
		return "", false
	}
	remote, ok := b.RemoteStateCache.Load(key)
	if !ok {
		return "", false
	}
	read, ok := remote.(*compute.Policy)
	if !ok || read == nil {
		return "", false
	}
	return read.Definition, true
}
