package aircmd

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"maps"
	"path"
	"slices"
	"strings"

	"github.com/databricks/cli/cmd/air/internal/airio"
	"github.com/databricks/cli/libs/filer"
	"go.yaml.in/yaml/v4"
	"golang.org/x/sync/errgroup"
)

// Launch artifact basenames, uploaded into the run's cli_launch directory. The
// server-side launcher derives requirements.yaml / hyperparameters.yaml from the
// same directory, so these names are part of the contract.
const (
	trainingConfigName  = airio.TrainingConfigName
	commandScriptName   = "command.sh"
	hyperparametersName = "hyperparameters.yaml"
	envVarsName         = "env_vars.json"
	secretEnvVarsName   = "secret_env_vars.json"
)

// optionalLaunchArtifacts are the launch artifacts buildArtifacts writes only when
// the config calls for them. Keep in sync with buildArtifacts: convert-to-dabs
// removes the ones a forced re-conversion no longer writes.
var optionalLaunchArtifacts = []string{commandScriptName, hyperparametersName, envVarsName, secretEnvVarsName}

const maxConfigYAMLBytes = airio.MaxConfigYAMLBytes

// uploadItem is a single artifact to write into the launch directory.
type uploadItem struct {
	name string
	data []byte
}

// fileWriter is the subset of filer.Filer the upload path needs; a narrow
// interface keeps buildArtifacts/upload testable without a live workspace.
type fileWriter interface {
	Mkdir(ctx context.Context, name string) error
	Write(ctx context.Context, name string, reader io.Reader, mode ...filer.WriteMode) error
}

// buildArtifacts assembles the files to upload for a run: the final config, the
// inline command as a script, and hyperparameters.
//
// Dependencies are not uploaded here; they ride inline on the serverless
// environment's spec.dependencies (see buildSubmitPayload).
func buildArtifacts(cfg *runConfig) ([]uploadItem, error) {
	configData := cfg.artifactYAML
	if len(configData) == 0 {
		return nil, errors.New("serialized config YAML is unavailable")
	}
	if len(configData) > maxConfigYAMLBytes {
		return nil, fmt.Errorf("config YAML is %.2f MB, over the %d MB limit; reduce 'parameters' or 'command'",
			float64(len(configData))/(1024*1024), maxConfigYAMLBytes/(1024*1024))
	}

	items := []uploadItem{
		{trainingConfigName, configData},
	}
	if cfg.Command != nil {
		items = append(items, uploadItem{commandScriptName, []byte(*cfg.Command)})
	}

	var hyperparameters []byte
	if len(cfg.Parameters) > 0 {
		data, err := yaml.Marshal(cfg.Parameters)
		if err != nil {
			return nil, fmt.Errorf("failed to serialize parameters: %w", err)
		}
		hyperparameters = data
		items = append(items, uploadItem{hyperparametersName, hyperparameters})
	}

	// The ai_runtime_task proto carries no inline env vars or secrets; stage them
	// as JSON files co-located with command.sh for the server-side launcher.
	if len(cfg.EnvVariables) > 0 {
		data, err := json.Marshal(envVarEntries(cfg.EnvVariables))
		if err != nil {
			return nil, fmt.Errorf("failed to serialize env_variables: %w", err)
		}
		items = append(items, uploadItem{envVarsName, data})
	}
	if len(cfg.Secrets) > 0 {
		data, err := json.Marshal(secretEnvVarEntries(cfg.Secrets))
		if err != nil {
			return nil, fmt.Errorf("failed to serialize secrets: %w", err)
		}
		items = append(items, uploadItem{secretEnvVarsName, data})
	}

	for _, container := range cfg.Containers {
		dir := path.Join("containers", container.Name)
		items = append(items, uploadItem{path.Join(dir, commandScriptName), []byte(*container.Command)})
		if len(hyperparameters) > 0 {
			items = append(items, uploadItem{path.Join(dir, hyperparametersName), hyperparameters})
		}
		plain, secrets := containerEnvironmentEntries(cfg, container)
		if len(plain) > 0 {
			data, err := json.Marshal(envVarEntries(plain))
			if err != nil {
				return nil, fmt.Errorf("failed to serialize environment variables for container %q: %w", container.Name, err)
			}
			items = append(items, uploadItem{path.Join(dir, envVarsName), data})
		}
		if len(secrets) > 0 {
			data, err := json.Marshal(secretEnvVarEntries(secrets))
			if err != nil {
				return nil, fmt.Errorf("failed to serialize secret environment variables for container %q: %w", container.Name, err)
			}
			items = append(items, uploadItem{path.Join(dir, secretEnvVarsName), data})
		}
	}

	return items, nil
}

