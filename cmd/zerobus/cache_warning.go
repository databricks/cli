package zerobus

import (
	"context"
	"fmt"

	"github.com/databricks/cli/libs/auth/storage"
	"github.com/databricks/cli/libs/cmdio"
)

// cacheWarning reports one failure because the command can continue without a cache.
type cacheWarning struct {
	mode   storage.StorageMode
	warned bool
}

func (w *cacheWarning) report(ctx context.Context, err error) {
	if w.warned {
		return
	}
	w.warned = true
	if w.mode == storage.StorageModePlaintext {
		cmdio.LogString(ctx, fmt.Sprintf("Warning: the token cache ~/.databricks/token-cache.json failed (%v). Fix or delete the file. The command continues.", err))
		return
	}
	cmdio.LogString(ctx, fmt.Sprintf("Warning: the token cache in the OS keyring failed (%v). Unlock the keyring and check its access permissions. The command continues.", err))
}
