package protos

// GenieCodeSuggestionSurface mirrors GenieCodeSuggestionSurface.Type in the
// databricks_cli lumberjack proto: where the CLI suggested Genie Code CLI.
type GenieCodeSuggestionSurface string

const (
	GenieCodeSuggestionSurfaceUnspecified GenieCodeSuggestionSurface = "TYPE_UNSPECIFIED"
	// GenieCodeSuggestionSurfaceAuthLoginPage is the page the browser shows
	// after `databricks auth login` succeeds.
	GenieCodeSuggestionSurfaceAuthLoginPage GenieCodeSuggestionSurface = "AUTH_LOGIN_PAGE"
)

// GenieCodeSuggestionEvent is logged each time the CLI suggests Genie Code CLI.
// It carries no user-authored strings; the OS is ExecutionContext.OperatingSystem
// of the enclosing log entry.
type GenieCodeSuggestionEvent struct {
	Surface GenieCodeSuggestionSurface `json:"surface"`

	// AlreadyInstalled is set when Genie Code CLI was on PATH, so the suggestion
	// said it is ready instead of how to install it.
	AlreadyInstalled bool `json:"already_installed"`
}
