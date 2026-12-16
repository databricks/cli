package validate

import (
	"context"
	"errors"
	"fmt"
	iofs "io/fs"
	"strings"

	"github.com/databricks/cli/bundle"
	"github.com/databricks/cli/libs/diag"
	"github.com/databricks/cli/libs/fileset"
	"github.com/databricks/cli/libs/log"
	"github.com/databricks/cli/libs/logdiag"
	"github.com/databricks/cli/libs/structs/structpath"
	"golang.org/x/sync/errgroup"
)

func ValidateSyncPatterns() bundle.ReadOnlyMutator {
	return &validateSyncPatterns{}
}

type validateSyncPatterns struct{ bundle.RO }

func (v *validateSyncPatterns) Name() string {
	return "validate:validate_sync_patterns"
}

func (v *validateSyncPatterns) Apply(ctx context.Context, b *bundle.Bundle) diag.Diagnostics {
	s := b.Config.Sync

	checkPatterns(ctx, s.Exclude, structpath.NewPath(nil, "sync", "exclude"), b, true)
	if logdiag.HasError(ctx) {
		return nil
	}

	checkPatterns(ctx, s.Include, structpath.NewPath(nil, "sync", "include"), b, false)
	return nil
}

// checkPatterns warns about patterns that match no files. With skipUnreadable, and for
// negated patterns, a pattern whose listing hits a directory it cannot read is not
// checked: sync filters the files it lists with excludes and negations and never walks
// the tree for them, so failing here would fail validate for a directory sync does not read.
func checkPatterns(ctx context.Context, patterns []string, path *structpath.PathNode, b *bundle.Bundle, skipUnreadable bool) {
	var errs errgroup.Group

	for index, pattern := range patterns {
		// If the pattern is negated, strip the negation prefix
		// and check if the pattern matches any files.
		// Negation in gitignore syntax means "don't look at this path'
		// So if p matches nothing it's useless negation, but if there are matches,
		// it means: do not include these files into result set
		p := strings.TrimPrefix(pattern, "!")
		errs.Go(func() error {
			// SyncInferRoot rewrites patterns to be relative to the sync root,
			// which can be an ancestor of the bundle root.
			fs, err := fileset.NewGlobSet(b.SyncRoot, []string{p})
			if err != nil {
				return err
			}

			all, err := fs.Files()
			if (skipUnreadable || p != pattern) && errors.Is(err, iofs.ErrPermission) {
				log.Debugf(ctx, "cannot check if pattern %s matches any files: %s", pattern, err)
				return nil
			}
			if err != nil {
				return err
			}

			if len(all) == 0 {
				path := structpath.NewPath(path, index)
				logdiag.LogDiag(ctx, diag.Diagnostic{
					Severity:  diag.Warning,
					Summary:   fmt.Sprintf("Pattern %s does not match any files", pattern),
					Locations: b.Config.GetLocationsOf(path),
					Paths:     []*structpath.PathNode{path},
				})
			}
			return nil
		})
	}

	err := errs.Wait()
	if err != nil {
		logdiag.LogError(ctx, err)
	}
}
