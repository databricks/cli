package dresources

import (
	"testing"
	"time"

	"github.com/databricks/cli/libs/structs/structpath"
	sdktime "github.com/databricks/databricks-sdk-go/common/types/time"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

type createTimeRemote struct {
	Millis  int64         `json:"millis,omitempty"`
	SDKTime *sdktime.Time `json:"sdk_time,omitempty"`
	RFC3339 string        `json:"rfc3339,omitempty"`
}

// Each form create_time_field accepts reads as the same time, and a missing one as none.
func TestAdapterCreateTime(t *testing.T) {
	created := time.Date(2026, 1, 2, 3, 4, 5, 0, time.UTC)
	remote := &createTimeRemote{
		Millis:  created.UnixMilli(),
		SDKTime: sdktime.New(created),
		RFC3339: created.Format(time.RFC3339),
	}
	for _, field := range []string{"millis", "sdk_time", "rfc3339"} {
		t.Run(field, func(t *testing.T) {
			path, err := structpath.ParsePath(field)
			require.NoError(t, err)
			a := &Adapter{createTimePath: path}

			got, ok := a.createTime(remote)
			require.True(t, ok)
			assert.True(t, created.Equal(got), "got %s", got)

			_, ok = a.createTime(&createTimeRemote{})
			assert.False(t, ok)
		})
	}
}
