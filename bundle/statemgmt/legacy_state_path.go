package statemgmt

import (
	"context"
	"fmt"
	"path"
	"strconv"
	"strings"

	"github.com/databricks/cli/bundle"
	"github.com/databricks/cli/bundle/deploy"
	"github.com/databricks/cli/libs/diag"
	"github.com/databricks/cli/libs/filer"
	"github.com/databricks/cli/libs/logdiag"
	"github.com/databricks/cli/libs/retry/retryfiler"
)

// checkLegacyStatePath fails when the bundle is deployed only at the state path earlier
// CLI versions used for it (see bundle.Bundle.LegacyStatePath). Deploying at the new path
// would leave that deployment behind and create every resource a second time, so the
// user picks one of the two paths by quoting the number. A bundle that has state at the
// new path, or at neither path, is not affected.
func checkLegacyStatePath(ctx context.Context, b *bundle.Bundle) {
	if b.LegacyStatePath == "" {
		return
	}

	current, err := deploy.StateFiler(ctx, b)
	if err != nil {
		logdiag.LogError(ctx, err)
		return
	}
	deployed, err := hasRemoteState(ctx, b, current)
	if err != nil || deployed {
		logErr(ctx, b.Config.Workspace.StatePath, err)
		return
	}

	legacy, err := filer.NewWorkspaceFilesClient(b.WorkspaceClient(ctx), b.LegacyStatePath)
	if err != nil {
		logdiag.LogError(ctx, err)
		return
	}
	deployedAtLegacy, err := hasRemoteState(ctx, b, retryfiler.New(legacy))
	if err != nil || !deployedAtLegacy {
		logErr(ctx, b.LegacyStatePath, err)
		return
	}

	logdiag.LogDiag(ctx, legacyStatePathDiag(b))
}

func logErr(ctx context.Context, statePath string, err error) {
	if err != nil {
		logdiag.LogError(ctx, fmt.Errorf("reading state at %s: %w", statePath, err))
	}
}

// hasRemoteState reports whether f holds a direct or a Terraform state file.
func hasRemoteState(ctx context.Context, b *bundle.Bundle, f filer.Filer) (bool, error) {
	remotePathDirect, _ := b.StateFilenameDirect(ctx)
	remotePathTerraform, _ := b.StateFilenameTerraform(ctx)
	for _, name := range []string{remotePathDirect, remotePathTerraform} {
		state, err := _filerRead(ctx, f, name)
		if err != nil {
			return false, err
		}
		if state != nil {
			return true, nil
		}
	}
	return false, nil
}

func legacyStatePathDiag(b *bundle.Bundle) diag.Diagnostic {
	var lines []string
	var keep, renew []string
	var locations []diag.Location
	for _, c := range b.LegacyStatePathCauses {
		lines = append(lines, fmt.Sprintf("  %s: %s, which earlier versions read as %q", c.Path, c.Text, c.Legacy))
		keep = append(keep, strconv.Quote(c.Legacy))
		renew = append(renew, strconv.Quote(c.Text))
		if c.Location.File != "" {
			locations = append(locations, c.Location)
		}
	}

	detail := fmt.Sprintf("This bundle is deployed at %s, where earlier CLI versions put it. This version keeps unquoted numbers as written, which moves the bundle to %s, where no deployment exists yet.\n",
		path.Dir(b.LegacyStatePath), path.Dir(b.Config.Workspace.StatePath))
	if len(lines) > 0 {
		detail += "\nThe unquoted numbers that move it:\n" + strings.Join(lines, "\n") + "\n"
		detail += fmt.Sprintf("\nTo keep using the existing deployment, quote each number as earlier versions read it: %s.", strings.Join(keep, ", "))
		detail += fmt.Sprintf(" To deploy a new copy at the new path and leave the existing one as it is, quote each number as written: %s.", strings.Join(renew, ", "))
	} else {
		detail += "\nQuote the unquoted numbers in the bundle name, the workspace paths and the variables they use, either as earlier versions read them, to keep using the existing deployment, or as written, to deploy a new copy."
	}

	return diag.Diagnostic{
		Severity:  diag.Error,
		Summary:   "the bundle would move to a new workspace path because unquoted numbers are now kept as written",
		Detail:    detail,
		Locations: locations,
	}
}
