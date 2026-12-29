package workspace

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"path/filepath"
	"time"

	"github.com/databricks/cli/libs/filer"
	"github.com/databricks/databricks-sdk-go"
	"github.com/databricks/databricks-sdk-go/apierr"
	"github.com/databricks/databricks-sdk-go/service/iam"
)

const metadataFileName = "metadata.json"

type WorkspaceMetadata struct {
	Port int `json:"port"`
	// ClusterID is required for Driver Proxy websocket connections (for any compute type, including serverless)
	ClusterID string `json:"cluster_id,omitempty"`
	// UsagePolicyID records the usage policy the server's job was submitted with, so a
	// reconnect can tell whether a running server matches the requested usage policy.
	UsagePolicyID string `json:"usage_policy_id,omitempty"`
	// KeepDetachedProcesses records whether the server's bootstrap notebook will hold the job
	// run open for detached processes after the server exits (--keep-detached-processes), so a
	// reconnect can tell whether a running server honors the requested mode. False, and so
	// absent, when the session did not ask for it.
	KeepDetachedProcesses bool `json:"keep_detached_processes,omitempty"`
	// BaseEnvironment records the resolved serverless base environment the server's job was
	// submitted with, so a reconnect can tell whether a running server matches the requested
	// --base-environment. Empty when the job used an environment version.
	BaseEnvironment string `json:"base_environment,omitempty"`
	// EnvironmentVersion records the serverless environment version the server's job was
	// submitted with, used the same way as BaseEnvironment. 0 when the job used a base environment.
	EnvironmentVersion int `json:"environment_version,omitempty"`
	// Accelerator records the hardware accelerator the server's job was submitted with, used the
	// same way as BaseEnvironment. Empty for CPU.
	Accelerator string `json:"accelerator,omitempty"`
	// EnvironmentRecorded is set by serverless servers that record BaseEnvironment,
	// EnvironmentVersion and Accelerator. Metadata written before these fields existed lacks
	// it, so a reconnect can tell an unrecorded environment from an empty value such as CPU.
	EnvironmentRecorded bool `json:"environment_recorded,omitempty"`
	// AcceleratorPoolID records the pool the server's run reports. Empty when no pool was requested.
	AcceleratorPoolID string `json:"accelerator_pool_id,omitempty"`
	// AcceleratorPoolRecorded is set when AcceleratorPoolID can be trusted: by serverless servers
	// started without a pool, and by those whose run confirmed the requested pool. Metadata from
	// before the field existed lacks it.
	AcceleratorPoolRecorded bool `json:"accelerator_pool_recorded,omitempty"`
	// JobRunID is the run that started the server. Set by servers started with a pool, so a connect
	// can tell the server it just submitted from one an earlier connection left behind.
	JobRunID int64 `json:"job_run_id,omitempty"`
	// MaxClients, ShutdownDelay and ServerTimeout record the lifecycle settings the server's job was
	// submitted with, so a reconnect that asks for different ones can say that the running server keeps
	// its own. ShutdownDelay and ServerTimeout are in nanoseconds.
	MaxClients    int           `json:"max_clients,omitempty"`
	ShutdownDelay time.Duration `json:"shutdown_delay,omitempty"`
	ServerTimeout time.Duration `json:"server_timeout,omitempty"`
	// LifecycleRecorded is set by servers that record the three fields above. Metadata written before
	// they existed lacks it, so a reconnect can tell an unrecorded setting from a zero shutdown delay.
	LifecycleRecorded bool `json:"lifecycle_recorded,omitempty"`
}

// MetadataNotFoundError reports that the session's metadata file does not exist in the
// workspace, so no server has published its metadata yet. Only the metadata file download
// returns it: a not found error from another call, such as the current user lookup, does not
// mean that. The message is the wrapped error's.
type MetadataNotFoundError struct {
	Err error
}

func (e *MetadataNotFoundError) Error() string { return e.Err.Error() }
func (e *MetadataNotFoundError) Unwrap() error { return e.Err }

