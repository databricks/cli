package configsync

import (
	"testing"

	"github.com/databricks/cli/libs/dyn"
	"github.com/stretchr/testify/assert"
)

func TestHoldsLocalLibraryEnvironmentDependencies(t *testing.T) {
	for _, tc := range []struct {
		dep      string
		expected bool
	}{
		{
			dep:      "./dist/test.whl",
			expected: true,
		},
		{
			dep:      " azure-communication-email==1.0.0b1",
			expected: false,
		},
		{
			dep:      "com.databricks:spark-xml_2.12:0.17.0",
			expected: false,
		},
	} {
		deps := dyn.V([]dyn.Value{dyn.V("requests==2.32.0"), dyn.V(tc.dep)})
		assert.Equal(t, tc.expected, holdsLocalLibrary(deps), tc.dep)
	}
}
