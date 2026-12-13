package fakeworkspace

import (
	"maps"
	"slices"
	"strings"

	"github.com/databricks/databricks-sdk-go/config"
)

// HostEnvVar carries the host a fake stands in for to the processes a command starts in fake
// workspace mode. A CLI started by such a process uses it as the identity before anything
// else, so that it lands in the same fake as the command that started it.
const HostEnvVar = "DATABRICKS_EXPERIMENTAL_FAKE_WORKSPACE_HOST"

// PrincipalEnvVar carries, next to HostEnvVar, the application ID of the service principal the
// command authenticates as, empty for a user, so that a CLI its child starts answers as the
// same principal. It is an ID, not a credential.
const PrincipalEnvVar = "DATABRICKS_EXPERIMENTAL_FAKE_WORKSPACE_PRINCIPAL"

// childEnvPassThrough are the SDK attributes that neither select a workspace nor
// authenticate, so a child inherits them. DATABRICKS_CLI_PATH lets a script run this CLI.
// DATABRICKS_CONFIG_FILE is a path: a CLI the child starts finds an external fake's profile
// in the same file, and with the dummy PAT the child's SDK uses no credential from it.
var childEnvPassThrough = map[string]bool{
	"config_file":           true,
	"cluster_id":            true,
	"warehouse_id":          true,
	"serverless_compute_id": true,
	"databricks_cli_path":   true,
	"oauth_callback_port":   true,
	"debug_truncate_bytes":  true,
	"debug_headers":         true,
	"rate_limit":            true,
}

// ChildEnv returns the variables that configure a child process, such as a bundle script, an
// artifact build or the bundle's Python code, in fake workspace mode. Every DATABRICKS_ variable
// the SDK reads for authentication is set to empty, except a dummy PAT for DefaultHost, so that an SDK
// call made by the child fails instead of reaching the real workspace or picking up a profile
// from .databrickscfg; with auth_type pat it uses no other credential the child may inherit.
// EnvVar is set to the command's mode, so a CLI the child starts uses the same fake, and the
// host of id, the workspace the fake stands in for, goes into HostEnvVar. id's workspace ID is
// passed on too: it is no credential, and so is its service principal, in PrincipalEnvVar.
// When id has no host (the fake is not open yet), HostEnvVar and PrincipalEnvVar are left as
// the child inherits them.
func ChildEnv(mode Mode, id Identity) map[string]string {
	out := make(map[string]string)
	for i := range config.ConfigAttributes {
		if childEnvPassThrough[config.ConfigAttributes[i].Name] {
			continue
		}
		for _, name := range config.ConfigAttributes[i].EnvVars {
			// Cloud-generic variables, such as ARM_CLIENT_SECRET or GOOGLE_CREDENTIALS, also
			// serve builds and hooks for things other than Databricks, and with auth_type pat
			// the child's SDK does not read them.
			if strings.HasPrefix(name, "DATABRICKS_") {
				out[name] = ""
			}
		}
	}
	// The SDK reads it directly; it is not among the attributes.
	out["DATABRICKS_OIDC_TOKEN"] = ""
	out["DATABRICKS_HOST"] = DefaultHost
	out["DATABRICKS_TOKEN"] = DummyToken
	out["DATABRICKS_AUTH_TYPE"] = "pat"
	out[EnvVar] = mode.Name
	out["DATABRICKS_WORKSPACE_ID"] = id.WorkspaceID
	if id.Host != "" {
		out[HostEnvVar] = id.Host
		// Set also when empty, so that a user's child does not keep a principal it inherited.
		out[PrincipalEnvVar] = id.ServicePrincipal
	}
	return out
}

// ChildEnviron applies ChildEnv(mode, id) to base, an environment in the form of [os.Environ]. It
// changes only the Databricks authentication variables and keeps the rest, proxies included.
func ChildEnviron(base []string, mode Mode, id Identity) []string {
	overrides := ChildEnv(mode, id)
	out := make([]string, 0, len(base)+len(overrides))
	for _, kv := range base {
		k, _, _ := strings.Cut(kv, "=")
		if _, ok := overrides[k]; ok {
			continue
		}
		out = append(out, kv)
	}
	for _, k := range slices.Sorted(maps.Keys(overrides)) {
		out = append(out, k+"="+overrides[k])
	}
	return out
}

// ChildIdentity is the identity to pass to ChildEnv for the session s, which is nil before
// the command has opened one.
func ChildIdentity(s *Session) Identity {
	if s == nil {
		return Identity{}
	}
	return s.Identity
}
