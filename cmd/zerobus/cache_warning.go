package zerobus

import (
	"context"
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"syscall"

	"github.com/databricks/cli/libs/auth/storage"
	"github.com/databricks/cli/libs/diag"
	"github.com/databricks/cli/libs/env"
	"github.com/databricks/cli/libs/logdiag"
)

// cacheWarning reports one failure because the command can continue without a cache.
// The caller logs the store's error at debug level: it is about the file or
// keyring internals.
type cacheWarning struct {
	mode   storage.StorageMode
	warned bool
}

func (w *cacheWarning) report(ctx context.Context, _ error) {
	if w.warned {
		return
	}
	w.warned = true
	if w.mode == storage.StorageModePlaintext {
		logdiag.LogDiag(ctx, diag.Warningf("the Zerobus token cache in ~/.databricks/token-cache.json can't be used, so the command continues without it. Fix or delete the file, or run the command with --debug to see the error")[0])
		return
	}
	logdiag.LogDiag(ctx, diag.Warningf("the Zerobus token cache in the OS keyring can't be used, so the command continues without it. Unlock the keyring and check its access permissions, or run the command with --debug to see the error")[0])
}

// cacheFileMissing reports whether ~/.databricks/token-cache.json is absent.
// The store creates the file when it is absent, so a store that fails to open
// without a file loses no cached token: a home directory that can't hold
// ~/.databricks is not something to fix. Any other stat error counts as a
// file that may hold tokens. Without a home directory there is no file.
func cacheFileMissing(ctx context.Context) bool {
	home, err := env.UserHomeDir(ctx)
	if err != nil {
		return true
	}
	_, err = os.Stat(filepath.Join(home, ".databricks", "token-cache.json"))
	// ENOTDIR: a part of the path is a regular file (Linux and macOS; Windows
	// reports it as not found).
	return errors.Is(err, fs.ErrNotExist) || errors.Is(err, syscall.ENOTDIR)
}
