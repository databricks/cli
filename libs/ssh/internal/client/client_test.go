package client_test

import (
	"fmt"
	"os"
	"regexp"
	"strings"
	"testing"
	"time"

	"github.com/databricks/cli/libs/ssh/internal/client"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestValidate(t *testing.T) {
	tests := []struct {
		name    string
		opts    client.ClientOptions
		wantErr string
	}{
		{
			name:    "no cluster or connection name",
			opts:    client.ClientOptions{},
			wantErr: "please provide --cluster flag with the cluster ID, or --name flag with the connection name (for serverless compute)",
		},
		{
			name: "proxy mode skips cluster/name check",
			opts: client.ClientOptions{ProxyMode: true},
		},
		{
			name: "cluster ID only",
			opts: client.ClientOptions{ClusterID: "abc-123"},
		},
		{
			name:    "accelerator without connection name",
			opts:    client.ClientOptions{ClusterID: "abc-123", Accelerator: "GPU_1xA10"},
			wantErr: "--accelerator flag can only be used with serverless compute (--name flag)",
		},
		{
			name: "connection name without accelerator",
			opts: client.ClientOptions{ConnectionName: "my-conn"},
		},
		{
			name:    "invalid connection name characters",
			opts:    client.ClientOptions{ConnectionName: "my conn!", Accelerator: "GPU_1xA10"},
			wantErr: `connection name "my conn!" must consist of letters, numbers, dashes, and underscores`,
		},
		{
			name:    "connection name with leading dash",
			opts:    client.ClientOptions{ConnectionName: "-my-conn", Accelerator: "GPU_1xA10"},
			wantErr: `connection name "-my-conn" must consist of letters, numbers, dashes, and underscores`,
		},
		{
			name: "valid connection name with accelerator",
			opts: client.ClientOptions{ConnectionName: "my-conn_1", Accelerator: "GPU_1xA10"},
		},
		{
			name: "valid connection name with GPU_8xH100 accelerator",
			opts: client.ClientOptions{ConnectionName: "my-conn_1", Accelerator: "GPU_8xH100"},
		},
		{
			name: "valid connection name with GPU_1xRTX6000 accelerator",
			opts: client.ClientOptions{ConnectionName: "my-conn_1", Accelerator: "GPU_1xRTX6000"},
		},
		{
			name: "well-formed but unknown accelerator value",
			opts: client.ClientOptions{ConnectionName: "my-conn", Accelerator: "GPU_2xA10"},
		},
		{
			name: "accelerator suffix at length limit",
			opts: client.ClientOptions{ConnectionName: "my-conn", Accelerator: "GPU_" + strings.Repeat("A", 64)},
		},
		{
			name:    "accelerator suffix exceeds length limit",
			opts:    client.ClientOptions{ConnectionName: "my-conn", Accelerator: "GPU_" + strings.Repeat("A", 65)},
			wantErr: fmt.Sprintf(`invalid accelerator value "GPU_%s": expected a GPU type name such as GPU_1xA10 (1-64 characters after GPU_: letters, numbers, dashes and underscores)`, strings.Repeat("A", 65)),
		},
		{
			name:    "invalid accelerator value",
			opts:    client.ClientOptions{ConnectionName: "my-conn", Accelerator: "CPU_1x"},
			wantErr: `invalid accelerator value "CPU_1x": expected a GPU type name such as GPU_1xA10 (1-64 characters after GPU_: letters, numbers, dashes and underscores)`,
		},
		{
			name:    "accelerator with shell metacharacters",
			opts:    client.ClientOptions{ConnectionName: "my-conn", Accelerator: "GPU_1xA10;id"},
			wantErr: `invalid accelerator value "GPU_1xA10;id": expected a GPU type name such as GPU_1xA10 (1-64 characters after GPU_: letters, numbers, dashes and underscores)`,
		},
		{
			name:    "accelerator with command substitution",
			opts:    client.ClientOptions{ConnectionName: "my-conn", Accelerator: "GPU_1xA10$(id)"},
			wantErr: `invalid accelerator value "GPU_1xA10$(id)": expected a GPU type name such as GPU_1xA10 (1-64 characters after GPU_: letters, numbers, dashes and underscores)`,
		},
		{
			name: "both cluster ID and connection name",
			opts: client.ClientOptions{ClusterID: "abc-123", ConnectionName: "my-conn", Accelerator: "GPU_1xA10"},
		},
		{
			name:    "proxy mode with invalid connection name",
			opts:    client.ClientOptions{ProxyMode: true, ConnectionName: "bad name!", Accelerator: "GPU_1xA10"},
			wantErr: `connection name "bad name!" must consist of letters, numbers, dashes, and underscores`,
		},
		{
			name:    "invalid IDE value",
			opts:    client.ClientOptions{ClusterID: "abc-123", IDE: "vim"},
			wantErr: `invalid IDE value: "vim", expected "vscode" or "cursor"`,
		},
		{
			name: "valid IDE vscode",
			opts: client.ClientOptions{ClusterID: "abc-123", IDE: "vscode"},
		},
		{
			name: "valid IDE cursor",
			opts: client.ClientOptions{ClusterID: "abc-123", IDE: "cursor"},
		},
		{
			name:    "environment version too low",
			opts:    client.ClientOptions{ClusterID: "abc-123", EnvironmentVersion: 3},
			wantErr: "environment version must be >= 4, got 3",
		},
		{
			name:    "negative environment version",
			opts:    client.ClientOptions{ConnectionName: "my-conn", EnvironmentVersion: -1},
			wantErr: "environment version must be >= 4, got -1",
		},
		{
			name: "valid environment version",
			opts: client.ClientOptions{ConnectionName: "my-conn", EnvironmentVersion: 4},
		},
		{
			name:    "environment version with cluster",
			opts:    client.ClientOptions{ClusterID: "abc-123", EnvironmentVersion: 5},
			wantErr: "--environment-version can only be used with serverless compute",
		},
		{
			name:    "base environment with environment version",
			opts:    client.ClientOptions{ConnectionName: "my-conn", BaseEnvironment: "my-env", EnvironmentVersion: 4},
			wantErr: "--base-environment cannot be used together with --environment-version",
		},
		{
			name:    "base environment with cluster",
			opts:    client.ClientOptions{ClusterID: "abc-123", BaseEnvironment: "my-env"},
			wantErr: "--base-environment can only be used with serverless compute",
		},
		{
			name: "valid base environment with connection name",
			opts: client.ClientOptions{ConnectionName: "my-conn", BaseEnvironment: "/Workspace/path/to/env.yaml"},
		},
		{
			name: "base environment with serverless GPU accelerator",
			opts: client.ClientOptions{ConnectionName: "my-conn", Accelerator: "GPU_1xA10", BaseEnvironment: "my-gpu-env"},
		},
		{
			name:    "usage policy with cluster ID",
			opts:    client.ClientOptions{ClusterID: "abc-123", UsagePolicyID: "pol-1"},
			wantErr: "--usage-policy-id flag can only be used with serverless compute (--name flag)",
		},
		{
			name: "usage policy with connection name",
			opts: client.ClientOptions{ConnectionName: "my-conn", UsagePolicyID: "pol-1"},
		},
		{
			name: "keep detached processes with serverless",
			opts: client.ClientOptions{ConnectionName: "my-conn", KeepDetachedProcesses: true},
		},
		{
			name: "keep detached processes with cluster ID",
			opts: client.ClientOptions{ClusterID: "abc-123", KeepDetachedProcesses: true},
		},
		{
			name: "absolute folder",
			opts: client.ClientOptions{ConnectionName: "my-conn", Folder: "/Workspace/Users/me@example.com/proj"},
		},
		{
			name:    "relative folder",
			opts:    client.ClientOptions{ConnectionName: "my-conn", Folder: "proj"},
			wantErr: `--folder must be an absolute path on the remote compute, got "proj"`,
		},
		{
			// The folder is a path on the Linux compute, so a Windows-style path is never absolute.
			name:    "windows-style folder",
			opts:    client.ClientOptions{ConnectionName: "my-conn", Folder: `C:\proj`},
			wantErr: `--folder must be an absolute path on the remote compute, got "C:\\proj"`,
		},
		{
			name:    "folder with a remote command",
			opts:    client.ClientOptions{ConnectionName: "my-conn", Folder: "/Workspace/x", AdditionalArgs: []string{"ls"}},
			wantErr: "--folder cannot be used with a remote command; it applies to the interactive shell and --ide",
		},
		{
			name: "folder with --ide and extra args",
			opts: client.ClientOptions{ConnectionName: "my-conn", Folder: "/Workspace/x", IDE: "vscode", AdditionalArgs: []string{"ls"}},
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			opts := tt.opts
			// Validate range-checks MaxClients and ServerTimeout, which the commands always
			// supply from a flag default. Set them for every case here so the cases above,
			// which are about unrelated fields, aren't rejected by those checks;
			// TestValidateServerLifecycle covers them directly.
			opts.MaxClients = 10
			opts.ServerTimeout = 24 * time.Hour
			err := opts.Validate()
			if tt.wantErr == "" {
				assert.NoError(t, err)
			} else {
				assert.EqualError(t, err, tt.wantErr)
			}
		})
	}
}

