package plantext

import (
	"strings"
	"testing"

	"github.com/databricks/cli/bundle/deployplan"
	"github.com/databricks/cli/libs/structs/structvar"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestEntryValuesPrintsValuesAsThePlanDoes(t *testing.T) {
	long := strings.Repeat("a", 200)
	entry := &deployplan.PlanEntry{
		Changes: deployplan.Changes{
			"description": {Action: deployplan.Update, Old: long + "b", New: long + "c"},
			"job_id":      {Action: deployplan.Update, Old: "123", New: "456"},
			"name":        {Action: deployplan.Update, Old: deployplan.RedactedValue, New: "x"},
		},
		NewState: &structvar.StructVarJSON{Refs: map[string]string{"job_id": "${resources.jobs.bar.id}"}},
	}

	values, err := EntryValues(entry)
	require.NoError(t, err)

	assert.Equal(t, []FieldValues{
		// A long value is cut around what differs.
		{Path: "description", Old: new(`"…aaaaaaaaaaaaaaaaaaaaaaaab"`), New: new(`"…aaaaaaaaaaaaaaaaaaaaaaaac"`)},
		// A value that deploy resolves is the reference.
		{Path: "job_id", Old: new(`"123"`), New: new(`"${resources.jobs.bar.id}"`)},
		{Path: "name", Hidden: true},
	}, values)
}
