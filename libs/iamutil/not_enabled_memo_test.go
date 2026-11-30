package iamutil

import "testing"

// IsolateNotEnabledMemo is iamutiltest.IsolateNotEnabledMemo for this package's tests, which
// cannot import it without an import cycle.
func IsolateNotEnabledMemo(t *testing.T) {
	t.Helper()
	ForgetNotEnabled()
	t.Cleanup(ForgetNotEnabled)
}
