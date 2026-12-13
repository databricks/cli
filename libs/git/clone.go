package git

import (
	"context"
	"errors"
	"fmt"
	"os/exec"
	"strings"

	"github.com/databricks/cli/libs/fakeworkspace"
	"github.com/databricks/cli/libs/process"
	sdkconfig "github.com/databricks/databricks-sdk-go/config"
)

type cloneOptions struct {
	// Branch or tag to clone
	Reference string

	// URL for the repository
	RepositoryUrl string

	// Local path to clone repository at
	TargetPath string

	// If true, the repository is shallow cloned
	Shallow bool
}

func (opts cloneOptions) args() []string {
	args := []string{"clone", opts.RepositoryUrl, opts.TargetPath, "--no-tags"}
	if opts.Reference != "" {
		args = append(args, "--branch", opts.Reference)
	}
	if opts.Shallow {
		args = append(args, "--depth=1")
	}
	return args
}

func (opts cloneOptions) clone(ctx context.Context) error {
	// start and wait for git clone to complete. In fake workspace mode git gets no Databricks
	// credential: the clone is not workspace traffic, and no session exists yet to pass on.
	args := append([]string{"git"}, opts.args()...)
	var err error
	if fakeworkspace.GetMode(ctx).Enabled {
		_, err = process.Background(ctx, args, process.WithEnvs(fakeworkspace.ChildEnv(&sdkconfig.Config{})))
	} else {
		_, err = process.Background(ctx, args)
	}
	if errors.Is(err, exec.ErrNotFound) {
		return fmt.Errorf("please install git CLI to clone a repository: %w", err)
	}
	if processErr, ok := errors.AsType[*process.ProcessError](err); ok {
		return fmt.Errorf("git clone failed: %w. %s", err, processErr.Stderr)
	}
	if err != nil {
		return fmt.Errorf("git clone failed: %w", err)
	}
	return nil
}

func Clone(ctx context.Context, url, reference, targetPath string) error {
	opts := cloneOptions{
		Reference:     reference,
		RepositoryUrl: url,
		TargetPath:    targetPath,
		Shallow:       true,
	}

	err := opts.clone(ctx)
	// Git repos hosted via HTTP do not support shallow cloning. We try with
	// a deep clone this time
	if err != nil && strings.Contains(err.Error(), "dumb http transport does not support shallow capabilities") {
		opts.Shallow = false
		return opts.clone(ctx)
	}
	return err
}
