package fakeworkspace

import (
	"fmt"
	"net/url"
)

// NotSupportedError is returned by a command that cannot run in fake workspace mode, because
// it would reach something that the fake does not stand in for.
type NotSupportedError struct {
	// Command is the command's path, such as "databricks auth login".
	Command string

	// Reason optionally says why, such as "account-level commands are not supported".
	Reason string
}

// NoBrowserMessage is what a command that would open rawURL in a browser prints instead in fake
// workspace mode: the URL is on the host the fake is used in place of, which may not exist.
func NoBrowserMessage(rawURL string) string {
	host := "the workspace"
	if u, err := url.Parse(rawURL); err == nil && u.Host != "" {
		host = u.Scheme + "://" + u.Host
	}
	return fmt.Sprintf("A fake workspace is in use, so no browser is opened. This URL is on %s, which the fake workspace is used in place of:\n%s", host, rawURL)
}

func (e NotSupportedError) Error() string {
	msg := fmt.Sprintf("%q is not available in fake workspace mode (%s is set)", e.Command, EnvVar)
	if e.Reason != "" {
		msg += ": " + e.Reason
	}
	return msg
}
