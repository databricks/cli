package iamutil

import "testing"

// isolateSCIMFallbackMemo keeps tests independent without an import cycle.
func isolateSCIMFallbackMemo(t *testing.T) {
	t.Helper()
	ForgetSCIMFallback()
	t.Cleanup(ForgetSCIMFallback)
}
