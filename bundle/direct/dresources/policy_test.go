package dresources

import (
	"testing"

	"github.com/databricks/cli/bundle/config/resources"
	"github.com/databricks/cli/bundle/deployplan"
	"github.com/databricks/databricks-sdk-go/apierr"
	"github.com/databricks/databricks-sdk-go/service/catalog"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestParsePolicyID(t *testing.T) {
	onSecurableType, onSecurableFullname, name, err := resources.ParsePolicyID("SCHEMA,main.default,my_policy")
	require.NoError(t, err)
	assert.Equal(t, "SCHEMA", onSecurableType)
	assert.Equal(t, "main.default", onSecurableFullname)
	assert.Equal(t, "my_policy", name)

	for _, id := range []string{"", "SCHEMA,main.default", "SCHEMA,,my_policy", "SCHEMA,main.default,my_policy,extra"} {
		_, _, _, err := resources.ParsePolicyID(id)
		assert.Error(t, err, "id=%q", id)
	}
}

func TestPolicyPrepareStateDropsOutputOnlyFields(t *testing.T) {
	input := &resources.Policy{
		Name:         "my_policy",
		Comment:      "comment",
		Id:           "uuid",
		CreatedAt:    1,
		CreatedBy:    "someone",
		UpdatedAt:    2,
		UpdatedBy:    "someone",
		GovernedTags: []catalog.GovernedTagReference{{TagKey: "pii"}},
	}
	state := (&ResourcePolicy{}).PrepareState(input)
	assert.Equal(t, &catalog.PolicyInfo{Name: "my_policy", Comment: "comment"}, state)
	// The input config itself is left alone.
	assert.Equal(t, "uuid", input.Id)
}

func testServicePolicy(name string) *catalog.PolicyInfo {
	return &catalog.PolicyInfo{
		Name:                name,
		OnSecurableType:     catalog.SecurableTypeSchema,
		OnSecurableFullname: "main.default",
		ForSecurableType:    catalog.SecurableTypeModelService,
		PolicyType:          catalog.PolicyTypePolicyTypeService,
		ToPrincipals:        []string{"account users"},
		Comment:             "initial",
		Service: &catalog.ServiceOptions{
			Mode:   catalog.ServiceOptionsModeLog,
			Phases: []catalog.ServiceOptionsExecutionPhase{catalog.ServiceOptionsExecutionPhasePreCall},
		},
	}
}

func TestPolicyRename(t *testing.T) {
	_, client := setupTestServerClient(t)
	r := (&ResourcePolicy{}).New(client)
	ctx := t.Context()

	config := testServicePolicy("old_name")
	oldID, _, err := r.DoCreate(ctx, config)
	require.NoError(t, err)

	config.Name = "new_name"
	newID, remote, err := r.DoUpdateWithID(ctx, oldID, config, &deployplan.PlanEntry{})
	require.NoError(t, err)
	assert.Equal(t, "SCHEMA,main.default,new_name", newID)
	assert.Equal(t, "new_name", remote.Name)

	_, err = r.DoRead(ctx, oldID)
	assert.True(t, apierr.IsMissing(err), "old name still readable: %v", err)
	_, err = r.DoRead(ctx, newID)
	require.NoError(t, err)
}
