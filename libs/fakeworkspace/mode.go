// Package fakeworkspace implements the experimental fake workspace mode.
//
// With DATABRICKS_EXPERIMENTAL_FAKE_WORKSPACE set, a command works out which workspace it
// targets as usual and then talks to a stand-in for that workspace. Nothing is sent to the
// workspace and no credential is used.
package fakeworkspace

import (
	"context"
	"fmt"
	"regexp"

	"github.com/databricks/cli/libs/env"
)

// EnvVar turns the fake workspace mode on. Unset means off. Empty or "internal" selects the
// fake built into the CLI. Any other value names an external fake.
const EnvVar = "DATABRICKS_EXPERIMENTAL_FAKE_WORKSPACE"

// InternalName is the name of the fake built into the CLI.
const InternalName = "internal"

// The name becomes a directory name, so it is limited to what is safe in a path.
var nameRegexp = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9._-]*$`)

// Mode says whether the fake workspace mode is on and which fake answers.
type Mode struct {
	Enabled bool

	// Name is InternalName or the name of an external fake. Empty when the mode is off.
	Name string
}

type fixedModeKey struct{}

// WithFixedMode reads the mode once and stores it in the context, so that nothing the command
// does later, such as loading a bundle, can switch it on or off.
func WithFixedMode(ctx context.Context) context.Context {
	return context.WithValue(ctx, fixedModeKey{}, readMode(ctx))
}

// GetMode returns the mode stored by WithFixedMode, or reads it from the environment.
func GetMode(ctx context.Context) Mode {
	if m, ok := ctx.Value(fixedModeKey{}).(Mode); ok {
		return m
	}
	return readMode(ctx)
}

func readMode(ctx context.Context) Mode {
	name, ok := env.Lookup(ctx, EnvVar)
	if !ok {
		return Mode{}
	}
	if name == "" {
		name = InternalName
	}
	return Mode{Enabled: true, Name: name}
}

// IsInternal reports whether the fake built into the CLI answers.
func (m Mode) IsInternal() bool {
	return m.Enabled && m.Name == InternalName
}

// Validate rejects a name that cannot be used as a directory name.
func (m Mode) Validate() error {
	if m.Enabled && !nameRegexp.MatchString(m.Name) {
		return fmt.Errorf("%s: invalid name %q: use letters, digits, '.', '_' and '-'", EnvVar, m.Name)
	}
	return nil
}
