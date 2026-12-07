//go:build unix

package ptyterm

import (
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// Close signals the process group only while a member runs. The probe is what
// decides that, so these tests check it directly. A reaped leader with no
// descendants has an empty group, whose ID a later process may reuse.
func TestGroupAliveFollowsMembers(t *testing.T) {
	t.Run("descendant keeps group alive after leader exits", func(t *testing.T) {
		s, err := Start(t.Context(), []string{"/bin/sh", "-c", "trap '' HUP; sleep 30 & exit 0"}, Options{})
		require.NoError(t, err)
		t.Cleanup(func() { _ = s.Close() })
		_, err = s.Wait(t.Context())
		require.NoError(t, err)

		assert.True(t, s.groupAlive(), "the background sleep is still a member")
	})

	t.Run("empty group after reap is not signaled", func(t *testing.T) {
		s, err := Start(t.Context(), []string{"/bin/sh", "-c", "exit 0"}, Options{})
		require.NoError(t, err)
		_, err = s.Wait(t.Context())
		require.NoError(t, err)
		require.NoError(t, s.Drain(t.Context()))

		assert.False(t, s.groupAlive())
		assert.NoError(t, s.Close(), "a late Close with an empty group must still succeed")
	})
}
