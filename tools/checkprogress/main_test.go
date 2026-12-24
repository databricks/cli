package main

import (
	"path/filepath"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestCheck(t *testing.T) {
	problems, err := check(".", "./testdata/resources")
	require.NoError(t, err)

	dir, err := filepath.Abs("testdata/resources")
	require.NoError(t, err)
	for i, p := range problems {
		problems[i] = strings.TrimPrefix(p, dir+string(filepath.Separator))
	}
	assert.Equal(t, []string{
		"resources.go:14:21: Progress state has type github.com/databricks/cli/tools/checkprogress/testdata/resources.WidgetState, expected the resource's state type *github.com/databricks/cli/tools/checkprogress/testdata/resources.WidgetState",
		"resources.go:26:2: Progress called in step: github.com/databricks/cli/tools/checkprogress/testdata/resources.notAResource has no DoCreate method, so it is not a resource",
		"resources.go:30:2: Progress called in free: not a method, so the resource is not known; call it from a method of the resource",
	}, problems)
}
