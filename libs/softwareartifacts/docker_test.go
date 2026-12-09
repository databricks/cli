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
	colimaHost      = "unix:///home/me/.colima/default/docker.sock"
	colimaMeta      = `{"Name":"colima","Metadata":{"Description":"colima"},"Endpoints":{"docker":{"Host":"unix:///home/me/.colima/default/docker.sock","SkipTLSVerify":false}}}`
	unsupportedHint = ", which the import does not support. Set DOCKER_HOST to a local socket, or pass --pull to read the image from its registry"
)

func TestResolveDockerEndpoint(t *testing.T) {
	wantDefault := "unix:///var/run/docker.sock"
	if runtime.GOOS == "windows" {
		wantDefault = "npipe:////./pipe/docker_engine"
	}
	tests := []struct {
		name            string
		env             map[string]string
		inHome          bool
		files           map[string]string
		want            dockerEndpoint
		wantErr         string
		wantNotFound    bool
		wantUnsupported bool
	}{
		{
			name: "DOCKER_HOST wins over the context",
			env:  map[string]string{"DOCKER_HOST": "tcp://docker.test:2375", "DOCKER_CONTEXT": "colima"},
			files: map[string]string{
				"config.json": `{"currentContext": "colima"}`,
				contextFile("meta", "colima", "meta.json"): colimaMeta,
			},
			want: dockerEndpoint{host: "tcp://docker.test:2375"},
		},
		{
			name: "DOCKER_CONTEXT wins over the Docker config",
			env:  map[string]string{"DOCKER_CONTEXT": "colima"},
			files: map[string]string{
				"config.json": `{"currentContext": "desktop-linux"}`,
				contextFile("meta", "colima", "meta.json"): colimaMeta,
			},
			want: dockerEndpoint{host: colimaHost, contextName: "colima"},
		},
		{
			name: "current context of the Docker config",
			files: map[string]string{
				"config.json": `{"auths": {}, "currentContext": "colima"}`,
				contextFile("meta", "colima", "meta.json"): colimaMeta,
			},
			want: dockerEndpoint{host: colimaHost, contextName: "colima"},
		},
		{
			name:   "Docker config in the home directory",
			inHome: true,
			files: map[string]string{
				"config.json": `{"currentContext": "colima"}`,
				contextFile("meta", "colima", "meta.json"): colimaMeta,
			},
			want: dockerEndpoint{host: colimaHost, contextName: "colima"},
		},
		{
			name: "named-pipe endpoint",
			files: map[string]string{
				"config.json": `{"currentContext": "desktop-windows"}`,
				contextFile("meta", "desktop-windows", "meta.json"): `{"Name":"desktop-windows","Endpoints":{"docker":{"Host":"npipe:////./pipe/dockerDesktopLinuxEngine"}}}`,
			},
			want: dockerEndpoint{host: "npipe:////./pipe/dockerDesktopLinuxEngine", contextName: "desktop-windows"},
		},
		{
			name: "TCP endpoint of a context without TLS",
			files: map[string]string{
				"config.json": `{"currentContext": "remote"}`,
				contextFile("meta", "remote", "meta.json"): `{"Name":"remote","Endpoints":{"docker":{"Host":"tcp://docker.test:2375","SkipTLSVerify":false}}}`,
			},
			want: dockerEndpoint{host: "tcp://docker.test:2375", contextName: "remote"},
		},
		{
			name: "missing context in the Docker config",
			files: map[string]string{
				"config.json": `{"currentContext": "gone"}`,
			},
			wantErr:      `the current Docker context "gone" does not exist`,
			wantNotFound: true,
		},
		{
			name:         "missing context in DOCKER_CONTEXT",
			env:          map[string]string{"DOCKER_CONTEXT": "gone"},
			wantErr:      `the current Docker context "gone" does not exist`,
			wantNotFound: true,
		},
		{
			name: "context without a Docker endpoint",
			files: map[string]string{
				"config.json": `{"currentContext": "remote"}`,
				contextFile("meta", "remote", "meta.json"): `{"Name":"remote","Endpoints":{}}`,
			},
			wantErr: `the Docker context "remote" has no Docker endpoint`,
		},
		{
			name: "invalid Docker config",
			files: map[string]string{
				"config.json": `{"currentContext":`,
			},
			wantErr: "parse the Docker config ",
		},
		{
			name: "empty Docker config",
			files: map[string]string{
				"config.json": "",
			},
			want: dockerEndpoint{host: wantDefault},
		},
		{
			name: "default context",
			files: map[string]string{
				"config.json": `{"currentContext": "default"}`,
			},
			want: dockerEndpoint{host: wantDefault},
		},
		{
			name: "no Docker config",
			want: dockerEndpoint{host: wantDefault},
		},
		{
			name:            "SSH endpoint in DOCKER_HOST",
			env:             map[string]string{"DOCKER_HOST": "ssh://me@docker.test"},
			wantErr:         `the endpoint in DOCKER_HOST uses the scheme "ssh"` + unsupportedHint,
			wantUnsupported: true,
		},
		{
			name:            "DOCKER_HOST with DOCKER_TLS_VERIFY",
			env:             map[string]string{"DOCKER_HOST": "tcp://docker.test:2376", "DOCKER_TLS_VERIFY": "1"},
			wantErr:         "the endpoint in DOCKER_HOST uses TLS" + unsupportedHint,
			wantUnsupported: true,
		},
		{
			name:            "DOCKER_HOST with DOCKER_TLS",
			env:             map[string]string{"DOCKER_HOST": "tcp://docker.test:2376", "DOCKER_TLS": "1"},
			wantErr:         "the endpoint in DOCKER_HOST uses TLS" + unsupportedHint,
			wantUnsupported: true,
		},
		{
			name: "SSH endpoint of a context",
			files: map[string]string{
				"config.json": `{"currentContext": "remote"}`,
				contextFile("meta", "remote", "meta.json"): `{"Name":"remote","Endpoints":{"docker":{"Host":"ssh://me@docker.test","SkipTLSVerify":false}}}`,
			},
			wantErr:         `the Docker context "remote" uses the scheme "ssh"` + unsupportedHint,
			wantUnsupported: true,
		},
		{
			name: "context that skips TLS verification",
			files: map[string]string{
				"config.json": `{"currentContext": "remote"}`,
				contextFile("meta", "remote", "meta.json"): `{"Name":"remote","Endpoints":{"docker":{"Host":"tcp://docker.test:2376","SkipTLSVerify":true}}}`,
			},
			wantErr:         `the Docker context "remote" uses TLS` + unsupportedHint,
			wantUnsupported: true,
		},
		{
			name: "context with TLS files",
			files: map[string]string{
				"config.json": `{"currentContext": "remote"}`,
				contextFile("meta", "remote", "meta.json"):    `{"Name":"remote","Endpoints":{"docker":{"Host":"tcp://docker.test:2376","SkipTLSVerify":false}}}`,
				contextFile("tls", "remote", "docker/ca.pem"): "ca",
			},
			wantErr:         `the Docker context "remote" uses TLS` + unsupportedHint,
			wantUnsupported: true,
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			home := t.TempDir()
			configDir := t.TempDir()
			ctx := env.WithUserHomeDir(t.Context(), home)
			ctx = env.Set(ctx, "DOCKER_CONFIG", configDir)
			if tt.inHome {
				configDir = filepath.Join(home, ".docker")
				ctx = env.Set(ctx, "DOCKER_CONFIG", "")
			}
			ctx = env.Set(ctx, "DOCKER_HOST", tt.env["DOCKER_HOST"])
			ctx = env.Set(ctx, "DOCKER_CONTEXT", tt.env["DOCKER_CONTEXT"])
			ctx = env.Set(ctx, "DOCKER_TLS_VERIFY", tt.env["DOCKER_TLS_VERIFY"])
			ctx = env.Set(ctx, "DOCKER_TLS", tt.env["DOCKER_TLS"])
			for name, content := range tt.files {
				path := filepath.Join(configDir, name)
				require.NoError(t, os.MkdirAll(filepath.Dir(path), 0o700))
				require.NoError(t, os.WriteFile(path, []byte(content), 0o600))
			}

			got, err := resolveDockerEndpoint(ctx)
			if tt.wantErr != "" {
				assert.ErrorContains(t, err, tt.wantErr)
				_, notFound := errors.AsType[contextNotFoundError](err)
				assert.Equal(t, tt.wantNotFound, notFound)
				_, unsupported := errors.AsType[unsupportedDockerEndpointError](err)
				assert.Equal(t, tt.wantUnsupported, unsupported)
				return
			}
			require.NoError(t, err)
			assert.Equal(t, tt.want, got)
		})
	}
}

// contextFile is the path of a file of a context in the docker CLI context store, relative to the Docker config folder.
func contextFile(kind, name, file string) string {
	sum := sha256.Sum256([]byte(name))
	return filepath.Join("contexts", kind, hex.EncodeToString(sum[:]), file)
}
