package configsync

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"strings"

	"github.com/databricks/cli/bundle"
	"github.com/databricks/cli/libs/atomicfile"
	"github.com/databricks/cli/libs/telemetry"
	"github.com/databricks/cli/libs/telemetry/protos"
)

// FileChange represents a change to a bundle configuration file
type FileChange struct {
	Path            string `json:"path"`
	OriginalContent string `json:"originalContent"`
	ModifiedContent string `json:"modifiedContent"`
}

// SyncStatus is the outcome the JSON caller (DABs in the Workspace) branches on.
type SyncStatus string

const (
	StatusSuccess SyncStatus = "success"
	// StatusPartial: some remote changes could not be synced and are listed in
	// SkippedChanges. Files and Changes hold the edits that were synced.
	StatusPartial SyncStatus = "partial"
	// StatusSkipped: nothing to sync against (state missing, or no selector
	// matched a deployed resource) or into (the target was renamed or removed
	// since the last deploy). Not an error for the caller.
	StatusSkipped SyncStatus = "skipped"
	StatusFailed  SyncStatus = "failed"
)

const (
	SkipReasonClusterPolicyNotFound                = "cluster_policy_not_found"
	SkipReasonClusterPolicyPermissionDenied        = "cluster_policy_permission_denied"
	SkipReasonClusterPolicyReadFailed              = "cluster_policy_read_failed"
	SkipReasonPermissionsPermissionDenied          = "permissions_permission_denied"
	SkipReasonPermissionsReadFailed                = "permissions_read_failed"
	SkipReasonServicePrincipalPermissionsNotMapped = "permissions_service_principal_not_mapped"
	SkipReasonAmbiguousPermissions                 = "permissions_ambiguous"
	SkipReasonConfigOnlyFields                     = "config_only_fields"
	SkipReasonUnappliedChanges                     = "unapplied_changes"
	SkipReasonResourceNotInConfig                  = "resource_not_in_config"
)

// SkippedChange identifies a resource left unchanged because its remote changes
// could not be classified safely, whose remote permissions could not be read, or
// with a change left unapplied, such as one that would drop fields only the config sets.
type SkippedChange struct {
	ResourceKey string   `json:"resourceKey"`
	Reason      string   `json:"reason"`
	PolicyID    string   `json:"policyId,omitempty"`
	Error       string   `json:"error,omitempty"`
	Entries     []string `json:"entries,omitempty"`
}

func (s SkippedChange) describe() string {
	switch s.Reason {
	case SkipReasonClusterPolicyNotFound:
		return fmt.Sprintf("Left %s unchanged: cluster policy %s was not found.", s.ResourceKey, s.PolicyID)
	case SkipReasonClusterPolicyPermissionDenied:
		return fmt.Sprintf("Left %s unchanged: no permission to read cluster policy %s.", s.ResourceKey, s.PolicyID)
	case SkipReasonPermissionsPermissionDenied:
		return fmt.Sprintf("Left the permissions of %s unchanged: no permission to read them.", s.ResourceKey)
	case SkipReasonPermissionsReadFailed:
		return fmt.Sprintf("Left the permissions of %s unchanged: they could not be read: %s", s.ResourceKey, s.Error)
	case SkipReasonServicePrincipalPermissionsNotMapped:
		return fmt.Sprintf("Left the permissions of %s unchanged: service principal role changes cannot be mapped to config entries.", s.ResourceKey)
	case SkipReasonAmbiguousPermissions:
		return fmt.Sprintf("Left entries of %s unchanged: %s: %s. Edit these entries by hand.", s.ResourceKey, ambiguousPermissionsReason, strings.Join(s.Entries, ", "))
	case SkipReasonConfigOnlyFields:
		return fmt.Sprintf("Left some changes to %s unapplied: replacing them as a whole would drop fields only the config sets.", s.ResourceKey)
	case SkipReasonUnappliedChanges:
		return fmt.Sprintf("Left some changes to %s unapplied, listed below with their reasons.", s.ResourceKey)
	case SkipReasonResourceNotInConfig:
		return fmt.Sprintf("Left %s unchanged: it was renamed or removed in the configuration since the last deploy.", s.ResourceKey)
	default:
		return fmt.Sprintf("Left %s unchanged: cluster policy %s could not be read: %s", s.ResourceKey, s.PolicyID, s.Error)
	}
}

