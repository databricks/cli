package env

import (
	"context"
	"errors"
	"maps"
	"os"
	"runtime"
	"strconv"
	"strings"
)

var (
	envContextKey         int
	envIsolatedContextKey int
	envUnsetContextKey    int
)

func copyMap(m map[string]string) map[string]string {
	out := make(map[string]string, len(m))
	maps.Copy(out, m)
	return out
}

func copySet(m map[string]bool) map[string]bool {
	out := make(map[string]bool, len(m))
	maps.Copy(out, m)
	return out
}

func getMap(ctx context.Context) map[string]string {
	if ctx == nil {
		return nil
	}
	m, ok := ctx.Value(&envContextKey).(map[string]string)
	if !ok {
		return nil
	}
	return m
}

func getUnsetMap(ctx context.Context) map[string]bool {
	if ctx == nil {
		return nil
	}
	m, ok := ctx.Value(&envUnsetContextKey).(map[string]bool)
	if !ok {
		return nil
	}
	return m
}

func setMap(ctx context.Context, m map[string]string) context.Context {
	return context.WithValue(ctx, &envContextKey, m)
}

// IsIsolated reports whether ctx carries an isolated environment via [WithEnv].
func IsIsolated(ctx context.Context) bool {
	if ctx == nil {
		return false
	}
	isolated, _ := ctx.Value(&envIsolatedContextKey).(bool)
	return isolated
}

// HasOverrides reports whether ctx carries any environment overrides via [WithEnv], [Set], or [Unset].
func HasOverrides(ctx context.Context) bool {
	return IsIsolated(ctx) || len(getMap(ctx)) > 0 || len(getUnsetMap(ctx)) > 0
}

// WithEnv returns a context whose environment is isolated to a copy of envMap,
// without falling back to the process environment.
func WithEnv(ctx context.Context, envMap map[string]string) context.Context {
	ctx = context.WithValue(ctx, &envIsolatedContextKey, true)
	ctx = context.WithValue(ctx, &envUnsetContextKey, map[string]bool(nil))
	return setMap(ctx, copyMap(envMap))
}

// Lookup key in the context or the environment.
// Context has precedence.
func Lookup(ctx context.Context, key string) (string, bool) {
	m := getMap(ctx)

	// Return if the key is set in the context.
	v, ok := m[key]
	if ok {
		return v, true
	}

	if IsIsolated(ctx) || getUnsetMap(ctx)[key] {
		return "", false
	}

	// Fall back to the environment.
	return os.LookupEnv(key)
}

// Get key from the context or the environment.
// Context has precedence.
func Get(ctx context.Context, key string) string {
	v, _ := Lookup(ctx, key)
	return v
}

// GetBool gets a boolean value from the context or environment.
// Returns (value, true) if the key is set, or (false, false) if not set.
// It accepts various boolean-like values:
// - True: "1", "t", "T", "true", "TRUE", "True", "yes", "YES", "Yes", "on", "ON", "On"
// - False: "0", "f", "F", "false", "FALSE", "False", "no", "NO", "No", "off", "OFF", "Off", "" (empty string)
// Invalid values are treated as false but still return ok=true.
func GetBool(ctx context.Context, key string) (bool, bool) {
	v, ok := Lookup(ctx, key)
	if !ok {
		return false, false
	}

	// Empty string is treated as false
	if v == "" {
		return false, true
	}

	// Handle additional boolean-like values not covered by strconv.ParseBool
	switch strings.ToLower(v) {
	case "yes", "on":
		return true, true
	case "no", "off":
		return false, true
	}

	// Use strconv.ParseBool for standard boolean parsing
	// It handles: "1", "t", "T", "true", "TRUE", "True" (true)
	// and: "0", "f", "F", "false", "FALSE", "False" (false)
	b, err := strconv.ParseBool(v)
	if err != nil {
		return false, true
	}
	return b, true
}

// Set key on the context.
//
// Note: this does NOT mutate the processes' actual environment variables.
// It is only visible to other code that uses this package.
func Set(ctx context.Context, key, value string) context.Context {
	m := copyMap(getMap(ctx))
	m[key] = value
	if unset := getUnsetMap(ctx); unset[key] {
		u := copySet(unset)
		delete(u, key)
		ctx = context.WithValue(ctx, &envUnsetContextKey, u)
	}
	return setMap(ctx, m)
}

// Unset removes key from the context environment without mutating the process environment.
func Unset(ctx context.Context, key string) context.Context {
	if m := getMap(ctx); len(m) > 0 {
		if _, ok := m[key]; ok {
			copied := copyMap(m)
			delete(copied, key)
			ctx = setMap(ctx, copied)
		}
	}
	if IsIsolated(ctx) {
		return ctx
	}
	u := copySet(getUnsetMap(ctx))
	u[key] = true
	return context.WithValue(ctx, &envUnsetContextKey, u)
}

func HomeEnvVar() string {
	if runtime.GOOS == "windows" {
		return "USERPROFILE"
	}
	return "HOME"
}

func WithUserHomeDir(ctx context.Context, value string) context.Context {
	return Set(ctx, HomeEnvVar(), value)
}

// ErrNoHomeEnv indicates the absence of $HOME env variable
var ErrNoHomeEnv = errors.New("$HOME is not set")

func UserHomeDir(ctx context.Context) (string, error) {
	home := Get(ctx, HomeEnvVar())
	if home == "" {
		return "", ErrNoHomeEnv
	}
	return home, nil
}

// All returns environment variables that are defined in both os.Environ
// and this package. `env.Set(ctx, x, y)` will override x from os.Environ.
// When [WithEnv] is used, only the context environment is returned.
func All(ctx context.Context) map[string]string {
	if IsIsolated(ctx) {
		return copyMap(getMap(ctx))
	}
	m := map[string]string{}
	for _, line := range os.Environ() {
		split := strings.SplitN(line, "=", 2)
		if len(split) != 2 {
			continue
		}
		m[split[0]] = split[1]
	}
	for k := range getUnsetMap(ctx) {
		delete(m, k)
	}
	// override existing environment variables with the ones we set
	maps.Copy(m, getMap(ctx))
	return m
}
