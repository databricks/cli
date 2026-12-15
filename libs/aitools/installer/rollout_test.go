package installer

import (
	"fmt"
	"testing"

	"github.com/stretchr/testify/assert"
)

func TestEnvironmentIneligible(t *testing.T) {
	tests := []struct {
		name string
		env  Environment
		want string
	}{
		{name: "eligible", env: Environment{Version: "1.30.0"}, want: ""},
		{name: "Databricks Runtime", env: Environment{Version: "1.30.0", OnRuntime: true}, want: "on_runtime"},
		{name: "cache disabled", env: Environment{Version: "1.30.0", CacheDisabled: true}, want: "cache_disabled"},
		{name: "development build", env: Environment{Version: "1.30.0-dev+abcdef123456"}, want: "development_build"},
		{name: "root in a user's home", env: Environment{Version: "1.30.0", RootInUserHome: true}, want: "root_in_user_home"},
		// The auto-updater records CI and an opt-out once per CLI version, so
		// neither is a reason here.
		{name: "CI", env: Environment{Version: "1.30.0", CI: true}, want: ""},
		{name: "opted out", env: Environment{Version: "1.30.0", OptedOut: true}, want: ""},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			assert.Equal(t, tc.want, tc.env.Ineligible())
		})
	}
}

func TestInHoldout(t *testing.T) {
	// The bucket of an ID is fixed: these two IDs fall on either side.
	assert.False(t, InHoldout("treatment-machine"))
	assert.True(t, InHoldout("holdout-machine"))

	// Pin the exact holdout boundary: [0, holdoutPercent) is holdout,
	// [holdoutPercent, 100) is treatment.
	byBucket := make(map[int]string)
	for i := 0; len(byBucket) < 4; i++ {
		id := fmt.Sprintf("probe-%d", i)
		b := holdoutBucket(id)
		switch b {
		case 0, holdoutPercent - 1, holdoutPercent, 99:
			if _, ok := byBucket[b]; !ok {
				byBucket[b] = id
			}
		}
	}
	assert.True(t, InHoldout(byBucket[0]), "bucket 0")
	assert.True(t, InHoldout(byBucket[holdoutPercent-1]), "bucket holdoutPercent-1")
	assert.False(t, InHoldout(byBucket[holdoutPercent]), "bucket holdoutPercent")
	assert.False(t, InHoldout(byBucket[99]), "bucket 99")
}
