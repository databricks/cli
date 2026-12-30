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
		"resources.go:103:2: Pending called in NoStatus.DoCreate, but NoStatus has no Status method",
		"resources.go:124:2: SDKWaits.DoCreate ends with a wait (WaitGetClusterRunning.GetWithTimeout): call dresources.Pending instead, and let the framework wait",
		"resources.go:124:2: SDKWaits.DoCreate waits (WaitGetClusterRunning.GetWithTimeout) after its create request and before any Progress call: a deploy killed during the wait leaves the resource untracked",
		"resources.go:133:12: SDKWaits.DoUpdate ends with a wait (retries.Poll): call dresources.Pending instead, and let the framework wait",
		"resources.go:147:20: SDKRead.DoCreate ends with a read (ClustersAPI.Get): return the write's response or nil, and let the framework read",
		"resources.go:154:9: RecoverIf.DoCreate ends with a wait (ClustersAPI.CreateAndWait): call dresources.Pending instead, and let the framework wait",
		"resources.go:154:9: RecoverIf.DoCreate waits (ClustersAPI.CreateAndWait) after its create request and before any Progress call: a deploy killed during the wait leaves the resource untracked",
		"resources.go:167:6: AndWaitFirst.DoCreate waits (ClustersAPI.CreateAndWait) after its create request and before any Progress call: a deploy killed during the wait leaves the resource untracked",
		"resources.go:184:3: Shapes.DoCreate waits (time.Sleep) after its create request and before any Progress call: a deploy killed during the wait leaves the resource untracked",
		"resources.go:200:3: Shapes.DoUpdate ends with a wait (time.Sleep): call dresources.Pending instead, and let the framework wait",
		"resources.go:209:2: Shapes.DoUpdateWithID ends with a wait (databricks.WaitReady): call dresources.Pending instead, and let the framework wait",
		"resources.go:221:9: SelectWait.DoCreate ends with a wait (time.After): call dresources.Pending instead, and let the framework wait",
		"resources.go:232:16: SwitchHeader.DoCreate ends with a wait (databricks.WaitReadyErr): call dresources.Pending instead, and let the framework wait",
		"resources.go:240:2: SwitchHeader.DoUpdate ends with a wait (databricks.WaitReady): call dresources.Pending instead, and let the framework wait",
		"resources.go:254:5: IfCondition.DoCreate ends with a wait (databricks.WaitReadyErr): call dresources.Pending instead, and let the framework wait",
		"resources.go:262:2: IfCondition.DoUpdate ends with a wait (databricks.WaitReady): call dresources.Pending instead, and let the framework wait",
		"resources.go:280:3: LoopEnding.DoCreate ends with a wait (databricks.WaitReady): call dresources.Pending instead, and let the framework wait",
		"resources.go:304:2: Pending called in pendingOutsideAResource, which is not a method of a resource",
		"resources.go:314:2: VarClosure.DoCreate ends with a wait (databricks.WaitReady): call dresources.Pending instead, and let the framework wait",
		"resources.go:321:9: VarClosure.DoUpdate ends with a wait (databricks.WaitReadyErr): call dresources.Pending instead, and let the framework wait",
		"resources.go:333:16: TypeSwitchHeader.DoCreate ends with a wait (databricks.WaitReadyErr): call dresources.Pending instead, and let the framework wait",
		"resources.go:361:2: ClosureRunsBeforeProgress.DoCreate waits (databricks.WaitReady) after its create request and before any Progress call: a deploy killed during the wait leaves the resource untracked",
		"resources.go:57:2: EndsWithWait.DoCreate ends with a wait (databricks.WaitReady): call dresources.Pending instead, and let the framework wait",
		"resources.go:68:3: EndsWithWait.DoUpdate ends with a wait (databricks.WaitReady): call dresources.Pending instead, and let the framework wait",
		"resources.go:81:3: EndsWithWait.DoUpdateWithID ends with a wait (databricks.WaitReady): call dresources.Pending instead, and let the framework wait",
		"resources.go:91:2: EndsWithRead.DoCreate waits (databricks.WaitReady) after its create request and before any Progress call: a deploy killed during the wait leaves the resource untracked",
		"resources.go:93:17: EndsWithRead.DoCreate ends with a read (EndsWithRead.DoRead): return the write's response or nil, and let the framework read",
		`allowed "Gone.DoCreate: ends with a wait" matches nothing: remove it from the allowed list`,
	}, problems)
}
