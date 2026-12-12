package dresources

import (
	"context"
	"errors"
	"fmt"
	"strings"

	"github.com/databricks/databricks-sdk-go/apierr"
)

// A job or pipeline create request under deployment history (DMS) carries
// deployment.deployment_id and deployment.version_id. The deployment id is the object id of the
// bundle's state node, so another bundle, even a clone of the same source deployed by the same
// user, has another one; the version id is unique within the deployment, so the pair names this
// deploy. Neither the job nor the pipeline name is unique, so a create whose response was lost is
// recovered by finding the resource with that name and this pair. Without DMS there is no such
// mark, and the create error is returned as before.

// deploymentStamp is the deployment and version a job or pipeline was created or last updated by.
type deploymentStamp struct {
	deploymentID string
	versionID    string
}

func (s deploymentStamp) complete() bool {
	return s.deploymentID != "" && s.versionID != ""
}

// errAmbiguousDeployment is returned by a lookup that finds more than one resource with the name and
// stamp it looks for, so it cannot tell which one the failed request created.
var errAmbiguousDeployment = errors.New("more than one resource has this name and deployment version")

// findStamped returns the one candidate whose stamp is want, apierr.ErrNotFound if there is none,
// and errAmbiguousDeployment if there are several.
func findStamped[T any](candidates []*T, stamp func(*T) deploymentStamp, want deploymentStamp) (*T, error) {
	var found *T
	for _, c := range candidates {
		if stamp(c) != want {
			continue
		}
		if found != nil {
			return nil, errAmbiguousDeployment
		}
		found = c
	}
	if found == nil {
		return nil, apierr.ErrNotFound
	}
	return found, nil
}

// plannedNames counts, per resource type, the names of the jobs and pipelines this deploy creates
// or updates. Those are the only ones that carry this deploy's version, so a name they share is
// the one case where the stamp does not tell this resource from another of the bundle's.
type plannedNames struct {
	counts map[string]int
	// unknown holds the resource types with a name that was not resolved when the plan was made.
	unknown map[string]bool
}

type plannedNamesKey struct{}

// PlannedNames collects the names for [WithPlannedNames].
type PlannedNames struct {
	names plannedNames
}

func NewPlannedNames() *PlannedNames {
	return &PlannedNames{names: plannedNames{counts: map[string]int{}, unknown: map[string]bool{}}}
}

// Add records a resource of resourceType that this deploy creates or updates. resolved is false
// when its name holds a reference that is resolved during the deploy.
func (p *PlannedNames) Add(resourceType, name string, resolved bool) {
	if !resolved {
		p.names.unknown[resourceType] = true
		return
	}
	p.names.counts[resourceType+"\x00"+name]++
}

// WithPlannedNames attaches the names of the jobs and pipelines in this deploy's plan, which create
// recovery needs to tell them apart. Without it, jobs and pipelines do not recover.
func WithPlannedNames(ctx context.Context, p *PlannedNames) context.Context {
	return context.WithValue(ctx, plannedNamesKey{}, p.names)
}

// nameUniqueInDeploy reports whether name is used by one resource of resourceType in this deploy.
func nameUniqueInDeploy(ctx context.Context, resourceType, name string) bool {
	names, ok := ctx.Value(plannedNamesKey{}).(plannedNames)
	if !ok || names.unknown[resourceType] {
		return false
	}
	return names.counts[resourceType+"\x00"+name] == 1
}

// canRecoverByStamp reports whether a failed create of a resourceType named name with stamp can be
// recovered: the request carries a complete stamp and no other resource of the deploy shares the
// name.
func canRecoverByStamp(ctx context.Context, resourceType, name string, stamp deploymentStamp) bool {
	if !stamp.complete() {
		return false
	}
	return nameUniqueInDeploy(ctx, resourceType, name)
}

// pipelineNameFilter returns the pipelines list filter that selects pipelines named name, or false
// if name holds a quote, which the filter syntax cannot express. LIKE also treats _ and % as
// wildcards, so the filter may select more pipelines; the caller compares the names.
func pipelineNameFilter(name string) (string, bool) {
	if strings.ContainsAny(name, `'\`) {
		return "", false
	}
	return fmt.Sprintf("name LIKE '%s'", name), true
}
