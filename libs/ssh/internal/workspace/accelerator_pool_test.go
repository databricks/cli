package workspace

import (
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestAcceleratorPoolFromRun(t *testing.T) {
	tests := []struct {
		name    string
		body    string
		want    string
		wantErr bool
	}{
		{
			name: "pool reported",
			body: `{"tasks":[{"task_key":"start_ssh_server","compute":{"accelerator_pool_id":"pool-1"}}]}`,
			want: "pool-1",
		},
		{
			name: "pool absent",
			body: `{"tasks":[{"task_key":"start_ssh_server","compute":{"hardware_accelerator":"GPU_1xA10"}}]}`,
		},
		{
			name: "different pool",
			body: `{"tasks":[{"task_key":"start_ssh_server","compute":{"accelerator_pool_id":"pool-2"}}]}`,
			want: "pool-2",
		},
		{
			name: "pool on another task is not read",
			body: `{"tasks":[{"task_key":"other","compute":{"accelerator_pool_id":"pool-1"}},{"task_key":"start_ssh_server"}]}`,
		},
		{
			name:    "no tasks",
			body:    `{"run_id":42,"tasks":[]}`,
			wantErr: true,
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got, err := acceleratorPoolFromRun([]byte(tt.body), SSHServerTaskKey)
			if tt.wantErr {
				require.Error(t, err)
				return
			}
			require.NoError(t, err)
			assert.Equal(t, tt.want, got)
		})
	}
}
