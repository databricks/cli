package protos

// This corresponds to the FrontendLog lumberjack proto in universe.
// FrontendLog is the top-level struct for any client-side logs at Databricks.
type FrontendLog struct {
	// A UUID for the log event generated from the CLI.
	FrontendLogEventID string `json:"frontend_log_event_id,omitempty"`

	Entry FrontendLogEntry `json:"entry,omitempty"`
}

// FrontendLogEntry mirrors a oneof in the proto, so set only one field. omitzero
// keeps an unset DatabricksCliLog, a value field, out of the JSON.
type FrontendLogEntry struct {
	DatabricksCliLog DatabricksCliLog `json:"databricks_cli_log,omitzero"`
	FastFeedbackLog  *FastFeedbackLog `json:"fast_feedback_log,omitempty"`
}

type DatabricksCliLog struct {
	ExecutionContext *ExecutionContext `json:"execution_context,omitempty"`

	CliTestEvent                *CliTestEvent                `json:"cli_test_event,omitempty"`
	BundleInitEvent             *BundleInitEvent             `json:"bundle_init_event,omitempty"`
	BundleDeployEvent           *BundleDeployEvent           `json:"bundle_deploy_event,omitempty"`
	SshTunnelEvent              *SshTunnelEvent              `json:"ssh_tunnel_event,omitempty"`
	SshTunnelTeardownEvent      *SshTunnelTeardownEvent      `json:"ssh_tunnel_teardown_event,omitempty"`
	SshAgentShimEvent           *SshAgentShimEvent           `json:"ssh_agent_shim_event,omitempty"`
	BundleConfigRemoteSyncEvent *BundleConfigRemoteSyncEvent `json:"bundle_config_remote_sync_event,omitempty"`
	AitoolsInstallEvent         *AitoolsInstallEvent         `json:"aitools_install_event,omitempty"`
	AitoolsMcpEvent             *AitoolsMcpEvent             `json:"aitools_mcp_event,omitempty"`
	SetupLocalEvent             *SetupLocalEvent             `json:"setup_local_event,omitempty"`
	AirRunEvent                 *AirRunEvent                 `json:"air_run_event,omitempty"`
	AitoolsHintEvent            *AitoolsHintEvent            `json:"aitools_hint_event,omitempty"`
	AitoolsCommandEvent         *AitoolsCommandEvent         `json:"aitools_command_event,omitempty"`
	AitoolsAutoInstallEvent     *AitoolsAutoInstallEvent     `json:"aitools_auto_install_event,omitempty"`
	AitoolsConsentEvent         *AitoolsConsentEvent         `json:"aitools_consent_event,omitempty"`
	SkillsCommandEvent          *SkillsCommandEvent          `json:"skills_command_event,omitempty"`
	GenieCodeSuggestionEvent    *GenieCodeSuggestionEvent    `json:"genie_code_suggestion_event,omitempty"`
}
