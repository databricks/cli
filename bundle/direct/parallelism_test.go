package direct

import (
	"testing"

	bundleenv "github.com/databricks/cli/bundle/env"
	"github.com/databricks/cli/libs/env"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestParallelism(t *testing.T) {
	tests := []struct {
		name    string
		value   string
		set     bool
		want    int
		wantErr string
	}{
		{
			name: "unset",
			want: defaultParallelism,
		},
		{
			name:  "one",
			value: "1",
			set:   true,
			want:  1,
		},
		{
			name:  "above default",
			value: "32",
			set:   true,
			want:  32,
		},
		{
			name:    "zero",
			value:   "0",
			set:     true,
			wantErr: `invalid DATABRICKS_BUNDLE_ENGINE_PARALLELISM="0": expected a positive integer`,
		},
		{
			name:    "negative",
			value:   "-3",
			set:     true,
			wantErr: `invalid DATABRICKS_BUNDLE_ENGINE_PARALLELISM="-3": expected a positive integer`,
		},
		{
			name:    "not a number",
			value:   "ten",
			set:     true,
			wantErr: `invalid DATABRICKS_BUNDLE_ENGINE_PARALLELISM="ten": expected a positive integer`,
		},
		{
			name:    "empty",
			value:   "",
			set:     true,
			wantErr: `invalid DATABRICKS_BUNDLE_ENGINE_PARALLELISM="": expected a positive integer`,
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			// An isolated environment, so a value exported in the shell doesn't leak into "unset".
			ctx := env.WithEnv(t.Context(), map[string]string{})
			if tc.set {
				ctx = env.Set(ctx, bundleenv.EngineParallelismVariable, tc.value)
			}

			got, err := Parallelism(ctx)
			if tc.wantErr != "" {
				require.EqualError(t, err, tc.wantErr)
				return
			}
			require.NoError(t, err)
			assert.Equal(t, tc.want, got)
		})
	}
}
