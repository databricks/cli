//go:build linux || darwin

package execv

import (
	"context"
	"fmt"
	"os"
	"os/exec"
	"syscall"
)

func execv(ctx context.Context, opts Options) error {
	if opts.Dir != "" {
		err := os.Chdir(opts.Dir)
		if err != nil {
			return fmt.Errorf("changing directory to %s failed: %w", opts.Dir, err)
		}
	}

	// execve syscall does not perform PATH lookup. Thus we need to query path
	// before making the exec syscall.
	path, err := exec.LookPath(opts.Args[0])
	if err != nil {
		return fmt.Errorf("looking up %q failed: %w", opts.Args[0], err)
	}
	runBeforeHandOff(ctx)
	return syscall.Exec(path, opts.Args, opts.Env)
}
