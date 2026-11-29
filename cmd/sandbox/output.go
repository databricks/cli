package sandbox

import (
	"strings"

	sdk "github.com/databricks/databricks-sdk-go/service/sandbox"
)

func sandboxResourceID(sb *sdk.Sandbox) string {
	return strings.TrimPrefix(sb.Name, "sandboxes/")
}

func sandboxLabel(sb *sdk.Sandbox) string {
	if label := strings.TrimSpace(sb.DisplayName); label != "" {
		return label
	}
	return sandboxResourceID(sb)
}

func sandboxStatus(sb *sdk.Sandbox) string {
	if sb.Status != nil {
		switch sb.Status.State {
		case sdk.SandboxStateSandboxStatePending:
			return "Creating"
		case sdk.SandboxStateSandboxStateRunning:
			return "Running"
		case sdk.SandboxStateSandboxStateStopping:
			return "Stopping"
		case sdk.SandboxStateSandboxStateStopped:
			return "Stopped"
		}
	}
	return "Unknown"
}

func autoStopLabel(sb *sdk.Sandbox) string {
	if sb.Spec != nil && sb.Spec.Compute != nil && sb.Spec.Compute.InactivityTimeout != nil {
		if secs := int64(sb.Spec.Compute.InactivityTimeout.AsDuration().Seconds()); secs > 0 {
			return formatDurationSecs(secs)
		}
	}
	return "never"
}
