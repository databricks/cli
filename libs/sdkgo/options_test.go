package sdkgo

import (
	"context"
	"testing"

	"github.com/databricks/databricks-sdk-go"
	"github.com/databricks/sdk-go/options/client"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestNewClientUsesOptions(t *testing.T) {
	w, err := databricks.NewWorkspaceClient(&databricks.Config{
		Host:  "https://example.test",
		Token: "token",
	})
	require.NoError(t, err)
	want, err := Options(w.Config)
	require.NoError(t, err)

	newClient := func(_ context.Context, opts ...client.Option) (int, error) {
		return len(opts), nil
	}
	got, err := NewClient(t.Context(), w.Config, newClient)
	require.NoError(t, err)
	assert.Equal(t, len(want), got)
}
