package iamutil

import "testing"

// IsolateSCIMFallbackMemo is iamutiltest.IsolateSCIMFallbackMemo for this package's tests,
// which cannot import it without an import cycle.
func IsolateSCIMFallbackMemo(t *testing.T) {
	t.Helper()
	ForgetSCIMFallback()
	t.Cleanup(ForgetSCIMFallback)
}
