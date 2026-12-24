package client

import (
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
)

func TestUsagePolicyMatches(t *testing.T) {
	tests := []struct {
		name      string
		stored    string
		requested string
		want      bool
	}{
		{name: "empty request matches any server", stored: "pol-1", requested: "", want: true},
		{name: "empty request matches server without policy", stored: "", requested: "", want: true},
		{name: "equal policies match", stored: "pol-1", requested: "pol-1", want: true},
		{name: "different policies do not match", stored: "pol-1", requested: "pol-2", want: false},
		{name: "request against server without policy does not match", stored: "", requested: "pol-1", want: false},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := usagePolicyMatches(tt.stored, tt.requested); got != tt.want {
				t.Errorf("usagePolicyMatches(%q, %q) = %v, want %v", tt.stored, tt.requested, got, tt.want)
			}
		})
	}
}

func TestKeepDetachedMatches(t *testing.T) {
	tests := []struct {
		name      string
		stored    bool
		requested bool
		want      bool
	}{
		{name: "no request takes a server that holds the run open", stored: true, requested: false, want: true},
		{name: "no request takes a server that does not", stored: false, requested: false, want: true},
		{name: "request matches a server that holds the run open", stored: true, requested: true, want: true},
		{name: "request against a server that does not does not match", stored: false, requested: true, want: false},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := keepDetachedMatches(tt.stored, tt.requested); got != tt.want {
				t.Errorf("keepDetachedMatches(%v, %v) = %v, want %v", tt.stored, tt.requested, got, tt.want)
			}
		})
	}
}

func TestCheckServerEnvironment(t *testing.T) {
	const baseEnv = "workspace-base-environments/dbe_123"
	tests := []struct {
		name               string
		meta               serverMetadata
		baseEnvironment    string
		environmentVersion int
		accelerator        string
		// wantParts are substrings the mismatch error must contain; empty means no error.
		wantParts []string
	}{
		{name: "no flags reuse a server with a base environment", meta: serverMetadata{BaseEnvironment: baseEnv, EnvironmentRecorded: true}},
		{name: "no flags reuse a server with an environment version", meta: serverMetadata{EnvironmentVersion: 5, EnvironmentRecorded: true}},
		{name: "no flags reuse a server with an accelerator", meta: serverMetadata{Accelerator: "GPU_1xA10", EnvironmentVersion: 4, EnvironmentRecorded: true}},
		{name: "no flags reuse a server with nothing recorded", meta: serverMetadata{}},
		{name: "equal base environment", meta: serverMetadata{BaseEnvironment: baseEnv, EnvironmentRecorded: true}, baseEnvironment: baseEnv},
		{
			name:            "different base environment",
			meta:            serverMetadata{BaseEnvironment: "workspace-base-environments/dbe_456", EnvironmentRecorded: true},
			baseEnvironment: baseEnv,
			wantParts:       []string{"--base-environment=" + baseEnv, `base environment "workspace-base-environments/dbe_456"`},
		},
		{
			name:            "base environment against a server with an environment version",
			meta:            serverMetadata{EnvironmentVersion: 5, EnvironmentRecorded: true},
			baseEnvironment: baseEnv,
			wantParts:       []string{"--base-environment=" + baseEnv, "environment version 5"},
		},
		{name: "equal environment version", meta: serverMetadata{EnvironmentVersion: 4, EnvironmentRecorded: true}, environmentVersion: 4},
		{
			name:               "different environment version",
			meta:               serverMetadata{EnvironmentVersion: 5, EnvironmentRecorded: true},
			environmentVersion: 4,
			wantParts:          []string{"--environment-version=4", "environment version 5"},
		},
		{
			name:               "environment version against a server with a base environment",
			meta:               serverMetadata{BaseEnvironment: baseEnv, EnvironmentRecorded: true},
			environmentVersion: 4,
			wantParts:          []string{"--environment-version=4", `base environment "` + baseEnv + `"`},
		},
		{
			name:               "environment version against a server with nothing recorded",
			meta:               serverMetadata{},
			environmentVersion: 4,
			wantParts:          []string{"--environment-version=4", "did not record its environment", "cannot be verified"},
		},
		{name: "equal accelerator", meta: serverMetadata{Accelerator: "GPU_1xA10", EnvironmentVersion: 4, EnvironmentRecorded: true}, accelerator: "GPU_1xA10"},
		{
			name:        "different accelerator",
			meta:        serverMetadata{Accelerator: "GPU_8xH100", EnvironmentVersion: 4, EnvironmentRecorded: true},
			accelerator: "GPU_1xA10",
			wantParts:   []string{"--accelerator=GPU_1xA10", `accelerator "GPU_8xH100"`},
		},
		{
			name:        "accelerator against a CPU server",
			meta:        serverMetadata{EnvironmentVersion: 5, EnvironmentRecorded: true},
			accelerator: "GPU_1xA10",
			wantParts:   []string{"--accelerator=GPU_1xA10", "no accelerator (CPU)"},
		},
		{
			// Metadata from before the environment was recorded has no accelerator either, but
			// that does not mean the server runs on CPU.
			name:        "accelerator against a server with nothing recorded",
			meta:        serverMetadata{},
			accelerator: "GPU_1xA10",
			wantParts:   []string{"--accelerator=GPU_1xA10", "did not record its environment", "cannot be verified"},
		},
		{
			name:               "environment and accelerator that match the recorded server",
			meta:               serverMetadata{EnvironmentVersion: 4, Accelerator: "GPU_1xA10", EnvironmentRecorded: true},
			environmentVersion: 4,
			accelerator:        "GPU_1xA10",
		},
		{
			name:               "matching environment with a different accelerator",
			meta:               serverMetadata{EnvironmentVersion: 4, Accelerator: "GPU_8xH100", EnvironmentRecorded: true},
			environmentVersion: 4,
			accelerator:        "GPU_1xA10",
			wantParts:          []string{"--accelerator=GPU_1xA10", `accelerator "GPU_8xH100"`},
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			err := checkServerEnvironment(tt.meta, "conn", tt.baseEnvironment, tt.environmentVersion, tt.accelerator)
			if len(tt.wantParts) == 0 {
				assert.NoError(t, err)
				return
			}
			assert.ErrorIs(t, err, errServerEnvironmentMismatch, "want errServerEnvironmentMismatch, got %v", err)
			assert.ErrorContains(t, err, `connection "conn"`)
			for _, part := range tt.wantParts {
				assert.ErrorContains(t, err, part)
			}
		})
	}
}

