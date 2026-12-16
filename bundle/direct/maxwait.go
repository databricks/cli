package direct

import (
	"context"
	"fmt"
	"strconv"
	"strings"
	"time"

	"github.com/databricks/cli/bundle/direct/dresources"
	bundleenv "github.com/databricks/cli/bundle/env"
	"github.com/databricks/cli/libs/dagrun"
)

// maxWaitUnset means "no cap configured", which must stay distinguishable from an explicit
// 0 ("do not wait at all").
const maxWaitUnset = dresources.MaxWaitUnset

// resourceMaxWait returns the cap on waiting for a resource to reach its target state, or
// maxWaitUnset when the environment variable is absent. Unlike the retry interval, a malformed
// value is an error rather than a silent fallback: ignoring a typo would restore the
// multi-hour default wait that the user was trying to shorten.
func resourceMaxWait(ctx context.Context) (time.Duration, error) {
	v, ok := bundleenv.ResourceMaxWait(ctx)
	if !ok {
		return maxWaitUnset, nil
	}
	seconds, err := strconv.Atoi(v)
	if err != nil || seconds < 0 {
		return maxWaitUnset, fmt.Errorf("invalid %s=%q: expected a non-negative number of seconds", bundleenv.ResourceMaxWaitVariable, v)
	}
	return time.Duration(seconds) * time.Second, nil
}

// hasBlockingDependents reports whether any node that runs after resourceKey needs it to have
// reached its target state.
//
// Child nodes (.permissions, .grants) are excluded: they reference nothing but the parent's id
// (see PrepareGrantsInputConfig and PreparePermissionsInputConfig), which DoCreate returns
// before the wait even starts, so they attach to a resource that exists but is not yet
// provisioned. Only a 4-segment key can have a 3-segment resource key as its prefix, so the
// prefix test cannot match a sibling.
func hasBlockingDependents(g *dagrun.Graph, resourceKey string) bool {
	for _, edge := range g.Adj[resourceKey] {
		if !strings.HasPrefix(edge.To, resourceKey+".") {
			return true
		}
	}
	return false
}

// waitCapped runs wait under maxWait; see dresources.WaitCapped.
func waitCapped[T any](ctx context.Context, maxWait time.Duration, description string, wait func(context.Context) (T, error)) (T, error) {
	return dresources.WaitCapped(ctx, maxWait, description, wait)
}
