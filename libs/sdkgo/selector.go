package sdkgo

import (
	"context"
	"errors"
	"fmt"
	"net/url"

	"github.com/databricks/cli/libs/env"
	"github.com/databricks/cli/libs/log"
	"github.com/databricks/sdk-go/core/apierr"
)

// EnvVar names the environment variable that selects the Go SDK of the commands that support
// both SDKs.
const EnvVar = "DATABRICKS_CLI_GO_SDK"

const (
	classicSDK = "classic"
	modularSDK = "modular"
)

// UseModular reports whether the commands of group use the modular Go SDK. With
// DATABRICKS_CLI_GO_SDK unset, group uses its entry in modularByDefault; "classic" and
// "modular" select that SDK for every command that supports both. Any other value is an
// error, which the command returns before it sends a request. Only the environment decides:
// the CLI never switches SDKs by itself, as after a failure.
func UseModular(ctx context.Context, group string) (bool, error) {
	return useModular(ctx, group, modularByDefault)
}

func useModular(ctx context.Context, group string, defaults map[string]bool) (bool, error) {
	var modular bool
	switch value := env.Get(ctx, EnvVar); value {
	case "":
		modular = defaults[group]
	case classicSDK:
		modular = false
	case modularSDK:
		modular = true
	default:
		return false, fmt.Errorf("invalid value %q for %s: valid values are %q and %q, or unset for the default of each command", value, EnvVar, classicSDK, modularSDK)
	}
	sdk := classicSDK
	if modular {
		sdk = modularSDK
	}
	log.Debugf(ctx, "Using the %s Go SDK for %s commands", sdk, group)
	return modular, nil
}

// classicHint follows the text of an internal error of the modular Go SDK.
const classicHint = "Set " + EnvVar + "=" + classicSDK + " to use the previous Go SDK, and report the issue at https://github.com/databricks/cli/issues."

// WithClassicHint returns err with a hint to switch back to the classic SDK when err is an
// internal error of the modular SDK, such as a response it could not decode. An API error, a
// failed request and a cancellation come from the server, the network or the caller, so they
// are returned as is.
func WithClassicHint(err error) error {
	if err == nil || errors.Is(err, context.Canceled) || errors.Is(err, context.DeadlineExceeded) {
		return err
	}
	if _, ok := errors.AsType[*apierr.APIError](err); ok {
		return err
	}
	if _, ok := errors.AsType[*url.Error](err); ok {
		return err
	}
	return modularError{err: err}
}

type modularError struct {
	err error
}

func (e modularError) Error() string {
	return e.err.Error() + "\n\n" + classicHint
}

func (e modularError) Unwrap() error {
	return e.err
}
