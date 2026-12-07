package auth

import (
	"fmt"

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

// authTypeFromKeys preserves auth_type for legacy callers without authenticating.
// PAT, basic, and OAuth M2M can be inferred locally in SDK credential priority order:
// https://github.com/databricks/databricks-sdk-go/blob/v0.207.0/config/auth_default.go.
func authTypeFromKeys(keys map[string]string) string {
	if t := keys["auth_type"]; t != "" {
		return t
	}
	host := keys["host"]
	switch {
	case host != "" && keys["token"] != "":
		return "pat"
	case host != "" && keys["username"] != "" && keys["password"] != "":
		return "basic"
	case host != "" && keys["client_id"] != "" && keys["client_secret"] != "":
		return "oauth-m2m"
	}
	return ""
}

func newProfilesCommand() *cobra.Command {
	cmd := &cobra.Command{
		Use:   "profiles",
		Short: "Lists profiles from ~/.databrickscfg",
		Long: `Lists the profiles configured in ~/.databrickscfg without contacting Databricks.
To verify credentials for one profile, run "databricks --profile NAME auth describe".`,
		Annotations: map[string]string{
			"template": cmdio.Heredoc(`
			{{header "Name"}}	{{header "Host"}}
			{{range .Profiles}}{{.Name | green}}{{if .Default}} (Default){{end}}	{{.Host|cyan}}
			{{end}}`),
		},
	}

	// VS Code and older integrations still pass this flag when listing profiles.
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
			cfg := &config.Config{
				Host:            hash["host"],
				AzureResourceID: hash["azure_workspace_resource_id"],
			}
			host := cfg.CanonicalHostName()
			var cloud string
			switch {
			case cfg.IsAws():
				cloud = "aws"
			case cfg.IsAzure():
				cloud = "azure"
			case cfg.IsGcp():
				cloud = "gcp"
			}
			profile := &profileMetadata{
				Name:        v.Name(),
				Host:        host,
				AccountID:   hash["account_id"],
				WorkspaceID: hash["workspace_id"],
				Cloud:       cloud,
				AuthType:    authTypeFromKeys(hash),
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
