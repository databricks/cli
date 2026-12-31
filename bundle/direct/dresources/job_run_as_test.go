package dresources

import (
	"testing"

	"github.com/databricks/cli/libs/structs/structpath"
	"github.com/databricks/databricks-sdk-go/service/jobs"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestJobKeepsRemoteFieldOnUpdate(t *testing.T) {
	runAsUserName, err := structpath.ParsePath("run_as_user_name")
	require.NoError(t, err)
	creatorUserName, err := structpath.ParsePath("creator_user_name")
	require.NoError(t, err)

	tests := []struct {
		name               string
		path               *structpath.PathNode
		runAs              *jobs.JobRunAs
		remoteRunAs        *jobs.JobRunAs
		remoteRunAsUser    string
		managesPermissions bool
		want               bool
	}{
		{
			name:            "no run_as, runs as its creator",
			path:            runAsUserName,
			remoteRunAsUser: "creator@example.test",
			want:            true,
		},
		{
			name:               "no run_as, permissions may change the owner",
			path:               runAsUserName,
			remoteRunAsUser:    "creator@example.test",
			managesPermissions: true,
		},
		{
			name:            "no run_as, owner is not the creator",
			path:            runAsUserName,
			remoteRunAsUser: "owner@example.test",
		},
		{
			name:            "no run_as, remote run_as set out of band",
			path:            runAsUserName,
			remoteRunAs:     &jobs.JobRunAs{UserName: "creator@example.test"},
			remoteRunAsUser: "creator@example.test",
		},
		{
			name:               "run_as names the principal it runs as",
			path:               runAsUserName,
			runAs:              &jobs.JobRunAs{ServicePrincipalName: "sp"},
			remoteRunAsUser:    "sp",
			managesPermissions: true,
			want:               true,
		},
		{
			name:            "run_as names another principal",
			path:            runAsUserName,
			runAs:           &jobs.JobRunAs{UserName: "other@example.test"},
			remoteRunAsUser: "creator@example.test",
		},
		{
			name:            "run_as is an unresolved reference",
			path:            runAsUserName,
			runAs:           &jobs.JobRunAs{UserName: "${resources.jobs.x.creator_user_name}"},
			remoteRunAsUser: "creator@example.test",
		},
		{
			name:            "run_as names a group",
			path:            runAsUserName,
			runAs:           &jobs.JobRunAs{GroupName: "creator@example.test"},
			remoteRunAsUser: "creator@example.test",
		},
		{
			name:            "another field",
			path:            creatorUserName,
			remoteRunAsUser: "creator@example.test",
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			newState := &jobs.JobSettings{RunAs: tt.runAs}
			remote := &JobRemote{
				RunAs:           tt.remoteRunAs,
				CreatorUserName: "creator@example.test",
				RunAsUserName:   tt.remoteRunAsUser,
			}
			got := (*ResourceJob)(nil).KeepsRemoteFieldOnUpdate(tt.path, newState, remote, tt.managesPermissions)
			assert.Equal(t, tt.want, got)
		})
	}
}
