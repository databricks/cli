package direct

import (
	"testing"

	"github.com/databricks/cli/bundle/config"
	"github.com/databricks/cli/bundle/deployplan"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

var testLegacyTexts = []config.LegacyNumberText{
	{Text: "007", Legacy: []string{"7"}},
	{Text: "3.10", Legacy: []string{"3.1"}},
	{Text: "2.50", Legacy: []string{"2.5"}},
}

func TestCheckLegacyNumberChangesIdentity(t *testing.T) {
	changes := deployplan.Changes{
		// The development-mode prefix is added by a mutator; the number is still in the value.
		"name":        {Action: deployplan.Recreate, Old: "dev_u_7", New: "dev_u_007"},
		"catalog":     {Action: deployplan.Update, ChangesID: true, Old: "c7", New: "c007"},
		"description": {Action: deployplan.Update, Old: "v7", New: "v007"},
		"real":        {Action: deployplan.Recreate, Old: "a", New: "b"},
		// Trigger values are decided for the whole map: with another trigger changed, the run fires.
		"lifecycle.triggers_state.on_value_change['${var.ver}']": {Action: deployplan.Recreate, Old: "3.1", New: "3.10"},
	}
	diags := checkLegacyNumberChanges("resources.schemas.s", testLegacyTexts, nil, nil, changes)
	require.Len(t, diags, 2)
	assert.Equal(t, "resources.schemas.s: an unquoted number would rename the deployed resource", diags[0].Summary)
	assert.Equal(t, "resources.schemas.s: an unquoted number would recreate the deployed resource", diags[1].Summary)
}

func TestLegacyEqualMaps(t *testing.T) {
	for _, tc := range []struct {
		name           string
		saved, current map[string]string
		equal          bool
	}{
		{"variable and literal", map[string]string{"${var.ver}": "3.1", "2.5": "2.5"}, map[string]string{"${var.ver}": "3.10", "2.50": "2.50"}, true},
		{"unchanged", map[string]string{"x": "1"}, map[string]string{"x": "1"}, true},
		// A literal that really changed must fire, though neither side has the other key.
		{"literal edit", map[string]string{"2.5": "2.5"}, map[string]string{"3.10": "3.10"}, false},
		{"real value change", map[string]string{"${var.ver}": "3.1"}, map[string]string{"${var.ver}": "3.11"}, false},
		{"added trigger", map[string]string{"${var.ver}": "3.1"}, map[string]string{"${var.ver}": "3.10", "x": "1"}, false},
		// Two expressions cannot both match one saved key.
		{"one saved key for two", map[string]string{"2.5": "2.5", "y": "1"}, map[string]string{"2.50": "2.50", "2.5": "2.5"}, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			assert.Equal(t, tc.equal, legacyEqualMaps(tc.saved, tc.current, testLegacyTexts))
		})
	}
}
