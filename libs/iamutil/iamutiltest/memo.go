// Package iamutiltest holds test helpers for the iamutil current-user lookups.
package iamutiltest

import (
	"testing"

	"github.com/databricks/cli/libs/iamutil"
)

// IsolateSCIMFallbackMemo forgets the fallen-back reads now and again when t ends, so a test
// does not see the answers of an earlier test whose server had the same address.
func IsolateSCIMFallbackMemo(t testing.TB) {
	t.Helper()
	iamutil.ForgetSCIMFallback()
	t.Cleanup(iamutil.ForgetSCIMFallback)
}
