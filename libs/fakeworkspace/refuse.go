package fakeworkspace

import "fmt"

// NotSupportedError is returned by a command that cannot run in fake workspace mode, because
// it would reach something that the fake does not stand in for.
type NotSupportedError struct {
	// Command is the command's path, such as "databricks auth login".
	Command string

	// Reason optionally says why, such as "account-level commands are not supported".
	Reason string
}

func (e NotSupportedError) Error() string {
	msg := fmt.Sprintf("%q is not available in fake workspace mode (%s is set)", e.Command, EnvVar)
	if e.Reason != "" {
		msg += ": " + e.Reason
	}
	return msg
}
