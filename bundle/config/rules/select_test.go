package rules_test

import (
	"testing"

	"github.com/databricks/cli/bundle"
	"github.com/databricks/cli/bundle/config/rules"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestSelectUsedIsRecordedWithSelectors(t *testing.T) {
	b := &bundle.Bundle{}
	b.Select = []string{"my_job"}
	diags := rules.Select(t.Context(), b)
	require.NoError(t, diags.Error())
	assert.True(t, b.Telemetry.SelectUsed)
}

// The flag is left unset when --select is not used, so bundles that never select keep the metric
// out of their telemetry.
func TestSelectUsedIsLeftUnsetWithoutSelectors(t *testing.T) {
	b := &bundle.Bundle{}
	diags := rules.Select(t.Context(), b)
	require.NoError(t, diags.Error())
	assert.False(t, b.Telemetry.SelectUsed)
}
