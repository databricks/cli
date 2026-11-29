package iamutil

import "testing"

// IsolateNotEnabledMemo empties the memo of not-enabled answers now and again when t ends, so a
// test does not see the answers of an earlier test whose server had the same address.
func IsolateNotEnabledMemo(t testing.TB) {
	t.Helper()
	clear := func() {
		notEnabledMemo.Range(func(k, _ any) bool {
			notEnabledMemo.Delete(k)
			return true
		})
	}
	clear()
	t.Cleanup(clear)
}
