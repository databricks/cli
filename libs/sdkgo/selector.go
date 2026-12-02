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
	var modular bool
	switch value := env.Get(ctx, EnvVar); value {
	case "":
		modular = defaults[group]
	case legacySDK:
		modular = false
	case modularSDK:
		modular = true
	default:
		return false, fmt.Errorf("invalid value %q for %s: valid values are %q and %q, or unset for the default of each command", value, EnvVar, legacySDK, modularSDK)
	}
	sdk := legacySDK
	if modular {
		sdk = modularSDK
	}
	log.Debugf(ctx, "Using the %s Go SDK for %s commands", sdk, group)
	return modular, nil
}

// legacyHint follows the text of an internal error of the modular Go SDK.
const legacyHint = "Set " + EnvVar + "=" + legacySDK + " to use the previous Go SDK, and report the issue at https://github.com/databricks/cli/issues."

// WithLegacyHint returns err with a hint to switch back to the legacy SDK when err is an
// internal error of the modular SDK, such as a response it could not decode. An API error, a
// failed request, a failed login of a client built with Options and a cancellation come from
// the server, the network, the CLI's credentials or the caller, so they are returned as is.
func WithLegacyHint(err error) error {
	if err == nil || errors.Is(err, context.Canceled) || errors.Is(err, context.DeadlineExceeded) {
		return err
	}
	if _, ok := errors.AsType[*apierr.APIError](err); ok {
		return err
	}
	if _, ok := errors.AsType[*url.Error](err); ok {
		return err
	}
	if _, ok := errors.AsType[loginError](err); ok {
		return err
	}
	return modularError{err: err}
}

type modularError struct {
	err error
}

func (e modularError) Error() string {
	return e.err.Error() + "\n\n" + legacyHint
}

func (e modularError) Unwrap() error {
	return e.err
}
