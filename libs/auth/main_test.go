package auth

import (
	"testing"

	"github.com/databricks/cli/internal/testutil/hostenv"
)

func TestMain(m *testing.M) {
	hostenv.UnsetSDKEnv()
	m.Run()
}
