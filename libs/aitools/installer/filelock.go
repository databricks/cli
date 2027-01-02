package installer

import (
	"context"
	"time"

	"github.com/databricks/cli/libs/log"
)

const (
	fileLockRetryBudget    = 2 * time.Second
	fileLockRetryFirstWait = 10 * time.Millisecond
	fileLockRetryMaxWait   = 250 * time.Millisecond
)

// retryWhileLocked runs op again while it fails because another program (on
// Windows, often antivirus or the search indexer) briefly holds a file open,
// for up to fileLockRetryBudget. It returns op's last error.
func retryWhileLocked(ctx context.Context, op func() error) error {
	return retryWhile(ctx, op, isFileLockError, fileLockRetryBudget)
}

// retryWhile runs op again, with a growing wait in between, while its error is
// retryable and the next attempt would start within budget. It returns op's
// last error.
func retryWhile(ctx context.Context, op func() error, retryable func(error) bool, budget time.Duration) error {
	deadline := time.Now().Add(budget)
	wait := fileLockRetryFirstWait
	for {
		err := op()
		if err == nil || !retryable(err) || time.Now().Add(wait).After(deadline) {
			return err
		}
		log.Debugf(ctx, "Retrying in %s: %v", wait, err)
		time.Sleep(wait) //nolint:forbidigo // another local process holds the file
		wait = min(2*wait, fileLockRetryMaxWait)
	}
}

// renamePath is renamePathFn, retried while a file is locked.
func renamePath(ctx context.Context, src, dest string) error {
	return retryWhileLocked(ctx, func() error { return renamePathFn(src, dest) })
}

// removeAllRetried is removeAllFn, retried while a file is locked.
func removeAllRetried(ctx context.Context, path string) error {
	return retryWhileLocked(ctx, func() error { return removeAllFn(path) })
}
