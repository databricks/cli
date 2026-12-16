package logdiag

import (
	"context"
	"path/filepath"
	"slices"
	"sync"

	"github.com/databricks/cli/libs/cmdio"
	"github.com/databricks/cli/libs/diag"
	"github.com/databricks/cli/libs/exitcode"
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

	// Summary, ID and exit status of the first error diagnostic logged, if any.
	FirstErrorSummary  string
	FirstErrorID       diag.ID
	FirstErrorExitCode int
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

// FirstErrorExitCode returns the exit status of the first error diagnostic logged, or 0 if none
// was logged or ctx has no diagnostics state: a command that reports its errors as diagnostics
// returns only that it failed, and this says how.
func FirstErrorExitCode(ctx context.Context) int {
	val, ok := ctx.Value(key).(*LogDiagData)
	if !ok {
		return 0
	}
	val.mu.Lock()
	defer val.mu.Unlock()

	return val.FirstErrorExitCode
}

// ClassifyFirstError sets the exit status of the first error diagnostic logged to code if it has the generic failure
// status, for a caller that knows what kind of failure an unclassified error is at that point.
func ClassifyFirstError(ctx context.Context, code int) {
	val := read(ctx)
	val.mu.Lock()
	defer val.mu.Unlock()

	if val.FirstErrorExitCode == exitcode.Failure {
		val.FirstErrorExitCode = code
	}
}

func LogDiag(ctx context.Context, d diag.Diagnostic) {
	val := read(ctx)
	val.mu.Lock()
	defer val.mu.Unlock()

	switch d.Severity {
	case diag.Error:
		val.Errors += 1
		if val.FirstErrorSummary == "" {
			val.FirstErrorSummary = d.Summary
			val.FirstErrorID = d.ID
			val.FirstErrorExitCode = d.ExitStatus()
		}
	case diag.Warning:
		val.Warnings += 1
	case diag.Recommendation:
		val.Recommendations += 1
	}

	if d.Severity > val.TargetSeverity {
		return
	}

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
