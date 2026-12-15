package generate

import (
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestResourceKeyFromName(t *testing.T) {
	key, err := resourceKeyFromName("My ETL Job [dev]")
	require.NoError(t, err)
	assert.Equal(t, "my_etl_job_dev", key)

	for _, name := range []string{"", "🚀", "--- ...", "[]"} {
		_, err := resourceKeyFromName(name)
		assert.ErrorContains(t, err, "use --key to set one", "name %q", name)
	}
}
