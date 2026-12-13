package fakeworkspace

import (
	"github.com/databricks/databricks-sdk-go/config"
)

// ChildEnv returns the environment variables that configure a child process, such as the
// Python code of a bundle, for a client configuration of a session (see [Session.NewConfig]).
// It sets the host and the dummy token, and every other variable the SDK reads for
// authentication to empty, so that a credential the CLI was started with does not reach the
// child. EnvVar itself is inherited, so a CLI the child starts uses the same fake.
func ChildEnv(cfg *config.Config) map[string]string {
	out := make(map[string]string)
	for i := range config.ConfigAttributes {
		attr := &config.ConfigAttributes[i]
		for _, name := range attr.EnvVars {
			out[name] = ""
		}
		if len(attr.EnvVars) > 0 && !attr.IsZero(cfg) {
			out[attr.EnvVars[0]] = attr.GetString(cfg)
		}
	}
	return out
}
