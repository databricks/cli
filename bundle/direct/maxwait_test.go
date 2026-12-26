package direct

import (
	"context"
	"testing"
	"time"

	bundleenv "github.com/databricks/cli/bundle/env"
	"github.com/databricks/cli/libs/dagrun"
	"github.com/databricks/cli/libs/env"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestResourceMaxWait(t *testing.T) {
	tests := []struct {
		name    string
		value   string
		set     bool
		want    time.Duration
		wantErr string
	}{
		{name: "unset", want: maxWaitUnset},
		{name: "seconds", value: "90", set: true, want: 90 * time.Second},
		{name: "zero does not wait", value: "0", set: true, want: 0},
		{name: "typo", value: "6O", set: true, wantErr: `invalid DATABRICKS_BUNDLE_RESOURCE_MAX_WAIT="6O"`},
		{name: "negative", value: "-5", set: true, wantErr: `invalid DATABRICKS_BUNDLE_RESOURCE_MAX_WAIT="-5"`},
		{name: "duration syntax is not accepted", value: "1m", set: true, wantErr: `invalid DATABRICKS_BUNDLE_RESOURCE_MAX_WAIT="1m"`},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			ctx := t.Context()
			if tc.set {
				ctx = env.Set(ctx, bundleenv.ResourceMaxWaitVariable, tc.value)
			}

			got, err := resourceMaxWait(ctx)
			if tc.wantErr != "" {
				require.ErrorContains(t, err, tc.wantErr)
				return
			}
			require.NoError(t, err)
			assert.Equal(t, tc.want, got)
		})
	}
}

// waitForCtx blocks until the context is done and reports its error, standing in for a wait
// that never observes its resource becoming ready.
func waitForCtx(ctx context.Context) (struct{}, error) {
	<-ctx.Done()
	return struct{}{}, ctx.Err()
}

func TestHasBlockingDependents(t *testing.T) {
	const index = "resources.vector_search_indexes.foo"

	tests := []struct {
		name  string
		edges []string
		want  bool
	}{
		{name: "no dependents", want: false},
		{name: "grants child does not block", edges: []string{index + ".grants"}, want: false},
		{name: "permissions child does not block", edges: []string{index + ".permissions"}, want: false},
		{name: "another resource blocks", edges: []string{"resources.jobs.bar"}, want: true},
		{
			name:  "child and resource together",
			edges: []string{index + ".grants", "resources.jobs.bar"},
			want:  true,
		},
		{
			// A sibling sharing a name prefix is not a child, so it must still block.
			name:  "name-prefixed sibling blocks",
			edges: []string{"resources.vector_search_indexes.foobar"},
			want:  true,
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			g := dagrun.NewGraph()
			g.AddNode(index)
			for _, to := range tc.edges {
				g.AddDirectedEdge(index, to, "label")
			}
			assert.Equal(t, tc.want, hasBlockingDependents(g, index))
		})
	}
}
