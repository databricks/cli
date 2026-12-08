package softwareartifacts

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"runtime"

	"github.com/databricks/cli/libs/dockercredentials"
	"github.com/databricks/cli/libs/env"
)

// The defaults of the Moby client, from https://github.com/moby/moby/blob/master/client/client_unix.go and client_windows.go.
const (
	defaultDockerHost        = "unix:///var/run/docker.sock"
	defaultWindowsDockerHost = "npipe:////./pipe/docker_engine"
	defaultDockerContext     = "default"
)

type dockerEndpoint struct {
	host string
	// contextName is empty when the host comes from DOCKER_HOST or is the client default.
	contextName string
}

// contextNotFoundError means that the current Docker context has no metadata. Callers treat it as an unreachable daemon.
type contextNotFoundError struct {
	name string
}

func (e contextNotFoundError) Error() string {
	return fmt.Sprintf("the current Docker context %q does not exist", e.name)
}

// resolveDockerEndpoint finds the daemon in the order of the docker CLI: DOCKER_HOST, else the endpoint of the
// current context, else the client default. See resolveContextName in https://github.com/docker/cli/blob/master/cli/command/cli.go.
func resolveDockerEndpoint(ctx context.Context) (dockerEndpoint, error) {
	if host := env.Get(ctx, "DOCKER_HOST"); host != "" {
		return dockerEndpoint{host: host}, nil
	}
	configPath, err := dockercredentials.ConfigPath(ctx)
	if err != nil {
		return dockerEndpoint{}, err
	}
	name := env.Get(ctx, "DOCKER_CONTEXT")
	if name == "" {
		name, err = currentDockerContext(configPath)
		if err != nil {
			return dockerEndpoint{}, err
		}
	}
	if name == "" || name == defaultDockerContext {
		return dockerEndpoint{host: defaultDockerHostForOS()}, nil
	}
	host, err := dockerContextHost(filepath.Dir(configPath), name)
	if err != nil {
		return dockerEndpoint{}, err
	}
	return dockerEndpoint{host: host, contextName: name}, nil
}

func currentDockerContext(configPath string) (string, error) {
	data, err := os.ReadFile(configPath)
	if errors.Is(err, fs.ErrNotExist) {
		return "", nil
	}
	if err != nil {
		return "", fmt.Errorf("read the Docker config: %w", err)
	}
	var config struct {
		CurrentContext string `json:"currentContext"`
	}
	if err := json.Unmarshal(data, &config); err != nil {
		return "", fmt.Errorf("parse the Docker config %s: %w", filepath.ToSlash(configPath), err)
	}
	return config.CurrentContext, nil
}

// dockerContextHost reads the context store of the docker CLI, which keeps each context in
// contexts/meta/<sha256 of its name>/meta.json. See https://github.com/docker/cli/blob/master/cli/context/store/store.go.
func dockerContextHost(configDir, name string) (string, error) {
	sum := sha256.Sum256([]byte(name))
	data, err := os.ReadFile(filepath.Join(configDir, "contexts", "meta", hex.EncodeToString(sum[:]), "meta.json"))
	if errors.Is(err, fs.ErrNotExist) {
		return "", contextNotFoundError{name: name}
	}
	if err != nil {
		return "", fmt.Errorf("read the Docker context %q: %w", name, err)
	}
	var meta struct {
		Endpoints struct {
			Docker struct {
				Host string
			} `json:"docker"`
		}
	}
	if err := json.Unmarshal(data, &meta); err != nil {
		return "", fmt.Errorf("parse the Docker context %q: %w", name, err)
	}
	if meta.Endpoints.Docker.Host == "" {
		return "", fmt.Errorf("the Docker context %q has no Docker endpoint", name)
	}
	return meta.Endpoints.Docker.Host, nil
}

func defaultDockerHostForOS() string {
	if runtime.GOOS == "windows" {
		return defaultWindowsDockerHost
	}
	return defaultDockerHost
}
