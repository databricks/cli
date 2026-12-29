package direct

import (
	"context"
	"errors"
	"reflect"
	"strings"
	"sync"

	"github.com/databricks/cli/bundle/deployplan"
	"github.com/databricks/cli/bundle/direct/dresources"
	"github.com/databricks/cli/bundle/direct/dstate"
	"github.com/databricks/cli/libs/clusterpolicy"
	"github.com/databricks/cli/libs/diag"
	"github.com/databricks/cli/libs/httptransport"
	"github.com/databricks/cli/libs/logdiag"
	"github.com/databricks/cli/libs/structs/structaccess"
	"github.com/databricks/cli/libs/structs/structpath"
	"github.com/databricks/cli/libs/structs/structwalk"
)

// clusterPolicyGate is the gate of the ignore_remote_additions rules on cluster specs.
const clusterPolicyGate = "policy_id"

// clusterPolicies reads the policies a plan checks remote-only cluster values against, and
// warns about a failed read once per policy when warn is set. keys maps the ID of each
// policy the bundle manages to its resource key, for ReasonDetails.
type clusterPolicies struct {
	loader   *clusterpolicy.Loader
	warn     bool
	keys     map[string]string
	mu       sync.Mutex
	reported map[string]bool
}

func newClusterPolicies(loader *clusterpolicy.Loader, warn bool, keys map[string]string) *clusterPolicies {
	return &clusterPolicies{loader: loader, warn: warn, keys: keys, reported: make(map[string]bool)}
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
// backend defaults), the policy's name in the bundle if it has one, and its ID.
func (p *clusterPolicies) policyReasonDetails(valueType, policyID string) string {
	parts := []string{"policy"}
	if valueType != "" {
		parts = append(parts, valueType)
	}
	if key, ok := p.keys[policyID]; ok {
		parts = append(parts, "key="+strings.TrimPrefix(key, "resources.cluster_policies."))
	}
	parts = append(parts, "id="+policyID)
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
// on a policy by rule. relPath is the value's path relative to the spec.
//
// The value is skipped as ReasonSetByPolicy only when every leaf of it is supplied by the policy
// or is a backend default of the resource or of rule, as in a custom_tags map with both a
// policy tag and the tag the backend adds to single-node clusters. Anything else is drift, such
// as a value left behind by a policy element that was removed since: the update sends the spec
// as configured, which drops it, and the backend applies the current policy again. When the
// policy cannot be read, the value is skipped as remote_addition, as it was before policies
// were read.
func (p *clusterPolicies) classifyPolicyAddition(ctx context.Context, cfg *dresources.ResourceLifecycleConfig, rule dresources.RemoteAdditionRule, policyID string, spec any, path, relPath *structpath.PathNode, remote any) (reason, details string, ok bool) {
	// A policy installs its libraries on the clusters that use it, but lists them outside its
	// definition, so the definition cannot tell them from libraries a job run installed.
	if key, ok := relPath.Prefix(1).StringKey(); ok && key == "libraries" {
		return deployplan.ReasonRemoteAddition, "", true
	}
	// A policy this deploy creates has no ID yet: the reference is resolved at apply time.
	if structpath.IsPureReference(policyID) {
		return deployplan.ReasonRemoteAddition, "", true
	}
	definition, ok := p.get(ctx, policyID)
	if !ok {
		return deployplan.ReasonRemoteAddition, "", true
	}
	// apply_policy_default_values is input-only: the remote spec never has it.
	applyDefaults, _ := structaccess.Get(spec, structpath.NewStringKey(nil, "apply_policy_default_values"))
	// Only the plan accepts any version here: config-remote-sync must still write back a
	// version picked in the UI.
	if valueType, ok := definition.ResolvesSparkVersion(applyDefaults == true); ok && relPath.String() == "spark_version" {
		return deployplan.ReasonSetByPolicy, p.policyReasonDetails(valueType, policyID), true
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
		supplied = cfg.IsBackendDefault(appendPath(path, leafPath), value) || rule.IsBackendDefault(appendPath(relPath, leafPath), value)
	})
	if !supplied {
		return "", "", false
	}
	if len(types) == 1 && !backendDefault {
		for valueType := range types {
			return deployplan.ReasonSetByPolicy, p.policyReasonDetails(valueType, policyID), true
		}
	}
	return deployplan.ReasonSetByPolicy, p.policyReasonDetails("", policyID), true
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
