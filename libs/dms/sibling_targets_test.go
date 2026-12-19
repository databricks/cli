package dms

import (
	"testing"

	"github.com/stretchr/testify/assert"
)

func TestMergeSiblingTargets(t *testing.T) {
	stored := []SiblingTarget{
		{TargetName: "dev", DeploymentID: "1"},
		{TargetName: "prod", DeploymentID: "2"},
		{TargetName: "staging", DeploymentID: "3"},
	}
	lookups := []SiblingLookup{
		// Found: replaces the stored entry.
		{Target: SiblingTarget{TargetName: "staging", DeploymentID: "4"}},
		// Unknown with a stored entry: the stored entry stays.
		{Target: SiblingTarget{TargetName: "prod"}, Unknown: true},
		// Unknown without a stored entry: left out.
		{Target: SiblingTarget{TargetName: "custom"}, Unknown: true},
		{Target: SiblingTarget{TargetName: "other", WorkspaceHost: "other.example.com", WorkspaceID: 5}},
	}

	// dev has no lookup, as when it was deleted or is no longer deployed, so it is dropped.
	assert.Equal(t, []SiblingTarget{
		{TargetName: "other", WorkspaceHost: "other.example.com", WorkspaceID: 5},
		{TargetName: "prod", DeploymentID: "2"},
		{TargetName: "staging", DeploymentID: "4"},
	}, MergeSiblingTargets(stored, lookups))
}

func TestMergeSiblingTargetsWithNothingFoundIsEmpty(t *testing.T) {
	assert.Empty(t, MergeSiblingTargets(nil, []SiblingLookup{{Target: SiblingTarget{TargetName: "dev"}, Unknown: true}}))
}
