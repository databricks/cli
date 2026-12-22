package zerobus

import (
	"context"

	"github.com/databricks/cli/libs/auth/storage"
	"github.com/databricks/cli/libs/diag"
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
