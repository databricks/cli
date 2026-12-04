package sdkgo

import (
	"maps"
	"slices"
	"testing"

	"github.com/databricks/cli/libs/env"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestUseModular(t *testing.T) {
	testCases := []struct {
		name     string
		value    string
		group    string
		defaults map[string]bool
		want     bool
		wantLog  string
		wantErr  string
	}{
		{
			name:    "unset",
			group:   "jobs",
			want:    false,
			wantLog: "Using the legacy Go SDK for jobs commands",
		},
		{
			name:     "unset uses the default table",
			group:    "jobs",
			defaults: map[string]bool{"jobs": true},
			want:     true,
			wantLog:  "Using the modular Go SDK for jobs commands",
		},
		{
			name:     "unset for a group not in the default table",
			group:    "clusters",
			defaults: map[string]bool{"jobs": true},
			want:     false,
			wantLog:  "Using the legacy Go SDK for clusters commands",
		},
		{
			name:     "legacy overrides the default table",
			value:    "legacy",
			group:    "jobs",
			defaults: map[string]bool{"jobs": true},
			want:     false,
			wantLog:  "Using the legacy Go SDK for jobs commands",
		},
		{
			name:    "modular",
			value:   "modular",
			group:   "clusters",
			want:    true,
			wantLog: "Using the modular Go SDK for clusters commands",
		},
		{
			name:    "invalid value",
			value:   "new",
			group:   "jobs",
			wantErr: `invalid value "new" for DATABRICKS_CLI_GO_SDK: valid values are "legacy" and "modular", or unset for the default of each command`,
		},
	}
	for _, tc := range testCases {
		t.Run(tc.name, func(t *testing.T) {
			ctx, logs := captureLogs(env.Set(t.Context(), EnvVar, tc.value))
			got, err := useModular(ctx, tc.group, tc.defaults)
			if tc.wantErr != "" {
				assert.EqualError(t, err, tc.wantErr)
				return
			}
			require.NoError(t, err)
			assert.Equal(t, tc.want, got)
			assert.Contains(t, logs.String(), tc.wantLog)
		})
	}
}

func TestUseModularUsesDefaultTable(t *testing.T) {
	ctx := env.Set(t.Context(), EnvVar, "")
	groups := slices.Collect(maps.Keys(modularByDefault))
	for _, group := range append(groups, "not-a-group") {
		got, err := UseModular(ctx, group)
		require.NoError(t, err)
		assert.Equal(t, modularByDefault[group], got, group)
	}
}