// DiffOutput represents the complete output of the config-remote-sync command
type DiffOutput struct {
	Status         SyncStatus                                 `json:"status"`
	Error          string                                     `json:"error,omitempty"`
	ErrorCode      protos.BundleConfigRemoteSyncErrorCategory `json:"errorCode,omitempty"`
	Files          []FileChange                               `json:"files"`
	Changes        Changes                                    `json:"changes"`
	SkippedChanges []SkippedChange                            `json:"skippedChanges,omitempty"`
}

// WriteResult renders the result and records the error payload on stats for
// telemetry. In JSON mode the process never fails: the outcome is carried in
// DiffOutput.Status so the caller branches on it, not the exit code. Text mode
// returns the error so the CLI still fails loudly for humans.
func WriteResult(out io.Writer, jsonOutput bool, stats *Stats, files []FileChange, changes Changes, skipped []SkippedChange, err error) error {
	status := StatusSuccess
	if len(skipped) > 0 {
		status = StatusPartial
	}
	// Read before the fallback below so unclassified errors carry no code.
	errorCode := stats.ErrorCategory
	if err != nil {
		if stats.ErrorCategory == "" {
			stats.ErrorCategory = protos.BundleConfigRemoteSyncErrorCategoryBundleLoadFailed
		}
		if stats.ErrorMessage == "" {
			stats.ErrorMessage = telemetry.ScrubErrorMessage(err.Error())
		}
		// A selector that matched nothing, or a target that is gone: nothing to sync, not a failure.
		if errors.Is(err, ErrNoMatchingSelector) || errorCode == protos.BundleConfigRemoteSyncErrorCategoryTargetNotInConfig {
			status = StatusSkipped
		} else {
			status = StatusFailed
		}
	}

	if !jsonOutput {
		if err != nil {
			return err
		}
		if len(skipped) > 0 {
			_, _ = fmt.Fprintln(out, "Sync is incomplete: some remote changes were skipped.")
			for _, skip := range skipped {
				_, _ = fmt.Fprintln(out, skip.describe())
			}
		}
		if len(files) == 0 && len(skipped) > 0 {
			_, _ = fmt.Fprintln(out, "No changes could be synced.")
			if len(changes) == 0 {
				return nil
			}
		}
		_, _ = io.WriteString(out, FormatTextOutput(changes))
		_, _ = out.Write([]byte{'\n'})
		return nil
	}

	output := DiffOutput{Status: status, Files: files, Changes: changes, SkippedChanges: skipped}
	if output.Changes == nil {
		// Serialize as {} rather than null so a consumer can iterate it unconditionally.
		output.Changes = Changes{}
	}
	if err != nil {
		output.Error = err.Error()
		output.ErrorCode = errorCode
	}
	result, marshalErr := json.MarshalIndent(output, "", "  ")
	if marshalErr != nil {
		// Cannot produce JSON: fail rather than emit a partial contract.
		stats.ErrorCategory = protos.BundleConfigRemoteSyncErrorCategoryOutputFailed
		stats.ErrorMessage = telemetry.ScrubErrorMessage(marshalErr.Error())
		return fmt.Errorf("failed to marshal output: %w", marshalErr)
	}
	_, _ = out.Write(result)
	_, _ = out.Write([]byte{'\n'})
	return nil
}

// SaveFiles writes all file changes to disk.
func SaveFiles(ctx context.Context, b *bundle.Bundle, files []FileChange) error {
	for _, file := range files {
		err := atomicfile.Write(file.Path, []byte(file.ModifiedContent), 0o644, atomicfile.MkDir(0o755))
		if err != nil {
			return err
		}
	}
	return nil
}
