package artifacts

import (
	"context"
	"fmt"

	"github.com/databricks/cli/bundle"
	"github.com/databricks/cli/bundle/config"
	"github.com/databricks/cli/bundle/libraries"
	"github.com/databricks/cli/libs/diag"
	"github.com/databricks/cli/libs/filer"
	"github.com/databricks/cli/libs/log"
)

func CleanUp() bundle.Mutator {
	return &cleanUp{}
}

// CleanUpKeepingFiles prepares the upload directory without deleting the files already
// in it. A deploy of only some resources uses it: the resources it leaves out still run
// the files of their last deploy.
func CleanUpKeepingFiles() bundle.Mutator {
	return &cleanUp{keepFiles: true}
}

type cleanUp struct {
	keepFiles bool
}

func (m *cleanUp) Name() string {
	return "artifacts.CleanUp"
}

func (m *cleanUp) Apply(ctx context.Context, b *bundle.Bundle) diag.Diagnostics {
	client, uploadPath, diags := libraries.GetFilerForLibrariesCleanup(ctx, b)
	if diags.HasError() {
		return diags
	}

	skipArtifactsCleanup := b.Config.Experimental != nil && config.IsExplicitlyEnabled(b.Config.Experimental.SkipArtifactCleanup)
	b.Telemetry.SkipArtifactCleanup = new(skipArtifactsCleanup)
	if skipArtifactsCleanup {
		log.Info(ctx, "Skip cleaning up artifacts folder")
	} else if m.keepFiles {
		log.Info(ctx, "Skip cleaning up artifacts folder for a partial deploy")
	} else {
		// We intentionally ignore the error because it is not critical to the deployment
		err := client.Delete(ctx, libraries.InternalDirName, filer.DeleteRecursively)
		if err != nil {
			log.Debugf(ctx, "failed to delete %s: %v", uploadPath, err)
		}
	}

	err := client.Mkdir(ctx, libraries.InternalDirName)
	if err != nil {
		return diag.Diagnostics{{
			Severity:  diag.Error,
			Summary:   fmt.Sprintf("unable to create directory for %s: %v", uploadPath, err),
			Detail:    "",
			Locations: nil,
			Paths:     nil,
			ID:        "",
			Cause:     err,
		}}
	}

	return nil
}
