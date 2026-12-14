package aircmd

import (
	"github.com/databricks/cli/cmd/air/internal/airio"
	"github.com/databricks/databricks-sdk-go/config"
)

func profileValue(cfg *config.Config, key string) (string, error) {
	return airio.ProfileValue(cfg, key)
}