func TestNeedNewServerFor(t *testing.T) {
	tests := []struct {
		name    string
		meta    serverMetadata
		running bool
		opts    ClientOptions
		want    bool
		// wantMismatch reports whether errServerEnvironmentMismatch is expected.
		wantMismatch bool
	}{
		{
			name: "no running server",
			opts: ClientOptions{ConnectionName: "conn", EnvironmentVersion: 4},
			want: true,
		},
		{
			name:    "matching server is reused",
			meta:    serverMetadata{UsagePolicyID: "A", EnvironmentVersion: 4, EnvironmentRecorded: true},
			running: true,
			opts:    ClientOptions{ConnectionName: "conn", UsagePolicyID: "A", EnvironmentVersion: 4},
		},
		{
			name:         "environment mismatch alone is rejected",
			meta:         serverMetadata{UsagePolicyID: "A", EnvironmentVersion: 5, EnvironmentRecorded: true},
			running:      true,
			opts:         ClientOptions{ConnectionName: "conn", UsagePolicyID: "A", EnvironmentVersion: 4},
			wantMismatch: true,
		},
		{
			// The server is replaced for the policy anyway, and the replacement gets the
			// requested environment.
			name:    "policy and environment mismatch replaces the server",
			meta:    serverMetadata{UsagePolicyID: "A", EnvironmentVersion: 5, EnvironmentRecorded: true},
			running: true,
			opts:    ClientOptions{ConnectionName: "conn", UsagePolicyID: "B", EnvironmentVersion: 4},
			want:    true,
		},
		{
			name:    "detached processes and environment mismatch replaces the server",
			meta:    serverMetadata{EnvironmentVersion: 5, EnvironmentRecorded: true},
			running: true,
			opts:    ClientOptions{ConnectionName: "conn", KeepDetachedProcesses: true, EnvironmentVersion: 4},
			want:    true,
		},
		{
			name:    "detached processes and unrecorded environment replaces the server",
			meta:    serverMetadata{},
			running: true,
			opts:    ClientOptions{ConnectionName: "conn", KeepDetachedProcesses: true, Accelerator: "GPU_1xA10"},
			want:    true,
		},
		{
			// The environment flags only apply to serverless; a dedicated cluster reuses its server.
			name:    "dedicated cluster ignores the environment",
			meta:    serverMetadata{EnvironmentVersion: 5, EnvironmentRecorded: true},
			running: true,
			opts:    ClientOptions{ClusterID: "cluster", EnvironmentVersion: 4},
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got, err := needNewServerFor(tt.meta, tt.running, "", tt.opts)
			if tt.wantMismatch {
				assert.ErrorIs(t, err, errServerEnvironmentMismatch)
			} else {
				assert.NoError(t, err)
			}
			assert.Equal(t, tt.want, got)
		})
	}
}

