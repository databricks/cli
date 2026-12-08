package softwareartifacts

import (
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"os"
	"path/filepath"
	"runtime"
	"testing"

	"github.com/databricks/cli/libs/env"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

const (
	colimaHost = "unix:///home/me/.colima/default/docker.sock"
	colimaMeta = `{"Name":"colima","Metadata":{"Description":"colima"},"Endpoints":{"docker":{"Host":"unix:///home/me/.colima/default/docker.sock","SkipTLSVerify":false}}}`
)

func TestResolveDockerEndpoint(t *testing.T) {
	wantDefault := "unix:///var/run/docker.sock"
	if runtime.GOOS == "windows" {
		wantDefault = "npipe:////./pipe/docker_engine"
	}
	tests := []struct {
		name          string
		dockerHost    string
		dockerContext string
		inHome        bool
		config        string
		contexts      map[string]string
		want          dockerEndpoint
		wantNotFound  bool
		wantErr       string
	}{
		{
			name:          "DOCKER_HOST wins over the context",
			dockerHost:    "tcp://docker.test:2376",
			dockerContext: "colima",
			config:        `{"currentContext": "colima"}`,
			contexts:      map[string]string{"colima": colimaMeta},
			want:          dockerEndpoint{host: "tcp://docker.test:2376"},
		},
		{
			name:          "DOCKER_CONTEXT wins over the Docker config",
			dockerContext: "colima",
			config:        `{"currentContext": "desktop-linux"}`,
			contexts:      map[string]string{"colima": colimaMeta},
			want:          dockerEndpoint{host: colimaHost, contextName: "colima"},
		},
		{
			name:     "current context of the Docker config",
			config:   `{"auths": {}, "currentContext": "colima"}`,
			contexts: map[string]string{"colima": colimaMeta},
			want:     dockerEndpoint{host: colimaHost, contextName: "colima"},
		},
		{
			name:     "Docker config in the home directory",
			inHome:   true,
			config:   `{"currentContext": "colima"}`,
			contexts: map[string]string{"colima": colimaMeta},
			want:     dockerEndpoint{host: colimaHost, contextName: "colima"},
		},
		{
			name:   "named-pipe endpoint",
			config: `{"currentContext": "desktop-windows"}`,
			contexts: map[string]string{
				"desktop-windows": `{"Name":"desktop-windows","Endpoints":{"docker":{"Host":"npipe:////./pipe/dockerDesktopLinuxEngine"}}}`,
			},
			want: dockerEndpoint{host: "npipe:////./pipe/dockerDesktopLinuxEngine", contextName: "desktop-windows"},
		},
		{
			name:         "missing context in the Docker config",
			config:       `{"currentContext": "gone"}`,
			wantNotFound: true,
			wantErr:      `the current Docker context "gone" does not exist`,
		},
		{
			name:          "missing context in DOCKER_CONTEXT",
			dockerContext: "gone",
			wantNotFound:  true,
			wantErr:       `the current Docker context "gone" does not exist`,
		},
		{
			name:   "context without a Docker endpoint",
			config: `{"currentContext": "remote"}`,
			contexts: map[string]string{
				"remote": `{"Name":"remote","Endpoints":{}}`,
			},
			wantErr: `the Docker context "remote" has no Docker endpoint`,
		},
		{
			name:    "invalid Docker config",
			config:  `{"currentContext":`,
			wantErr: "parse the Docker config ",
		},
		{
			name:   "default context",
			config: `{"currentContext": "default"}`,
			want:   dockerEndpoint{host: wantDefault},
		},
		{
			name: "no Docker config",
			want: dockerEndpoint{host: wantDefault},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			home := t.TempDir()
			configDir := t.TempDir()
			ctx := env.WithUserHomeDir(t.Context(), home)
			ctx = env.Set(ctx, "DOCKER_HOST", tt.dockerHost)
			ctx = env.Set(ctx, "DOCKER_CONTEXT", tt.dockerContext)
			ctx = env.Set(ctx, "DOCKER_CONFIG", configDir)
			if tt.inHome {
				configDir = filepath.Join(home, ".docker")
				ctx = env.Set(ctx, "DOCKER_CONFIG", "")
			}
			writeDockerConfig(t, configDir, tt.config, tt.contexts)

			got, err := resolveDockerEndpoint(ctx)
			if tt.wantErr != "" {
				assert.ErrorContains(t, err, tt.wantErr)
				_, notFound := errors.AsType[contextNotFoundError](err)
				assert.Equal(t, tt.wantNotFound, notFound)
				return
			}
			require.NoError(t, err)
			assert.Equal(t, tt.want, got)
		})
	}
}

func writeDockerConfig(t *testing.T, dir, config string, contexts map[string]string) {
	if config != "" {
		require.NoError(t, os.MkdirAll(dir, 0o700))
		require.NoError(t, os.WriteFile(filepath.Join(dir, "config.json"), []byte(config), 0o600))
	}
	for name, meta := range contexts {
		sum := sha256.Sum256([]byte(name))
		contextDir := filepath.Join(dir, "contexts", "meta", hex.EncodeToString(sum[:]))
		require.NoError(t, os.MkdirAll(contextDir, 0o700))
		require.NoError(t, os.WriteFile(filepath.Join(contextDir, "meta.json"), []byte(meta), 0o600))
	}
}
