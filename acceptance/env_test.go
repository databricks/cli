package acceptance_test

import (
	"testing"

	"github.com/stretchr/testify/assert"
)

func TestBuildTestEnv(t *testing.T) {
	tests := []struct {
		name      string
		configEnv map[string]string
		customEnv []string
		want      []string
	}{
		{
			name:      "empty matrix value pins recording off",
			customEnv: []string{"DMS="},
			want:      []string{"DMS=", "DATABRICKS_BUNDLE_DEPLOYMENT_HISTORY=false"},
		},
		{
			name:      "true passes through",
			customEnv: []string{"DMS=true"},
			want:      []string{"DMS=true", "DATABRICKS_BUNDLE_DEPLOYMENT_HISTORY=true"},
		},
		{
			name:      "non-empty values pass through as is",
			customEnv: []string{"DMS=false"},
			want:      []string{"DMS=false", "DATABRICKS_BUNDLE_DEPLOYMENT_HISTORY=false"},
		},
		{
			name:      "empty matrix value keeps the ask-the-workspace path",
			configEnv: map[string]string{"DATABRICKS_BUNDLE_DEPLOYMENT_HISTORY": ""},
			customEnv: []string{"DMS="},
			want:      []string{"DATABRICKS_BUNDLE_DEPLOYMENT_HISTORY=", "DMS="},
		},
		{
			name:      "variable set by the test wins over the matrix",
			configEnv: map[string]string{"DATABRICKS_BUNDLE_DEPLOYMENT_HISTORY": "false"},
			customEnv: []string{"DMS=true"},
			want:      []string{"DATABRICKS_BUNDLE_DEPLOYMENT_HISTORY=false", "DMS=true"},
		},
		{
			name:      "non-alias keys are kept in order",
			configEnv: map[string]string{"B_VAR": "b", "A_VAR": "a"},
			customEnv: []string{"READPLAN=1"},
			want:      []string{"A_VAR=a", "B_VAR=b", "READPLAN=1"},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			assert.Equal(t, tt.want, buildTestEnv(tt.configEnv, tt.customEnv))
		})
	}
}
