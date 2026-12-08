package testutil

import (
	"github.com/databricks/cli/libs/env"
)

// GetEnvOrSkipTest proceeds with test only with that env variable.
func GetEnvOrSkipTest(t TestingT, name string) string {
	value := env.Get(t.Context(), name)
	if value == "" {
		t.Skipf("Environment variable %s is missing", name)
	}
	return value
}
