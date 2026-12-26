package main

import (
	"path/filepath"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestCheck(t *testing.T) {
	allow := map[string]string{
		"Allowed.DoCreate: ends with a wait": "known",
		"Gone.DoCreate: ends with a wait":    "fixed since",
	}
	problems, err := check(".", "./testdata/resources", allow)
	require.NoError(t, err)

	dir, err := filepath.Abs("testdata/resources")
	require.NoError(t, err)
	for i, p := range problems {
		problems[i] = strings.TrimPrefix(p, dir+string(filepath.Separator))
	}
	assert.Equal(t, []string{
		"resources.go:107:2: SDKWaits.DoCreate ends with a wait (WaitGetClusterRunning.GetWithTimeout): call dresources.Pending instead, and let the framework wait",
		"resources.go:107:2: SDKWaits.DoCreate waits (WaitGetClusterRunning.GetWithTimeout) after its create request and before any Progress call: a deploy killed during the wait leaves the resource untracked",
		"resources.go:116:12: SDKWaits.DoUpdate ends with a wait (retries.Poll): call dresources.Pending instead, and let the framework wait",
		"resources.go:130:20: SDKRead.DoCreate ends with a read (ClustersAPI.Get): return the write's response or nil, and let the framework read",
		"resources.go:51:2: EndsWithWait.DoCreate ends with a wait (databricks.WaitReady): call dresources.Pending instead, and let the framework wait",
		"resources.go:62:3: EndsWithWait.DoUpdate ends with a wait (databricks.WaitReady): call dresources.Pending instead, and let the framework wait",
		"resources.go:74:2: EndsWithRead.DoCreate waits (databricks.WaitReady) after its create request and before any Progress call: a deploy killed during the wait leaves the resource untracked",
		"resources.go:76:17: EndsWithRead.DoCreate ends with a read (EndsWithRead.DoRead): return the write's response or nil, and let the framework read",
		"resources.go:86:2: Pending called in NoStatus.DoCreate, but NoStatus has no Status method",
		`allowed "Gone.DoCreate: ends with a wait" matches nothing: remove it from the allowed list`,
	}, problems)
}
