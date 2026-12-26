package zerobus

import (
	"net/url"
	"strings"
)

// EndpointFormatHint explains what a given endpoint must look like.
func EndpointFormatHint() string {
	return "The format is https://<workspace-id>.zerobus.<region>.<cloud domain>, and workspaces with private networking " +
		"or in a non-public cloud such as GovCloud have their own endpoint"
}

// WorkspaceIDFromEndpoint reads the workspace ID from the first label of the
// Zerobus host (https://<workspace-id>.zerobus.<region>...), as the SDK does.
// The ID must be followed by a domain: a bare number is not a Zerobus host.
func WorkspaceIDFromEndpoint(endpoint string) (string, bool) {
	u, err := url.Parse(endpoint)
	if err != nil || u.Hostname() == "" {
		return "", false
	}
	id, domain, _ := strings.Cut(u.Hostname(), ".")
	if id == "" || domain == "" || strings.Trim(id, "0123456789") != "" {
		return "", false
	}
	return id, true
}
