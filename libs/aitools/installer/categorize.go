package installer

import (
	"github.com/databricks/cli/libs/telemetry/protos"
)

func ClassifyInstallError(err error) protos.AitoolsErrorCategory {
	return ErrorCategory(err)
}
