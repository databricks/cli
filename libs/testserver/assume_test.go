package testserver

import (
	"net/http"
	"sync"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestAssumeMakesEachKindOnce(t *testing.T) {
	for kind, name := range map[string]string{
		AssumedWarehouse:               "Shared Unity Catalog Serverless",
		AssumedCluster:                 "shared cluster",
		AssumedClusterPolicy:           "a policy",
		AssumedInstancePool:            "a pool",
		AssumedJob:                     "nightly",
		AssumedServicePrincipal:        "deploy-bot",
		AssumedNotificationDestination: "on-call",
		AssumedPipeline:                "ingest",
		AssumedDashboard:               "sales",
		AssumedAlert:                   "late data",
		AssumedQuery:                   "daily totals",
		AssumedMetastore:               "other-metastore",
		AssumedUsagePolicy:             "team budget",
		AssumedVolume:                  "main.Default.My_Volume",
	} {
		t.Run(kind, func(t *testing.T) {
			w := NewFakeWorkspace(embeddedTestHost, embeddedToken)

			id, assumed, err := w.Assume(kind, name)
			require.NoError(t, err)
			assert.NotEmpty(t, id)
			assert.True(t, assumed)

			again, assumed, err := w.Assume(kind, name)
			require.NoError(t, err)
			assert.Equal(t, id, again)
			assert.True(t, assumed, "an object the fake assumed stays assumed")
			assert.Equal(t, map[string]bool{name: true}, w.Assumed[kind])
		})
	}
}

func TestAssumeLeavesClientObjectsAlone(t *testing.T) {
	e := newTestEmbedded(t)
	status, body := call(t, e, http.MethodPost, embeddedTestHost+"/api/2.0/sql/warehouses", "", `{"name": "mine"}`)
	require.Equal(t, http.StatusOK, status, body)

	id, assumed, err := e.Workspace().Assume(AssumedWarehouse, "mine")
	require.NoError(t, err)
	assert.NotEmpty(t, id)
	assert.False(t, assumed)
	assert.Empty(t, e.Workspace().Assumed)
	assert.Equal(t, 1, warehousesNamed(e.Workspace(), "mine"))
}

func warehousesNamed(w *FakeWorkspace, name string) int {
	n := 0
	for _, wh := range w.SqlWarehouses {
		if wh.Name == name {
			n++
		}
	}
	return n
}

// The default handlers list a few fixed clusters and instance pools besides the stored ones.
// Assume must find those too: a second object of the same name makes the lookup fail with
// "there are 2 instances".
func TestAssumeFindsFixedListEntries(t *testing.T) {
	e := newTestEmbedded(t)
	w := e.Workspace()

	for kind, want := range map[string]map[string]string{
		AssumedCluster:      {"some-test-cluster": "4321", "some-other-cluster": "9876"},
		AssumedInstancePool: {"some-test-instance-pool": "1234", "DEFAULT Test Instance Pool": TestDefaultInstancePoolId},
	} {
		for name, wantID := range want {
			id, assumed, err := w.Assume(kind, name)
			require.NoError(t, err)
			assert.Equal(t, wantID, id, name)
			assert.False(t, assumed, name)
		}
	}
	assert.Empty(t, w.Assumed)

	count := func(names []string, name string) int {
		n := 0
		for _, v := range names {
			if v == name {
				n++
			}
		}
		return n
	}
	var clusterNames, poolNames []string
	for _, c := range w.clustersListWithStored().Clusters {
		clusterNames = append(clusterNames, c.ClusterName)
	}
	for _, p := range w.instancePoolsListWithStored().InstancePools {
		poolNames = append(poolNames, p.InstancePoolName)
	}
	assert.Equal(t, 1, count(clusterNames, "some-test-cluster"))
	assert.Equal(t, 1, count(poolNames, "some-test-instance-pool"))
}

func TestAssumeUnknownKind(t *testing.T) {
	w := NewFakeWorkspace(embeddedTestHost, embeddedToken)
	_, _, err := w.Assume("catalog", "x")
	assert.ErrorIs(t, err, ErrCannotAssume)
}

func TestAssumeConcurrentCallsMakeOneObject(t *testing.T) {
	w := NewFakeWorkspace(embeddedTestHost, embeddedToken)
	var wg sync.WaitGroup
	ids := make([]string, 8)
	for i := range ids {
		wg.Go(func() {
			ids[i], _, _ = w.Assume(AssumedWarehouse, "shared")
		})
	}
	wg.Wait()
	assert.Equal(t, 1, warehousesNamed(w, "shared"))
	for _, id := range ids {
		assert.Equal(t, ids[0], id)
	}
}
