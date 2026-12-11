package zerobus

import (
	"fmt"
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
func WorkspaceIDFromEndpoint(endpoint string) (string, error) {
	u, err := url.Parse(endpoint)
	if err != nil || u.Hostname() == "" {
		return "", fmt.Errorf("invalid Zerobus endpoint %q", endpoint)
	}
	id, _, _ := strings.Cut(u.Hostname(), ".")
	if id == "" || strings.Trim(id, "0123456789") != "" {
		return "", fmt.Errorf("the Zerobus endpoint %q does not start with a numeric workspace ID", endpoint)
	}
	return id, nil
}
