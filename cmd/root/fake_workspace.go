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
// reason, if not empty, says what.
func RefuseInFakeWorkspace(cmd *cobra.Command, reason string) error {
	if !fakeworkspace.GetMode(cmd.Context()).Enabled {
		return nil
	}
	return fakeworkspace.NotSupportedError{Command: cmd.CommandPath(), Reason: reason}
}

// fakeWorkspaceAnnotation says whether a command, and the commands below it, run in fake
// workspace mode. A command with no such mark on it or above it refuses to run in the mode.
const fakeWorkspaceAnnotation = "fake_workspace"

const (
	fakeWorkspaceRuns    = "runs"
	fakeWorkspaceRefuses = "refuses"
)

// RunsInFakeWorkspace marks cmd and the commands below it as running in fake workspace mode:
// their clients come from MustWorkspaceClient or the bundle, which go through the fake. Mark a
// command only once every command below it does that or is marked with RefusesInFakeWorkspace.
func RunsInFakeWorkspace(cmd *cobra.Command) {
	setFakeWorkspaceAnnotation(cmd, fakeWorkspaceRuns)
}

// RefusesInFakeWorkspace marks cmd and the commands below it as refusing to run in fake
// workspace mode, inside a command marked with RunsInFakeWorkspace.
func RefusesInFakeWorkspace(cmd *cobra.Command) {
	setFakeWorkspaceAnnotation(cmd, fakeWorkspaceRefuses)
}

func setFakeWorkspaceAnnotation(cmd *cobra.Command, value string) {
	if cmd.Annotations == nil {
		cmd.Annotations = map[string]string{}
	}
	cmd.Annotations[fakeWorkspaceAnnotation] = value
}

// RunsInFakeWorkspaceMode reports whether cmd runs in fake workspace mode: the nearest mark on
// it or above it says so.
func RunsInFakeWorkspaceMode(cmd *cobra.Command) bool {
	// Cobra adds its help command to the root when the CLI runs. It only prints help.
	if cmd.Name() == "help" && cmd.HasParent() && !cmd.Parent().HasParent() {
		return true
	}
	for c := cmd; c != nil; c = c.Parent() {
		switch c.Annotations[fakeWorkspaceAnnotation] {
		case fakeWorkspaceRuns:
			return true
		case fakeWorkspaceRefuses:
			return false
		}
	}
	return false
}

// checkFakeWorkspaceCommand refuses cmd in fake workspace mode unless it is marked to run in it.
func checkFakeWorkspaceCommand(cmd *cobra.Command) error {
	if RunsInFakeWorkspaceMode(cmd) {
		return nil
	}
	return RefuseInFakeWorkspace(cmd, "")
}

// errRealClientInFakeWorkspace guards the constructors of real clients: in fake workspace mode
// every path to them returns earlier, so reaching one is a bug that must not reach the network.
var errRealClientInFakeWorkspace = errors.New("internal error: a client for a real workspace or account was requested in fake workspace mode")

// errBundleClientNotFake guards against a bundle whose client was built outside the fake.
var errBundleClientNotFake = errors.New("fake workspace mode: the bundle's workspace client is not on the fake workspace")

// fakeWorkspaceClient builds the workspace client of a command outside a bundle in fake
// workspace mode. cfg says which workspace the command targets, as in real mode; only that
// workspace's identity is taken from it. The client talks to the fake standing in for that
// workspace and holds no credential, so there is nothing to authenticate and no profile to
// prompt for.
func fakeWorkspaceClient(ctx context.Context, cfg *config.Config) (*databricks.WorkspaceClient, error) {
	fakeCfg, err := FakeWorkspaceConfig(ctx, cfg)
	if err != nil {
		return nil, err
	}
	return databricks.NewWorkspaceClient((*databricks.Config)(fakeCfg))
}

// TargetsAccount reports whether err, from FakeWorkspaceConfig, says that the configuration
// targets an account rather than a workspace.
func TargetsAccount(err error) bool {
	_, accountOnly := errors.AsType[ErrAccountOnlyProfile](err)
	return accountOnly || errors.Is(err, errNotWorkspaceClient)
}

// FakeWorkspaceConfig returns the configuration of a client on the fake standing in for the
// workspace that cfg targets, in fake workspace mode. cfg is resolved as in real mode, without
// the network, and only the workspace's identity is taken from it.
func FakeWorkspaceConfig(ctx context.Context, cfg *config.Config) (*config.Config, error) {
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
	return fakeCfg, nil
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
