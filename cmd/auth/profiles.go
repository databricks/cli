package auth

import (
	"fmt"

	"github.com/databricks/cli/libs/auth"
	"github.com/databricks/cli/libs/cmdio"
	"github.com/databricks/cli/libs/databrickscfg"
	"github.com/databricks/cli/libs/databrickscfg/profile"
	"github.com/databricks/databricks-sdk-go/config"
	"github.com/spf13/cobra"
)

type profileMetadata struct {
	Name        string `json:"name"`
	Host        string `json:"host,omitempty"`
	AccountID   string `json:"account_id,omitempty"`
	WorkspaceID string `json:"workspace_id,omitempty"`
	Cloud       string `json:"cloud"`
	AuthType    string `json:"auth_type"`
	Default     bool   `json:"default,omitempty"`
}

func (c *profileMetadata) IsEmpty() bool {
	return c.Host == "" && c.AccountID == ""
}

// authTypeFromConfig reports explicit auth types and methods identifiable from
// local keys. Ordering matches the SDK among these methods; runtime-dependent
// strategies can still take precedence when authenticating.
// https://github.com/databricks/databricks-sdk-go/blob/v0.208.0/config/auth_default.go.
// https://github.com/databricks/databricks-sdk-go/blob/v0.208.0/config/auth_rbac.go.
func authTypeFromConfig(cfg *config.Config) string {
	if cfg.AuthType != "" {
		return cfg.AuthType
	}
	if config.ConfigAttributes.Validate(cfg) != nil {
		return ""
	}
	switch {
	case cfg.GroupID == "" && cfg.Host != "" && cfg.Token != "":
		return auth.AuthTypePat
	case cfg.GroupID == "" && cfg.Host != "" && cfg.Username != "" && cfg.Password != "":
		return auth.AuthTypeBasic
	case cfg.Host != "" && cfg.ClientID != "" && cfg.ClientSecret != "":
		return auth.AuthTypeOAuthM2M
	case cfg.GroupID == "" && cfg.IsAzure() && cfg.AzureUseMSI && (cfg.Host != "" || cfg.AzureResourceID != ""):
		return auth.AuthTypeAzureMSI
	case cfg.GroupID == "" && cfg.IsAzure() && cfg.AzureClientID != "" && cfg.AzureClientSecret != "" && cfg.AzureTenantID != "":
		return auth.AuthTypeAzureSecret
	}
	return ""
}

func newProfilesCommand() *cobra.Command {
	cmd := &cobra.Command{
		Use:   "profiles",
		Short: "Lists profiles from the Databricks config file",
		Long: `Lists profiles from the Databricks config file (~/.databrickscfg by default) without contacting Databricks.
To verify credentials for one profile, run "databricks --profile NAME auth describe".`,
		Annotations: map[string]string{
			"template": cmdio.Heredoc(`
			{{header "Name"}}	{{header "Host"}}
			{{range .Profiles}}{{.Name | green}}{{if .Default}} (Default){{end}}	{{.Host|cyan}}
			{{end}}`),
		},
	}

	// Older VS Code versions and other integrations still pass this flag.
	// https://github.com/databricks/databricks-vscode/blob/1dc1c4a4c53c3117242cabee77358c37d0101707/packages/databricks-vscode/src/cli/CliWrapper.ts#L701
	var skipValidate bool
	cmd.Flags().BoolVar(&skipValidate, "skip-validate", false, "Deprecated. No longer has any effect; profiles are never validated.")
	_ = cmd.Flags().MarkDeprecated("skip-validate", "profiles are listed without validation; use \"databricks --profile NAME auth describe\" to verify credentials")

	cmd.RunE = func(cmd *cobra.Command, args []string) error {
		var profiles []*profileMetadata
		iniFile, err := profile.DefaultProfiler.Get(cmd.Context())
		if err != nil {
			return fmt.Errorf("cannot parse config file: %w", err)
		}

		defaultProfile := databrickscfg.GetConfiguredDefaultProfileFrom(iniFile)

		for _, v := range iniFile.Sections() {
			hash := v.KeysHash()
			// Keep explicit IDs even if another attribute is malformed.
			cfg := &config.Config{
				AccountID:   hash["account_id"],
				WorkspaceID: hash["workspace_id"],
			}
			authType := hash["auth_type"]
			// Keep listing malformed profiles, but don't infer metadata from a partial config.
			parseErr := config.ConfigAttributes.ResolveFromStringMap(cfg, hash)
			if parseErr == nil {
				authType = authTypeFromConfig(cfg)
			}
			host := cfg.CanonicalHostName()
			var cloud string
			if parseErr == nil {
				switch {
				case cfg.IsAws():
					cloud = "aws"
				case cfg.IsAzure():
					cloud = "azure"
				case cfg.IsGcp():
					cloud = "gcp"
				}
			}
			profile := &profileMetadata{
				Name:        v.Name(),
				Host:        host,
				AccountID:   cfg.AccountID,
				WorkspaceID: cfg.WorkspaceID,
				Cloud:       cloud,
				AuthType:    authType,
				Default:     v.Name() == defaultProfile,
			}
			if profile.IsEmpty() {
				continue
			}
			profiles = append(profiles, profile)
		}
		return cmdio.Render(cmd.Context(), struct {
			Profiles []*profileMetadata `json:"profiles"`
		}{profiles})
	}

	return cmd
}
