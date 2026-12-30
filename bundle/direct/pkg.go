package direct

import (
	"context"
	"fmt"
	"reflect"
	"sync"
	"time"

	"github.com/databricks/cli/bundle/deployplan"
	"github.com/databricks/cli/bundle/direct/dresources"
	"github.com/databricks/cli/bundle/direct/dstate"
	"github.com/databricks/cli/bundle/statemgmt/resourcestate"
	"github.com/databricks/cli/libs/clusterpolicy"
	"github.com/databricks/cli/libs/dms"
	"github.com/databricks/cli/libs/structs/structvar"
)

// How many resources are planned and applied at once, unless DATABRICKS_BUNDLE_ENGINE_PARALLELISM is set (see Parallelism)
const defaultParallelism = 10

// DeploymentUnit holds state + adapter (implementation) for a single resource
type DeploymentUnit struct {
	// Resource identifier: "resources.jobs.foo" or "resources.jobs.foo.permissions"
	ResourceKey string

	// Implementation for this resource; all deployments from the same group share the adapter
	Adapter *dresources.Adapter

	// Planned ActionType
	ActionType deployplan.ActionType

	// Remote state (pointer to adapter.RemoteType()) or nil if remote state was not fetched yet.
	// Remote state will be eagerly populated by (withRefresh) DoCreate/DoUpdate/WaitForCreate/WaitForUpdate.
	// If the resource does not implement withRefresh variants of those methods, remoteState remains nil and
	// will be populated lazily by calling DoRead().
	RemoteState any

	// DependsOn lists resources this resource depends on (persisted in state).
	DependsOn []deployplan.DependsOnEntry

	// MaxWait caps how long to wait for this resource to reach its target state. Must be set
	// to maxWaitUnset to fall back to the resource's own timeout: the zero value is a valid
	// cap meaning "do not wait at all". See resourceMaxWait and unitMaxWait.
	MaxWait time.Duration

	// createNotWaited is set by Create when MaxWait skipped or cut short a wait of the create.
	createNotWaited bool
	recreateDeleted bool
}

// DeploymentBundle holds everything needed to deploy a bundle
type DeploymentBundle struct {
	StateDB          dstate.DeploymentState
	Adapters         map[string]*dresources.Adapter
	Plan             *deployplan.Plan
	RemoteStateCache sync.Map
	StateCache       structvar.Cache

	// ClusterPolicies caches the cluster policies CalculatePlan read from the workspace, the
	// ones the bundle doesn't manage, so that later steps of the same command
	// (config-remote-sync) don't read them again. The plan checks the bundle's own policies
	// against their planned definitions, so config-remote-sync reads those itself.
	ClusterPolicies *clusterpolicy.Loader

	// SkipClusterPolicyWarnings stops CalculatePlan from warning about a cluster policy it
	// cannot read, for a caller that reports the failure itself.
	SkipClusterPolicyWarnings bool

	// refTypes maps a resource key to the type of the resource each of its pure-reference
	// fields references, recorded before resolveReferences drops them (see addParentMoves).
	refTypes sync.Map

	// DeployDurations maps a resource key to the time.Duration its operation took.
	// Only completed operations are recorded; state-only deletes are excluded.
	// Apply runs nodes in parallel, hence the sync.Map.
	DeployDurations sync.Map

	// CreatedNotWaited holds the keys of the resources in DeployDurations whose create or
	// recreate returned without finishing its wait, because DATABRICKS_BUNDLE_RESOURCE_MAX_WAIT
	// skipped or cut it short.
	CreatedNotWaited sync.Map

	// HistoryAutoEnrolled is set when this command records deployment history only because the
	// workspace is enrolled by default, not because the bundle or the environment asked for it.
	// The plan then sets deployment.deployment_id on a job or pipeline that lacks it only along
	// with another change to that resource.
	HistoryAutoEnrolled bool

	// SiblingTargets delivers the lookups of the bundle's other targets, which deploy records on
	// the deployment. It is nil when the command does not record them.
	SiblingTargets <-chan []dms.SiblingLookup
	// StoredSiblingTargets is the list read with the deployment at startup.
	StoredSiblingTargets []dms.SiblingTarget
	// SiblingTargetsRead indicates whether that startup read got the list: false when the read failed or
	// the list didn't decode, so that the deploy leaves the stored list as it is.
	SiblingTargetsRead bool
}

// SetRemoteState updates the remote state with type validation and marks as fresh.
// If remoteState is nil, no action is taken.
// If remoteState is not nil, it must match the expected RemoteType.
func (d *DeploymentUnit) SetRemoteState(remoteState any) error {
	if remoteState == nil {
		return nil
	}

	actualType := reflect.TypeOf(remoteState)
	remoteType := d.Adapter.RemoteType()
	if actualType != remoteType {
		return fmt.Errorf("internal error: remote state type mismatch: expected %s, got %s", remoteType, actualType)
	}

	d.RemoteState = remoteState
	return nil
}

// ExportState exports the current deployment state as a resource map.
// StateDB must already be open for read before calling this function.
func (b *DeploymentBundle) ExportState(ctx context.Context) resourcestate.ExportedResourcesMap {
	b.StateDB.AssertOpenedForRead()
	return b.StateDB.ExportState(ctx)
}