func TestDescribeServerSettingsMismatch(t *testing.T) {
	recorded := serverMetadata{
		MaxClients:        3,
		ShutdownDelay:     5 * time.Minute,
		ServerTimeout:     2 * time.Hour,
		LifecycleRecorded: true,
	}
	allSet := ClientOptions{
		ConnectionName:   "foo",
		MaxClients:       5,
		MaxClientsSet:    true,
		ShutdownDelay:    20 * time.Minute,
		ShutdownDelaySet: true,
		ServerTimeout:    4 * time.Hour,
		ServerTimeoutSet: true,
	}

	t.Run("unrecorded metadata lists every set flag as unverified", func(t *testing.T) {
		meta := recorded
		meta.LifecycleRecorded = false
		want := `Warning: the SSH server already running for connection "foo" did not record the settings it was started with, so these can't be checked against it:
  --max-clients: requested 5
  --shutdown-delay: requested 20m0s
  --server-timeout: requested 4h0m0s
To use the requested settings, connect with a different --name, or reconnect after the running server shuts down.`
		assert.Equal(t, want, describeServerSettingsMismatch(meta, allSet))
	})

	t.Run("unrecorded metadata lists only the set flags", func(t *testing.T) {
		opts := ClientOptions{ClusterID: "cluster-123", MaxClients: 3, MaxClientsSet: true, ShutdownDelay: 5 * time.Minute}
		want := `Warning: the SSH server already running for cluster "cluster-123" did not record the settings it was started with, so these can't be checked against it:
  --max-clients: requested 3
To use the requested settings, reconnect after the running server shuts down.`
		assert.Equal(t, want, describeServerSettingsMismatch(serverMetadata{}, opts))
	})

	t.Run("unrecorded metadata with no flag set", func(t *testing.T) {
		opts := allSet
		opts.MaxClientsSet = false
		opts.ShutdownDelaySet = false
		opts.ServerTimeoutSet = false
		assert.Empty(t, describeServerSettingsMismatch(serverMetadata{}, opts))
	})

	t.Run("equal settings", func(t *testing.T) {
		opts := ClientOptions{
			ConnectionName:   "foo",
			MaxClients:       3,
			MaxClientsSet:    true,
			ShutdownDelay:    5 * time.Minute,
			ShutdownDelaySet: true,
			ServerTimeout:    2 * time.Hour,
			ServerTimeoutSet: true,
		}
		assert.Empty(t, describeServerSettingsMismatch(recorded, opts))
	})

	t.Run("flags that are not set accept the running settings", func(t *testing.T) {
		opts := allSet
		opts.MaxClientsSet = false
		opts.ShutdownDelaySet = false
		opts.ServerTimeoutSet = false
		assert.Empty(t, describeServerSettingsMismatch(recorded, opts))
	})

	t.Run("only max clients differs", func(t *testing.T) {
		opts := ClientOptions{ConnectionName: "foo", MaxClients: 5, MaxClientsSet: true, ShutdownDelay: 20 * time.Minute}
		want := `Warning: the SSH server already running for connection "foo" was started with other settings, and keeps them for its lifetime:
  --max-clients: running 3, requested 5
To use the requested settings, connect with a different --name, or reconnect after the running server shuts down, 5m0s after its last client disconnects.`
		assert.Equal(t, want, describeServerSettingsMismatch(recorded, opts))
	})

	t.Run("all three differ", func(t *testing.T) {
		want := `Warning: the SSH server already running for connection "foo" was started with other settings, and keeps them for its lifetime:
  --max-clients: running 3, requested 5
  --shutdown-delay: running 5m0s, requested 20m0s
  --server-timeout: running 2h0m0s, requested 4h0m0s
To use the requested settings, connect with a different --name, or reconnect after the running server shuts down, 5m0s after its last client disconnects.`
		assert.Equal(t, want, describeServerSettingsMismatch(recorded, allSet))
	})

	t.Run("dedicated cluster", func(t *testing.T) {
		opts := allSet
		opts.ConnectionName = ""
		opts.ClusterID = "cluster-123"
		got := describeServerSettingsMismatch(recorded, opts)
		assert.Contains(t, got, `already running for cluster "cluster-123" was started`)
		assert.Contains(t, got, "\nTo use the requested settings, reconnect after the running server shuts down, 5m0s after its last client disconnects.")
		assert.NotContains(t, got, "--name")
	})

	t.Run("server that keeps detached processes", func(t *testing.T) {
		meta := recorded
		meta.KeepDetachedProcesses = true
		got := describeServerSettingsMismatch(meta, allSet)
		assert.True(t, strings.HasSuffix(got, ", 5m0s after its last client disconnects and its detached processes exit."), got)
	})

	t.Run("zero recorded shutdown delay", func(t *testing.T) {
		meta := recorded
		meta.ShutdownDelay = 0
		opts := ClientOptions{ConnectionName: "foo", ShutdownDelay: 10 * time.Minute, ShutdownDelaySet: true}
		got := describeServerSettingsMismatch(meta, opts)
		assert.Contains(t, got, "\n  --shutdown-delay: running 0s, requested 10m0s\n")
		assert.NotContains(t, got, "--max-clients")
	})
}
