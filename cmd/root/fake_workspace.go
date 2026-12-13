package root

import (
	"context"
	"errors"
	"os"

	"github.com/databricks/cli/bundle"
	"github.com/databricks/cli/libs/databrickscfg/profile"
	"github.com/databricks/cli/libs/fakeworkspace"
	"github.com/databricks/cli/libs/httptransport"
	"github.com/databricks/databricks-sdk-go"
	"github.com/databricks/databricks-sdk-go/config"
	"github.com/spf13/cobra"
)

// RefuseInFakeWorkspace returns an error naming cmd if fake workspace mode is on, and nil
// otherwise. A command calls it when it would reach something the fake does not stand in for.
func RefuseInFakeWorkspace(cmd *cobra.Command) error {
	return refuseInFakeWorkspace(cmd, "")
}

func refuseInFakeWorkspace(cmd *cobra.Command, reason string) error {
	if !fakeworkspace.GetMode(cmd.Context()).Enabled {
		return nil
	}
	return fakeworkspace.NotSupportedError{Command: cmd.CommandPath(), Reason: reason}
}

// errBundleClientNotFake guards against a bundle whose client was built outside the fake.
var errBundleClientNotFake = errors.New("fake workspace mode: the bundle's workspace client is not on the fake workspace")

// fakeWorkspaceClient builds the workspace client of a command outside a bundle in fake
// workspace mode. cfg says which workspace the command targets, as in real mode; only that
// workspace's identity is taken from it. The client talks to the fake standing in for that
// workspace and holds no credential, so there is nothing to authenticate and no profile to
// prompt for.
func fakeWorkspaceClient(ctx context.Context, cfg *config.Config) (*databricks.WorkspaceClient, error) {
	id, err := fakeworkspace.ResolveIdentity(ctx, cfg)
	if err != nil {
		return nil, err
	}

	// The checks real mode makes without the network still apply, so that a command fails
	// here as it would against the real workspace. An account host lets MustAnyClient fall
	// through to the account client, which refuses in this mode.
	if cfg.HostType() == config.AccountHost { //nolint:staticcheck // As in workspaceClientOrPrompt.
		return nil, errNotWorkspaceClient
	}
	if cfg.Profile != "" && cfg.AccountID != "" && (cfg.WorkspaceID == "" || cfg.WorkspaceID == profile.WorkspaceIDNone) {
		return nil, accountOnlyProfileError(cfg)
	}

	root, err := fakeWorkspaceRoot(ctx)
	if err != nil {
		return nil, err
	}
	s, err := fakeworkspace.Open(ctx, id, root)
	if err != nil {
		return nil, err
	}

	fakeCfg := s.NewConfig()
	setRetriedDeleteTransport(fakeCfg)
	httptransport.RetryReads(fakeCfg)
	return databricks.NewWorkspaceClient((*databricks.Config)(fakeCfg))
}

// fakeWorkspaceRoot is the directory a command outside a bundle keeps its fake under: the
// bundle root above the working directory, so that it sees what the bundle deployed, else
// the working directory.
func fakeWorkspaceRoot(ctx context.Context) (string, error) {
	root, diags := bundle.TryGetRoot(ctx)
	if err := diags.Error(); err != nil {
		return "", err
	}
	if root != "" {
		return root, nil
	}
	return os.Getwd()
}
