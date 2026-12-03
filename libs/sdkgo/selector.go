package sdkgo

import (
	"context"
	"fmt"

	"github.com/databricks/cli/libs/env"
	"github.com/databricks/cli/libs/log"
)

// EnvVar names the environment variable that selects the Go SDK of the commands that support
// both SDKs.
const EnvVar = "DATABRICKS_CLI_GO_SDK"

const (
	legacySDK  = "legacy"
	modularSDK = "modular"
)

// UseModular reports whether the commands of group use the modular Go SDK. With
// DATABRICKS_CLI_GO_SDK unset, group uses its entry in modularByDefault; "legacy" and
// "modular" select that SDK for every command that supports both. Any other value is an
// error, which the command returns before it sends a request. Only the environment decides:
// the CLI never switches SDKs by itself, as after a failure.
func UseModular(ctx context.Context, group string) (bool, error) {
	return useModular(ctx, group, modularByDefault)
}

func useModular(ctx context.Context, group string, defaults map[string]bool) (bool, error) {
	modular, err := selectModular(ctx, group, defaults)
	if err != nil {
		return false, err
	}
	logSelection(ctx, group, modular)
	return modular, nil
}

// selectModular is UseModular without its debug log.
func selectModular(
	ctx context.Context, group string, defaults map[string]bool,
) (bool, error) {
	switch value := env.Get(ctx, EnvVar); value {
	case "":
		return defaults[group], nil
	case legacySDK:
		return false, nil
	case modularSDK:
		return true, nil
	default:
		return false, fmt.Errorf("invalid value %q for %s: valid values are %q and %q, or unset for the default of each command", value, EnvVar, legacySDK, modularSDK)
	}
}

func logSelection(ctx context.Context, group string, modular bool) {
	sdk := legacySDK
	if modular {
		sdk = modularSDK
	}
	log.Debugf(ctx, "Using the %s Go SDK for %s commands", sdk, group)
}