func TestValidateServerLifecycle(t *testing.T) {
	tests := []struct {
		name    string
		opts    client.ClientOptions
		wantErr string
	}{
		{
			name: "defaults",
			opts: client.ClientOptions{ClusterID: "abc-123", MaxClients: 10, ShutdownDelay: 10 * time.Minute, ServerTimeout: 24 * time.Hour},
		},
		{
			name: "single client slot",
			opts: client.ClientOptions{ClusterID: "abc-123", MaxClients: 1, ServerTimeout: time.Hour},
		},
		{
			name:    "zero max clients",
			opts:    client.ClientOptions{ClusterID: "abc-123", MaxClients: 0, ServerTimeout: time.Hour},
			wantErr: "--max-clients must be at least 1, got 0",
		},
		{
			name:    "negative max clients",
			opts:    client.ClientOptions{ClusterID: "abc-123", MaxClients: -1, ServerTimeout: time.Hour},
			wantErr: "--max-clients must be at least 1, got -1",
		},
		{
			name:    "zero server timeout",
			opts:    client.ClientOptions{ClusterID: "abc-123", MaxClients: 10},
			wantErr: "--server-timeout must be at least 1s, got 0s",
		},
		{
			name:    "negative server timeout",
			opts:    client.ClientOptions{ClusterID: "abc-123", MaxClients: 10, ServerTimeout: -time.Minute},
			wantErr: "--server-timeout must be at least 1s, got -1m0s",
		},
		{
			// Anything under a second truncates to timeout_seconds: 0, which the Jobs API reads
			// as "no timeout" - the opposite of the short lifetime this asks for.
			name:    "sub-second server timeout",
			opts:    client.ClientOptions{ClusterID: "abc-123", MaxClients: 10, ServerTimeout: 999 * time.Millisecond},
			wantErr: "--server-timeout must be at least 1s, got 999ms",
		},
		{
			name: "one second server timeout",
			opts: client.ClientOptions{ClusterID: "abc-123", MaxClients: 10, ServerTimeout: time.Second},
		},
		{
			name:    "shutdown delay longer than server timeout",
			opts:    client.ClientOptions{ClusterID: "abc-123", MaxClients: 10, ShutdownDelay: 48 * time.Hour, ServerTimeout: 24 * time.Hour},
			wantErr: "--shutdown-delay (48h0m0s) cannot be longer than --server-timeout (24h0m0s)",
		},
		{
			name: "shutdown delay equal to server timeout",
			opts: client.ClientOptions{ClusterID: "abc-123", MaxClients: 10, ShutdownDelay: time.Hour, ServerTimeout: time.Hour},
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			err := tt.opts.Validate()
			if tt.wantErr == "" {
				assert.NoError(t, err)
			} else {
				assert.EqualError(t, err, tt.wantErr)
			}
		})
	}
}

