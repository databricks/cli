package logdiag

import (
	"context"
	"path/filepath"
	"slices"
	"sync"

	"github.com/databricks/cli/libs/cmdio"
	"github.com/databricks/cli/libs/diag"
)

type keyType int

const key = keyType(0)

type LogDiagData struct {
	mu *sync.Mutex

	// How many diagnostics if each type were seen
	Errors          int
	Warnings        int
	Recommendations int

	// Only print diagnostics with this severity or lower (default: everything)
	TargetSeverity diag.Severity

	// Root to resolve location against
	Root string

	// If Collect is true, diagnostics are appended to Collected. Use SetCollected() to set.
	Collect   bool
	Collected []diag.Diagnostic

	// Summary, ID and first location (relative to Root) of the first error
	// diagnostic logged, if any.
	FirstErrorSummary  string
	FirstErrorID       diag.ID
	FirstErrorLocation diag.Location

	// The error diagnostics logged, in order. The exit status comes from them.
	ErrorDiagnostics []ErrorDiagnostic
}

// ErrorDiagnostic is an error diagnostic that was logged, and whether it came from loading or selecting the
// configuration (see MarkConfigurationErrors).
type ErrorDiagnostic struct {
	Diagnostic        diag.Diagnostic
	FromConfiguration bool
}

// IsSetup returns whether InitContext() was already called.
// It is meant to be used in test code. In production, code InitContext() should be placed
// in unambiguous place instead.
func IsSetup(ctx context.Context) bool {
	_, ok := ctx.Value(key).(*LogDiagData)
	return ok
}

func InitContext(ctx context.Context) context.Context {
	_, ok := ctx.Value(key).(*LogDiagData)
	if ok {
		panic("internal error: must not call InitContext() twice")
	}
	return IsolatedContext(ctx)
}

// IsolatedContext returns a child context with a fresh diagnostics state;
// diagnostics logged through it do not affect the parent's.
func IsolatedContext(ctx context.Context) context.Context {
	val := LogDiagData{
		TargetSeverity: 255,
		mu:             &sync.Mutex{},
	}
	return context.WithValue(ctx, key, &val)
}

func read(ctx context.Context) *LogDiagData {
	val, ok := ctx.Value(key).(*LogDiagData)
	if !ok || val == nil {
		panic("internal error: must call InitContext() first")
	}
	return val
}

func Copy(ctx context.Context) LogDiagData {
	val := read(ctx)
	val.mu.Lock()
	defer val.mu.Unlock()
	return *val
}

func HasError(ctx context.Context) bool {
	val := read(ctx)
	val.mu.Lock()
	defer val.mu.Unlock()

	return val.Errors > 0
}

func NumWarnings(ctx context.Context) int {
	val := read(ctx)
	val.mu.Lock()
	defer val.mu.Unlock()

	return val.Warnings
}

func SetSeverity(ctx context.Context, target diag.Severity) {
	val := read(ctx)
	val.mu.Lock()
	defer val.mu.Unlock()

	read(ctx).TargetSeverity = target
}

func SetRoot(ctx context.Context, root string) {
	val := read(ctx)
	val.mu.Lock()
	defer val.mu.Unlock()

	read(ctx).Root = root
}

func SetCollect(ctx context.Context, collect bool) {
	val := read(ctx)
	val.mu.Lock()
	defer val.mu.Unlock()

	read(ctx).Collect = collect
}

func FlushCollected(ctx context.Context) diag.Diagnostics {
	val := read(ctx)
	val.mu.Lock()
	defer val.mu.Unlock()

	result := val.Collected
	val.Collected = nil
	return result
}

// GetFirstErrorSummary returns the summary of the first error diagnostic
// logged, or an empty string if no errors have been logged.
func GetFirstErrorSummary(ctx context.Context) string {
	val := read(ctx)
	val.mu.Lock()
	defer val.mu.Unlock()

	return val.FirstErrorSummary
}

// GetFirstErrorID returns the ID of the first error diagnostic logged, or an
// empty ID if no errors have been logged or the first one has no ID.
func GetFirstErrorID(ctx context.Context) diag.ID {
	val := read(ctx)
	val.mu.Lock()
	defer val.mu.Unlock()

	return val.FirstErrorID
}

// GetErrorDiagnostics returns the error diagnostics logged, in order, or none if ctx has no diagnostics state: a
// command that reports its errors as diagnostics returns only that it failed, and these say how.
func GetErrorDiagnostics(ctx context.Context) []ErrorDiagnostic {
	val, isSet := ctx.Value(key).(*LogDiagData)
	if !isSet {
		return nil
	}
	val.mu.Lock()
	defer val.mu.Unlock()
	return slices.Clone(val.ErrorDiagnostics)
}

// MarkConfigurationErrors records that the error diagnostics logged so far came from loading the configuration or
// selecting its target, for a caller that has just done that. An error with no class of its own (a YAML syntax error,
// a target that does not exist) then exits as a usage error.
func MarkConfigurationErrors(ctx context.Context) {
	// A caller may load a configuration without diagnostics state: it found no bundle and logged nothing.
	val, ok := ctx.Value(key).(*LogDiagData)
	if !ok {
		return
	}
	val.mu.Lock()
	defer val.mu.Unlock()

	for i := range val.ErrorDiagnostics {
		val.ErrorDiagnostics[i].FromConfiguration = true
	}
}

func LogDiag(ctx context.Context, d diag.Diagnostic) {
	val := read(ctx)
	val.mu.Lock()
	defer val.mu.Unlock()

	// Locations may share a backing array with the config tree; copy so the rewrite below doesn't leak into it.
	d.Locations = slices.Clone(d.Locations)
	for i := range d.Locations {
		// Make location relative to the root
		if d.Locations[i].File != "" {
			out, err := filepath.Rel(val.Root, d.Locations[i].File)
			if err == nil {
				d.Locations[i].File = out
			}
			// Fix slashes, because:
			// - The forward slashes work on Windows as well.
			// - It's informational.
			// - It avoids output different between OSes which makes it easier to write cross-platform tests.
			d.Locations[i].File = filepath.ToSlash(d.Locations[i].File)
		}
	}

	switch d.Severity {
	case diag.Error:
		val.Errors += 1
		if val.FirstErrorSummary == "" {
			val.FirstErrorSummary = d.Summary
			val.FirstErrorID = d.ID
			if len(d.Locations) > 0 {
				val.FirstErrorLocation = d.Locations[0]
			}
		}
		val.ErrorDiagnostics = append(val.ErrorDiagnostics, ErrorDiagnostic{Diagnostic: d})
	case diag.Warning:
		val.Warnings += 1
	case diag.Recommendation:
		val.Recommendations += 1
	}

	if d.Severity > val.TargetSeverity {
		return
	}

	if val.Collect {
		val.Collected = append(val.Collected, d)
	} else {
		err := cmdio.RenderDiagnostics(ctx, []diag.Diagnostic{d})
		if err != nil {
			cmdio.LogString(ctx, "\nRendering error: "+err.Error())
		}
	}
}

func LogError(ctx context.Context, err error) {
	diags := diag.FromErr(err)
	if len(diags) > 0 {
		LogDiag(ctx, diags[0])
	}
}