// GetWorkspaceHomeDir returns the current user's workspace home folder.
func GetWorkspaceHomeDir(ctx context.Context, client *databricks.WorkspaceClient) (string, error) {
	me, err := client.CurrentUser.Me(ctx, iam.MeRequest{})
	if err != nil {
		return "", fmt.Errorf("failed to get current user: %w", err)
	}
	return "/Workspace/Users/" + me.UserName, nil
}

func versionedDir(homeDir, version string) string {
	return filepath.ToSlash(filepath.Join(homeDir, ".databricks/ssh-tunnel", version))
}

func contentDir(homeDir, version, sessionID string) string {
	return filepath.ToSlash(filepath.Join(versionedDir(homeDir, version), sessionID))
}

func GetWorkspaceVersionedDir(ctx context.Context, client *databricks.WorkspaceClient, version string) (string, error) {
	homeDir, err := GetWorkspaceHomeDir(ctx, client)
	if err != nil {
		return "", fmt.Errorf("failed to get workspace root directory: %w", err)
	}
	return versionedDir(homeDir, version), nil
}

// GetWorkspaceContentDir returns the directory for storing session content.
// sessionID is the unique identifier for the session (cluster ID for dedicated clusters, connection name for serverless).
func GetWorkspaceContentDir(ctx context.Context, client *databricks.WorkspaceClient, version, sessionID string) (string, error) {
	homeDir, err := GetWorkspaceHomeDir(ctx, client)
	if err != nil {
		return "", fmt.Errorf("failed to get versioned workspace directory: %w", err)
	}
	return contentDir(homeDir, version, sessionID), nil
}

// GetWorkspaceMetadata loads session metadata from the workspace.
// sessionID is the unique identifier for the session (cluster ID for dedicated clusters, connection name for serverless).
func GetWorkspaceMetadata(ctx context.Context, client *databricks.WorkspaceClient, version, sessionID string) (*WorkspaceMetadata, error) {
	contentDir, err := GetWorkspaceContentDir(ctx, client, version, sessionID)
	if err != nil {
		return nil, fmt.Errorf("failed to get workspace content directory: %w", err)
	}

	metadataPath := filepath.ToSlash(filepath.Join(contentDir, metadataFileName))

	content, err := client.Workspace.Download(ctx, metadataPath)
	if err != nil {
		err = fmt.Errorf("failed to download metadata file: %w", err)
		if errors.Is(err, apierr.ErrNotFound) {
			return nil, &MetadataNotFoundError{Err: err}
		}
		return nil, err
	}
	defer content.Close()

	metadataBytes, err := io.ReadAll(content)
	if err != nil {
		return nil, fmt.Errorf("failed to read metadata content: %w", err)
	}

	var metadata WorkspaceMetadata
	err = json.Unmarshal(metadataBytes, &metadata)
	if err != nil {
		return nil, fmt.Errorf("failed to parse metadata JSON: %w", err)
	}

	return &metadata, nil
}

// SaveWorkspaceMetadata saves session metadata under the given workspace home.
// sessionID is the unique identifier for the session (cluster ID for dedicated clusters, connection name for serverless).
func SaveWorkspaceMetadata(ctx context.Context, client *databricks.WorkspaceClient, homeDir, version, sessionID string, metadata *WorkspaceMetadata) error {
	metadataBytes, err := json.Marshal(metadata)
	if err != nil {
		return fmt.Errorf("failed to marshal metadata: %w", err)
	}

	workspaceFiler, err := filer.NewWorkspaceFilesClient(client, contentDir(homeDir, version, sessionID))
	if err != nil {
		return fmt.Errorf("failed to create workspace files client: %w", err)
	}

	err = workspaceFiler.Write(ctx, metadataFileName, bytes.NewReader(metadataBytes), filer.OverwriteIfExists, filer.CreateParentDirectories)
	if err != nil {
		return fmt.Errorf("failed to write metadata file: %w", err)
	}
	return nil
}