func TestGenerateDefaultConnectionName(t *testing.T) {
	tests := []struct {
		name               string
		host               string
		accelerator        string
		environmentVersion int
		want               string
	}{
		{
			name: "no accelerator",
			host: "https://my-workspace.cloud.databricks.com",
			want: "databricks-cpu-3be751d8",
		},
		{
			name:               "no accelerator with the CPU default set explicitly",
			host:               "https://my-workspace.cloud.databricks.com",
			environmentVersion: client.DefaultCPUEnvironmentVersion,
			want:               "databricks-cpu-3be751d8",
		},
		{
			// The CPU default name from before the default moved to 5, so
			// --environment-version 4 still reaches a server started back then.
			name:               "no accelerator with environment version 4",
			host:               "https://my-workspace.cloud.databricks.com",
			environmentVersion: 4,
			want:               "databricks-cpu-2db656b0",
		},
		{
			// GPU names must stay byte-for-byte what they were before the CPU default
			// moved, or GPU users would be moved to a new server for no reason.
			name:        "GPU_1xA10 accelerator",
			host:        "https://my-workspace.cloud.databricks.com",
			accelerator: "GPU_1xA10",
			want:        "databricks-gpu-1xa10-2db656b0",
		},
		{
			name:               "GPU_1xA10 accelerator with the GPU default set explicitly",
			host:               "https://my-workspace.cloud.databricks.com",
			accelerator:        "GPU_1xA10",
			environmentVersion: client.DefaultGPUEnvironmentVersion,
			want:               "databricks-gpu-1xa10-2db656b0",
		},
		{
			name:               "GPU_1xA10 accelerator with environment version 5",
			host:               "https://my-workspace.cloud.databricks.com",
			accelerator:        "GPU_1xA10",
			environmentVersion: 5,
			want:               "databricks-gpu-1xa10-3be751d8",
		},
		{
			name:        "GPU_8xH100 accelerator",
			host:        "https://my-workspace.cloud.databricks.com",
			accelerator: "GPU_8xH100",
			want:        "databricks-gpu-8xh100-2db656b0",
		},
		{
			name: "different host produces different name",
			host: "https://other-workspace.cloud.databricks.com",
			want: "databricks-cpu-9698f25b",
		},
		{
			name: "deterministic for same input",
			host: "https://my-workspace.cloud.databricks.com",
			want: "databricks-cpu-3be751d8",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got := client.GenerateDefaultConnectionName(tt.host, tt.accelerator, "", tt.environmentVersion, "")
			assert.Equal(t, tt.want, got)
		})
	}

	// A serverless server bakes in its base environment, so distinct environments
	// must map to distinct default names (otherwise --base-environment is silently
	// ignored when an existing server for the default name is reused).
	t.Run("base environment differentiates the name", func(t *testing.T) {
		const host = "https://my-workspace.cloud.databricks.com"
		base := client.GenerateDefaultConnectionName(host, "", "", 0, "")
		withEnv := client.GenerateDefaultConnectionName(host, "", "my-env", 0, "")
		otherEnv := client.GenerateDefaultConnectionName(host, "", "other-env", 0, "")
		assert.NotEqual(t, base, withEnv, "setting --base-environment must change the default name")
		assert.NotEqual(t, withEnv, otherEnv, "different environments must produce different names")
		assert.Equal(t, withEnv, client.GenerateDefaultConnectionName(host, "", "my-env", 0, ""), "must be deterministic")
	})

	// Same for an explicit environment version: without it, a connection asking for
	// version 6 would reuse a running server started on the default version.
	t.Run("environment version differentiates the name", func(t *testing.T) {
		const host = "https://my-workspace.cloud.databricks.com"
		base := client.GenerateDefaultConnectionName(host, "", "", 0, "")
		v4 := client.GenerateDefaultConnectionName(host, "", "", 4, "")
		v6 := client.GenerateDefaultConnectionName(host, "", "", 6, "")
		assert.NotEqual(t, base, v4, "a non-default --environment-version must change the default name")
		assert.NotEqual(t, base, v6, "a non-default --environment-version must change the default name")
		assert.NotEqual(t, v4, v6, "different versions must produce different names")
		assert.NotEqual(t, v6, client.GenerateDefaultConnectionName(host, "", "6", 0, ""), "a version must not collide with a base environment named like it")
		assert.Equal(t, v6, client.GenerateDefaultConnectionName(host, "", "", 6, ""), "must be deterministic")
	})

	t.Run("base environment takes precedence over environment version", func(t *testing.T) {
		const host = "https://my-workspace.cloud.databricks.com"
		withEnv := client.GenerateDefaultConnectionName(host, "", "my-env", 4, "")
		assert.Equal(t, withEnv, client.GenerateDefaultConnectionName(host, "", "my-env", 5, ""))
		assert.NotEqual(t, withEnv, client.GenerateDefaultConnectionName(host, "", "other-env", 4, ""))
	})
}

