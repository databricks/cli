package softwareartifacts

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"runtime"
	"strings"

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

func (e dockerEndpoint) String() string {
	if e.contextName == "" {
		return e.host
	}
	return fmt.Sprintf("%s (Docker context %q)", e.host, e.contextName)
}

// contextNotFoundError means that the current Docker context has no metadata. Callers treat it as an unreachable daemon.
type contextNotFoundError struct {
	name string
}

func (e contextNotFoundError) Error() string {
	return fmt.Sprintf("the current Docker context %q does not exist", e.name)
}

// unsupportedDockerEndpointError means that the endpoint needs TLS, or a scheme that the client cannot use. Callers fail
// on it, because a fallback to the registry could import an image other than the local one.
type unsupportedDockerEndpointError struct {
	source string
	reason string
}

func (e unsupportedDockerEndpointError) Error() string {
	return fmt.Sprintf("%s uses %s, which the import does not support. Set DOCKER_HOST to a local socket, or pass --pull to read the image from its registry", e.source, e.reason)
}

// resolveDockerEndpoint finds the daemon in the order of the docker CLI: DOCKER_HOST, else the endpoint of the
// current context, else the client default. See resolveContextName in https://github.com/docker/cli/blob/master/cli/command/cli.go.
func resolveDockerEndpoint(ctx context.Context) (dockerEndpoint, error) {
	if host := env.Get(ctx, "DOCKER_HOST"); host != "" {
		const source = "the endpoint in DOCKER_HOST"
		// The docker CLI uses TLS when either variable is set. See https://github.com/docker/cli/blob/master/cli/flags/options.go.
		if env.Get(ctx, "DOCKER_TLS_VERIFY") != "" || env.Get(ctx, "DOCKER_TLS") != "" {
			return dockerEndpoint{}, unsupportedDockerEndpointError{source: source, reason: "TLS"}
		}
		if err := checkDockerScheme(source, host); err != nil {
			return dockerEndpoint{}, err
		}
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
	// The docker CLI accepts an empty config file. See LoadFromReader in https://github.com/docker/cli/blob/master/cli/config/configfile/file.go.
	if err := json.NewDecoder(bytes.NewReader(data)).Decode(&config); err != nil && !errors.Is(err, io.EOF) {
		return "", fmt.Errorf("parse the Docker config %s: %w", filepath.ToSlash(configPath), err)
	}
	return config.CurrentContext, nil
}

// dockerContextHost reads the context store of the docker CLI, which keeps each context in
// contexts/meta/<sha256 of its name>/meta.json. See https://github.com/docker/cli/blob/master/cli/context/store/store.go.
func dockerContextHost(configDir, name string) (string, error) {
	sum := sha256.Sum256([]byte(name))
	contextDir := hex.EncodeToString(sum[:])
	data, err := os.ReadFile(filepath.Join(configDir, "contexts", "meta", contextDir, "meta.json"))
	if errors.Is(err, fs.ErrNotExist) {
		return "", contextNotFoundError{name: name}
	}
	if err != nil {
		return "", fmt.Errorf("read the Docker context %q: %w", name, err)
	}
	var meta struct {
		Endpoints struct {
			Docker struct {
				Host          string
				SkipTLSVerify bool
			} `json:"docker"`
		}
	}
	if err := json.Unmarshal(data, &meta); err != nil {
		return "", fmt.Errorf("parse the Docker context %q: %w", name, err)
	}
	endpoint := meta.Endpoints.Docker
	if endpoint.Host == "" {
		return "", fmt.Errorf("the Docker context %q has no Docker endpoint", name)
	}
	source := fmt.Sprintf("the Docker context %q", name)
	// The store keeps the TLS files of the endpoint in contexts/tls/<sha256 of the name>/docker. A stat error other than
	// not-exist also counts as TLS, so that the check fails closed.
	_, err = os.Stat(filepath.Join(configDir, "contexts", "tls", contextDir, "docker"))
	if endpoint.SkipTLSVerify || !errors.Is(err, fs.ErrNotExist) {
		return "", unsupportedDockerEndpointError{source: source, reason: "TLS"}
	}
	if err := checkDockerScheme(source, endpoint.Host); err != nil {
		return "", err
	}
	return endpoint.Host, nil
}

// checkDockerScheme accepts the schemes that the Moby client can use without TLS or the SSH helper of the docker CLI.
func checkDockerScheme(source, host string) error {
	scheme, _, _ := strings.Cut(host, "://")
	switch scheme {
	case "unix", "npipe", "tcp":
		return nil
	default:
		return unsupportedDockerEndpointError{source: source, reason: fmt.Sprintf("the scheme %q", scheme)}
	}
}

func defaultDockerHostForOS() string {
	if runtime.GOOS == "windows" {
		return defaultWindowsDockerHost
	}
	return defaultDockerHost
}
