package acceptance_test

import (
	"testing"

	"github.com/databricks/cli/libs/testdiff"
	"github.com/stretchr/testify/assert"
)

func TestDbrReplacements(t *testing.T) {
	repls := testdiff.ReplacementsContext{Repls: dbrReplacements("client.4.10")}
	for _, tc := range []struct {
		name, in, out string
	}{
		{"user agent", `"interactive/none auth/pat runtime/client.4.10"`, `"interactive/none auth/pat"`},
		{"pretty", "\"os\": \"linux\",\n    \"dbr_version\": \"client.4.10\",\n    \"execution_time_ms\": 1", "\"os\": \"linux\",\n    \"execution_time_ms\": 1"},
		{"compact", `{"os":"linux","dbr_version":"client.4.10","execution_time_ms":1}`, `{"os":"linux","execution_time_ms":1}`},
		{"escaped", `\"os\":\"linux\",\"dbr_version\":\"client.4.10\",\"execution_time_ms\":1`, `\"os\":\"linux\",\"execution_time_ms\":1`},
		{"other version", `"dbr_version": "client.4.9",`, `"dbr_version": "client.4.9",`},
	} {
		t.Run(tc.name, func(t *testing.T) {
			assert.Equal(t, tc.out, repls.Replace(tc.in))
		})
	}
}