// Pools must not share a default name, or a reconnect would reuse another pool's server.
func TestGenerateDefaultConnectionNameAcceleratorPool(t *testing.T) {
	const host = "https://my-workspace.cloud.databricks.com"
	unset := client.GenerateDefaultConnectionName(host, "GPU_1xA10", "", 0, "")
	poolA := client.GenerateDefaultConnectionName(host, "GPU_1xA10", "", 0, "pool-a")
	poolB := client.GenerateDefaultConnectionName(host, "GPU_1xA10", "", 0, "pool-b")

	assert.Equal(t, "databricks-gpu-1xa10-2db656b0", unset, "no pool keeps the name from before the flag")
	assert.NotEqual(t, unset, poolA)
	assert.NotEqual(t, unset, poolB)
	assert.NotEqual(t, poolA, poolB)
}

func TestGenerateDefaultConnectionNameMatchesRegex(t *testing.T) {
	hosts := []string{
		"https://workspace1.cloud.databricks.com",
		"https://workspace2.azuredatabricks.net",
		"https://workspace3.gcp.databricks.com",
	}
	accelerators := []string{"", "GPU_1xA10", "GPU_8xH100"}
	environments := []string{"", "my-env", "/Workspace/Users/me@example.com/env.yaml"}
	nameRegex := regexp.MustCompile(`^[a-zA-Z0-9][a-zA-Z0-9_-]*$`)

	for _, host := range hosts {
		for _, acc := range accelerators {
			for _, env := range environments {
				name := client.GenerateDefaultConnectionName(host, acc, env, 0, "")
				assert.Regexp(t, nameRegex, name, "host=%q accelerator=%q environment=%q name=%q", host, acc, env, name)
			}
		}
	}
}

