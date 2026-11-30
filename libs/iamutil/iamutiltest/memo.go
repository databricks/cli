// Package iamutiltest holds test helpers for the iamutil current-user lookups.
package iamutiltest

import (
	"testing"

	"github.com/databricks/cli/libs/iamutil"
)

// IsolateNotEnabledMemo forgets the not-enabled answers now and again when t ends, so a test does
// not see the answers of an earlier test whose server had the same address.
func IsolateNotEnabledMemo(t testing.TB) {
	t.Helper()
	iamutil.ForgetNotEnabled()
	t.Cleanup(iamutil.ForgetNotEnabled)
}
