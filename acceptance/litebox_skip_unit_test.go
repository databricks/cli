package acceptance_test

import (
	"testing"

	"github.com/databricks/cli/acceptance/internal"
	"github.com/stretchr/testify/assert"
)

func TestLiteboxSkipReason(t *testing.T) {
	prevForcerun := Forcerun
	Forcerun = false
	t.Cleanup(func() { Forcerun = prevForcerun })
	t.Setenv("CLOUD_ENV", "")

	local := &internal.TestConfig{}
	cloud := &internal.TestConfig{Cloud: new(true)}
	localOptIn := &internal.TestConfig{Cloud: new(false), Litebox: new(true)}
	cloudOptOut := &internal.TestConfig{Cloud: new(true), Litebox: new(false)}
	servicePrincipal := &internal.TestConfig{Cloud: new(true), IsServicePrincipal: new(true)}
	servicePrincipalOptIn := &internal.TestConfig{Cloud: new(true), IsServicePrincipal: new(true), Litebox: new(true)}

	t.Run("without Litebox every test runs", func(t *testing.T) {
		for _, config := range []*internal.TestConfig{local, cloud, localOptIn, cloudOptOut, servicePrincipal, servicePrincipalOptIn} {
			assert.Empty(t, getSkipReason(config, "test.toml", false, false))
		}
	})

	t.Run("on Litebox an unset Litebox follows Cloud and an explicit one wins", func(t *testing.T) {
		assert.Contains(t, getSkipReason(local, "test.toml", false, true), "Litebox follows Cloud")
		assert.Empty(t, getSkipReason(cloud, "test.toml", false, true))
		assert.Empty(t, getSkipReason(localOptIn, "test.toml", false, true))
		assert.Contains(t, getSkipReason(cloudOptOut, "test.toml", false, true), "Litebox setting")
	})

	t.Run("on Litebox an unset Litebox skips a service principal test", func(t *testing.T) {
		assert.Contains(t, getSkipReason(servicePrincipal, "test.toml", false, true), "IsServicePrincipal setting")
		assert.Empty(t, getSkipReason(servicePrincipalOptIn, "test.toml", false, true))
	})
}

func TestHasDMSSibling(t *testing.T) {
	expanded := [][]string{
		{"DMS=", "READPLAN="},
		{"DMS=", "READPLAN=1"},
		{"DMS=true", "READPLAN="},
	}
	assert.True(t, hasDMSSibling(expanded, []string{"DMS=", "READPLAN="}))
	// Excluded from the matrix, so the plain variant is the only one with READPLAN=1.
	assert.False(t, hasDMSSibling(expanded, []string{"DMS=", "READPLAN=1"}))
	assert.False(t, hasDMSSibling(expanded, []string{"DMS=true", "READPLAN="}))
	assert.False(t, hasDMSSibling([][]string{{"DMS="}}, []string{"DMS="}))
}