func TestGenerateDefaultConnectionNameDistinguishesAccelerators(t *testing.T) {
	const host = "https://workspace.test"
	seen := map[string]string{}
	for _, env := range []string{"", "my-env"} {
		for _, acc := range []string{
			"GPU_1x_A10", "GPU_1x-A10",
			"GPU_1xA10", "GPU_1XA10",
			"GPU_1xRTX6000", "GPU_1XRTX6000",
			"GPU_" + strings.Repeat("A", 64),
		} {
			name := client.GenerateDefaultConnectionName(host, acc, env, 0, "")
			assert.NotContains(t, seen, name, "%s and %s must not share a connection", acc, seen[name])
			seen[name] = acc
			// The secret scope must also fit the username and "-ssh-tunnel-keys".
			assert.LessOrEqual(t, len(name), 31)
		}
	}
}

func TestToProxyCommand(t *testing.T) {
	exe, err := os.Executable()
	require.NoError(t, err)
	quoted := fmt.Sprintf("%q", exe)

	tests := []struct {
		name string
		opts client.ClientOptions
		want string
	}{
		{
			name: "dedicated cluster",
			opts: client.ClientOptions{ClusterID: "abc-123", ShutdownDelay: 5 * time.Minute},
			want: quoted + " ssh connect --proxy --cluster=abc-123 --auto-start-cluster=false --shutdown-delay=5m0s",
		},
		{
			name: "dedicated cluster with auto-start",
			opts: client.ClientOptions{ClusterID: "abc-123", AutoStartCluster: true, ShutdownDelay: 5 * time.Minute},
			want: quoted + " ssh connect --proxy --cluster=abc-123 --auto-start-cluster=true --shutdown-delay=5m0s",
		},
		{
			name: "serverless",
			opts: client.ClientOptions{ConnectionName: "my-conn", ShutdownDelay: 2 * time.Minute},
			want: quoted + " ssh connect --proxy --name=my-conn --shutdown-delay=2m0s",
		},
		{
			name: "a node of a multi-node session",
			opts: client.ClientOptions{ConnectionName: "my-conn", Node: 3, ShutdownDelay: 2 * time.Minute},
			want: quoted + " ssh connect --proxy --name=my-conn --shutdown-delay=2m0s --node=3",
		},
		{
			name: "serverless with accelerator",
			opts: client.ClientOptions{ConnectionName: "my-conn", Accelerator: "GPU_1xA10", ShutdownDelay: 2 * time.Minute},
			want: quoted + " ssh connect --proxy --name=my-conn --shutdown-delay=2m0s --accelerator=GPU_1xA10",
		},
		{
			name: "serverless with usage policy",
			opts: client.ClientOptions{ConnectionName: "my-conn", UsagePolicyID: "pol-1", ShutdownDelay: 2 * time.Minute},
			want: quoted + " ssh connect --proxy --name=my-conn --shutdown-delay=2m0s --usage-policy-id=pol-1",
		},
		{
			// Both are fixed at server submission, so a host configured by `ssh setup` can only
			// carry them through the ProxyCommand.
			name: "with server lifecycle flags",
			opts: client.ClientOptions{ClusterID: "abc-123", ShutdownDelay: 5 * time.Minute, MaxClients: 25, ServerTimeout: 48 * time.Hour},
			want: quoted + " ssh connect --proxy --cluster=abc-123 --auto-start-cluster=false --shutdown-delay=5m0s --max-clients=25 --server-timeout=48h0m0s",
		},
		{
			name: "serverless with server lifecycle flags",
			opts: client.ClientOptions{ConnectionName: "my-conn", ShutdownDelay: 2 * time.Minute, MaxClients: 25, ServerTimeout: 48 * time.Hour},
			want: quoted + " ssh connect --proxy --name=my-conn --shutdown-delay=2m0s --max-clients=25 --server-timeout=48h0m0s",
		},
		{
			// Carried into the ProxyCommand so a reconnect through ssh asks for the same
			// mode, instead of starting a server that would sweep the detached work.
			name: "dedicated cluster keeping detached processes",
			opts: client.ClientOptions{ClusterID: "abc-123", KeepDetachedProcesses: true, ShutdownDelay: 5 * time.Minute},
			want: quoted + " ssh connect --proxy --cluster=abc-123 --auto-start-cluster=false --shutdown-delay=5m0s --keep-detached-processes",
		},
		{
			name: "serverless keeping detached processes",
			opts: client.ClientOptions{ConnectionName: "my-conn", KeepDetachedProcesses: true, ShutdownDelay: 5 * time.Minute},
			want: quoted + " ssh connect --proxy --name=my-conn --shutdown-delay=5m0s --keep-detached-processes",
		},
		{
			name: "with metadata",
			opts: client.ClientOptions{ClusterID: "abc-123", ServerMetadata: "user,2222,abc-123"},
			want: quoted + " ssh connect --proxy --cluster=abc-123 --auto-start-cluster=false --shutdown-delay=0s --metadata=user,2222,abc-123",
		},
		{
			name: "with handover timeout",
			opts: client.ClientOptions{ClusterID: "abc-123", HandoverTimeout: 10 * time.Minute},
			want: quoted + " ssh connect --proxy --cluster=abc-123 --auto-start-cluster=false --shutdown-delay=0s --handover-timeout=10m0s",
		},
		{
			name: "with profile",
			opts: client.ClientOptions{ClusterID: "abc-123", Profile: "my-profile"},
			want: quoted + " ssh connect --proxy --cluster=abc-123 --auto-start-cluster=false --shutdown-delay=0s --profile=my-profile",
		},
		{
			name: "with liteswap",
			opts: client.ClientOptions{ClusterID: "abc-123", Liteswap: "test-env"},
			want: quoted + " ssh connect --proxy --cluster=abc-123 --auto-start-cluster=false --shutdown-delay=0s --liteswap=test-env",
		},
		{
			name: "with environment version",
			opts: client.ClientOptions{ClusterID: "abc-123", EnvironmentVersion: 4},
			want: quoted + " ssh connect --proxy --cluster=abc-123 --auto-start-cluster=false --shutdown-delay=0s --environment-version=4",
		},
		{
			name: "serverless with base environment",
			opts: client.ClientOptions{ConnectionName: "my-conn", BaseEnvironment: "my env", ShutdownDelay: 2 * time.Minute},
			want: quoted + ` ssh connect --proxy --name=my-conn --shutdown-delay=2m0s --base-environment='my env'`,
		},
		{
			// The proxy command is executed via the shell, so a base environment
			// containing shell metacharacters must be single-quoted (and embedded
			// single quotes escaped) so nothing is expanded or word-split.
			name: "serverless with base environment containing shell metacharacters",
			opts: client.ClientOptions{ConnectionName: "my-conn", BaseEnvironment: `$(touch pwned) '; rm -rf /`, ShutdownDelay: 2 * time.Minute},
			want: quoted + ` ssh connect --proxy --name=my-conn --shutdown-delay=2m0s --base-environment='$(touch pwned) '\''; rm -rf /'`,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got, err := tt.opts.ToProxyCommand()
			require.NoError(t, err)
			assert.Equal(t, tt.want, got)
		})
	}
}