func containerEnvironmentEntries(cfg *runConfig, container containerConfig) (map[string]string, map[string]string) {
	plain := maps.Clone(cfg.EnvVariables)
	secrets := maps.Clone(cfg.Secrets)
	if plain == nil {
		plain = map[string]string{}
	}
	if secrets == nil {
		secrets = map[string]string{}
	}
	if container.EnvironmentVariables == nil {
		return plain, secrets
	}
	for name, value := range container.EnvironmentVariables.Variables {
		delete(plain, name)
		delete(secrets, name)
		match := secretTemplateRe().FindStringSubmatch(value)
		if match != nil {
			secrets[name] = match[1] + "/" + match[2]
		} else {
			plain[name] = value
		}
	}
	return plain, secrets
}

// envVarEntry is one entry in env_vars.json.
type envVarEntry struct {
	Name  string `json:"name"`
	Value string `json:"value"`
}

// secretEnvVarEntry is one entry in secret_env_vars.json. The YAML side is
// {ENV_VAR: "scope/key"}; the launcher wants the split form.
type secretEnvVarEntry struct {
	Name        string `json:"name"`
	SecretScope string `json:"secret_scope"`
	SecretKey   string `json:"secret_key"`
}

// envVarEntries renders env_variables sorted by name for deterministic output.
func envVarEntries(vars map[string]string) []envVarEntry {
	out := make([]envVarEntry, 0, len(vars))
	for _, name := range slices.Sorted(maps.Keys(vars)) {
		out = append(out, envVarEntry{Name: name, Value: vars[name]})
	}
	return out
}

// secretEnvVarEntries renders secrets sorted by name for deterministic output.
func secretEnvVarEntries(secrets map[string]string) []secretEnvVarEntry {
	out := make([]secretEnvVarEntry, 0, len(secrets))
	for _, name := range slices.Sorted(maps.Keys(secrets)) {
		scope, key, _ := strings.Cut(secrets[name], "/")
		out = append(out, secretEnvVarEntry{Name: name, SecretScope: scope, SecretKey: key})
	}
	return out
}

// uploadArtifacts creates the launch directory once, then writes all artifacts
// concurrently. Each write overwrites an existing file but does not repeat parent
// directory creation.
//
// TODO(DABs): this client-side upload could move onto libs/sync / a bundle deploy
// so the CLI reuses DABs' file-staging machinery instead of writing files itself.
func uploadArtifacts(ctx context.Context, w fileWriter, items []uploadItem) error {
	if err := mkdirArtifactDirs(ctx, w, items); err != nil {
		return err
	}
	return writeArtifacts(ctx, w, items)
}

// mkdirArtifactDirs creates the launch dir and every subdirectory the items need.
func mkdirArtifactDirs(ctx context.Context, w fileWriter, items []uploadItem) error {
	if err := mkdirLaunchDir(ctx, w); err != nil {
		return err
	}
	return mkdirArtifactSubdirs(ctx, w, items)
}

// mkdirLaunchDir creates the run's launch dir.
func mkdirLaunchDir(ctx context.Context, w fileWriter) error {
	if err := w.Mkdir(ctx, "."); err != nil {
		return fmt.Errorf("failed to create launch directory: %w", err)
	}
	return nil
}

// mkdirArtifactSubdirs creates each subdirectory the items need. The launch dir must exist.
func mkdirArtifactSubdirs(ctx context.Context, w fileWriter, items []uploadItem) error {
	directories := map[string]struct{}{}
	for _, item := range items {
		if dir := path.Dir(item.name); dir != "." {
			directories[dir] = struct{}{}
		}
	}
	for _, dir := range slices.Sorted(maps.Keys(directories)) {
		if err := w.Mkdir(ctx, dir); err != nil {
			return fmt.Errorf("failed to create launch directory %s: %w", dir, err)
		}
	}
	return nil
}

// writeArtifacts writes the items in parallel. The directories must already exist.
func writeArtifacts(ctx context.Context, w fileWriter, items []uploadItem) error {
	group, groupCtx := errgroup.WithContext(ctx)
	for _, item := range items {
		group.Go(func() error {
			if err := w.Write(groupCtx, item.name, bytes.NewReader(item.data), filer.OverwriteIfExists); err != nil {
				return fmt.Errorf("failed to upload %s: %w", item.name, err)
			}
			return nil
		})
	}
	return group.Wait()
}
