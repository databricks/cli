package configs

import (
	"strings"

	"github.com/databricks/cli/acceptance/bundle/invariant"
)

func init() {
	invariant.RegisterConfigHooks("zero_ops_agent.yml.tmpl", invariant.ConfigHooks{Init: zeroOpsAgentInit})
}

// run_as names a user by email and a service principal by application ID.
func zeroOpsAgentInit(v invariant.Variant) {
	field := "service_principal_name"
	if strings.Contains(v.CurrentUser(), "@") {
		field = "user_name"
	}
	v.SetEnv("ZERO_OPS_IDENTITY_FIELD", field)
}
