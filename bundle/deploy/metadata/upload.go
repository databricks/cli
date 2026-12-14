package metadata

import (
	"bytes"
	"context"
	"encoding/json"
	"path"

	"github.com/databricks/cli/bundle"
	"github.com/databricks/cli/libs/diag"
	"github.com/databricks/cli/libs/filer"
	"github.com/databricks/cli/libs/retry/retryfiler"
)

const MetadataFileName = "metadata.json"

func metadataFilePath(b *bundle.Bundle) string {
	return path.Join(b.Config.Workspace.StatePath, MetadataFileName)
}

type upload struct{}

func Upload() bundle.Mutator {
	return &upload{}
}

func (m *upload) Name() string {
	return "metadata.Upload"
}

func (m *upload) Apply(ctx context.Context, b *bundle.Bundle) diag.Diagnostics {
	workspaceFiler, err := filer.NewWorkspaceFilesClient(b.WorkspaceClient(ctx), b.Config.Workspace.StatePath)
	if err != nil {
		return diag.FromErr(err)
	}
	f := retryfiler.New(workspaceFiler)

	metadata, err := json.MarshalIndent(b.Metadata, "", "  ")
	if err != nil {
		return diag.FromErr(err)
	}

	return diag.FromErr(f.Write(ctx, MetadataFileName, bytes.NewReader(metadata), filer.CreateParentDirectories, filer.OverwriteIfExists))
}
