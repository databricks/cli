package execv

import (
	"context"
	"os"
)

// Options specifies the configuration for process replacement.
type Options struct {
	// Args is the name of the command to run and its arguments.
	// Eg: ["echo", "hello"] for "echo hello"
	Args []string

	// Env specifies the environment variables to set in the child process.
	Env []string

	// Dir specifies the working directory of the command.
	// If Dir is an empty string, Execv runs the command in the
	// calling process's current directory.
	Dir string

	// cleanup is called before process replacement (Windows only).
	// Use this to clean up temporary files created during command preparation.
	// On Unix systems, cleanup cannot be performed after Execv because
	// the process is replaced.
	cleanup func()

	// windowsExit is a callback to exit the current process on Windows.
	// This field is used for testing and should not be set by callers.
	windowsExit func(status int)
}

// beforeHandOffKey is the context key of the function that WithBeforeHandOff
// puts in the context.
type beforeHandOffKey struct{}

// WithBeforeHandOff returns ctx with fn, which Execv runs right before it hands
// the process to the command. The caller's code after the command never runs
// then, so fn is its last chance to write output of its own.
func WithBeforeHandOff(ctx context.Context, fn func()) context.Context {
	return context.WithValue(ctx, beforeHandOffKey{}, fn)
}

// runBeforeHandOff runs the function WithBeforeHandOff put in ctx, if any.
func runBeforeHandOff(ctx context.Context) {
	if fn, ok := ctx.Value(beforeHandOffKey{}).(func()); ok {
		fn()
	}
}

// Execv replaces the current process with the specified command.
//
// On Unix systems (Linux, macOS), this uses the execve syscall which
// replaces the current process image with a new process image.
// Control never returns to the caller on success.
//
// On Windows, which doesn't have an equivalent syscall, this function
// creates a child process, waits for it to complete, and exits with
// the child's exit code to emulate Unix behavior.
//
// Right before the hand-off it runs the function set by WithBeforeHandOff.
func Execv(ctx context.Context, opts Options) error {
	if opts.windowsExit == nil {
		opts.windowsExit = os.Exit
	}
	return execv(ctx, opts)
}
