package sdkgo

// modularByDefault lists the command groups that use the modular Go SDK when
// DATABRICKS_CLI_GO_SDK is unset. A group that isn't listed uses the legacy SDK.
var modularByDefault = map[string]bool{
	"cluster-policies": true,
}
