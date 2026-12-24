package statemgmt

import (
	"context"
	"errors"
	"fmt"
	"io/fs"
	"strings"

	"github.com/databricks/cli/bundle"
	"github.com/databricks/cli/bundle/config"
	"github.com/databricks/cli/bundle/deploy"
	"github.com/databricks/cli/libs/diag"
	"github.com/databricks/cli/libs/filer"
	"github.com/databricks/cli/libs/logdiag"
	"github.com/databricks/cli/libs/retry/retryfiler"
)

// CheckLegacyStatePath fails when the bundle is deployed only at a state path an earlier CLI
// version used for it: one where an unquoted number in the path (the bundle name, a variable
// in root_path) had the formatted text earlier versions used instead of the text as written.
// Using the new path would leave that deployment behind and deploy every resource again, so
// the user is asked to quote the number as earlier versions read it. A bundle with state at
// the current path, or at no candidate path, is not affected.
//
// states are the state files readStates found, or nil if the caller read none; when they
// include a remote one, the current path is known to be deployed and nothing is read.
// Otherwise the check stats the state files at the current path and at each candidate path.
// Bundles whose state path contains no such number make no request.
func CheckLegacyStatePath(ctx context.Context, b *bundle.Bundle, states []*StateDesc) {
	statePath := b.Config.Workspace.StatePath
	candidates := config.LegacyCandidates(statePath, b.Config.LegacyNumberTexts())
	if len(candidates) == 0 {
		return
	}
	for _, s := range states {
		if !s.IsLocal {
			return
		}
	}

	current, err := deploy.StateFiler(ctx, b)
	if err != nil {
		logdiag.LogError(ctx, err)
		return
	}
	deployed, err := hasStateFile(ctx, b, current)
	if err != nil {
		logdiag.LogError(ctx, fmt.Errorf("reading state at %s: %w", statePath, err))
		return
	}
	if deployed {
		return
	}

	for _, legacyPath := range candidates {
		f, err := filer.NewWorkspaceFilesClient(b.WorkspaceClient(ctx), legacyPath)
		if err != nil {
			logdiag.LogError(ctx, err)
			return
		}
		deployed, err := hasStateFile(ctx, b, retryfiler.New(f))
		if err != nil {
			logdiag.LogError(ctx, fmt.Errorf("reading state at %s: %w", legacyPath, err))
			return
		}
		if deployed {
			logdiag.LogDiag(ctx, legacyStatePathDiag(statePath, legacyPath, b.Config.LegacyNumberTexts()))
			return
		}
	}
}

// hasStateFile reports whether f holds a direct or a Terraform state file.
func hasStateFile(ctx context.Context, b *bundle.Bundle, f filer.Filer) (bool, error) {
	remotePathDirect, _ := b.StateFilenameDirect(ctx)
	remotePathTerraform, _ := b.StateFilenameTerraform(ctx)
	for _, name := range []string{remotePathDirect, remotePathTerraform} {
		_, err := f.Stat(ctx, name)
		if errors.Is(err, fs.ErrNotExist) {
			continue
		}
		if err != nil {
			return false, err
		}
		return true, nil
	}
	return false, nil
}

func legacyStatePathDiag(statePath, legacyPath string, texts []config.LegacyNumberText) diag.Diagnostic {
	causes := config.LegacyNumberCauses(statePath, legacyPath, texts)

	var lines, quoted []string
	var locations []diag.Location
	for _, c := range causes {
		hint := config.LegacyNumberHint(c, legacyPath)
		lines = append(lines, fmt.Sprintf("  %s: %s, which earlier versions read as %s", c.Path, c.Text, hint))
		quoted = append(quoted, hint)
		if c.Location.File != "" {
			locations = append(locations, c.Location)
		}
	}

	detail := fmt.Sprintf("Earlier CLI versions keep this bundle's state at %s. This version keeps unquoted numbers as written, so it looks for the state at %s, where there is none, and would deploy every resource again.\n", legacyPath, statePath)
	if len(lines) > 0 {
		detail += "\nThe unquoted numbers in the path:\n" + strings.Join(lines, "\n") + "\n"
		detail += fmt.Sprintf("\nTo keep using the existing deployment, quote each number as earlier versions read it: %s.", strings.Join(quoted, ", "))
	} else {
		detail += "\nTo keep using the existing deployment, quote the numbers in the bundle name and the workspace paths as earlier versions read them."
	}

	return diag.Diagnostic{
		Severity:  diag.Error,
		Summary:   "this bundle is deployed at a workspace path that unquoted numbers no longer lead to",
		Detail:    detail,
		Locations: locations,
	}
}
