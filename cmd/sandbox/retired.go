package sandbox

import (
	"errors"

	"github.com/spf13/cobra"
)

const retiredRegisterMessage = `sandbox register has been retired; separate gateway key registration is no longer required.
To connect, use: databricks sandbox ssh <sandbox>
For native SSH or editor setup, use: databricks sandbox ssh-setup <sandbox> --name ALIAS --profile PROFILE
No SSH keys, configuration, or server registrations were changed`

const retiredSSHKeyMessage = `sandbox ssh-key list/delete have been retired; these commands no longer manage the legacy gateway key registry.
While the legacy registry remains available, list existing keys using the original workspace profile:
  databricks api get /api/2.0/lakebox/ssh-keys --profile PROFILE
To deliberately revoke a selected existing key, replace KEY_HASH with its keyHash and use:
  databricks api delete /api/2.0/lakebox/ssh-keys/KEY_HASH --profile PROFILE
No SSH keys, configuration, or server registrations were changed`

func newRetiredRegisterCommand() *cobra.Command {
	return &cobra.Command{
		Use:    "register",
		Hidden: true,
		Long:   retiredRegisterMessage,
		// Old flags must reach the retirement error instead of flag validation.
		DisableFlagParsing: true,
		ValidArgsFunction:  cobra.NoFileCompletions,
		RunE: func(cmd *cobra.Command, args []string) error {
			return errors.New(retiredRegisterMessage)
		},
	}
}

func newRetiredSSHKeyCommand() *cobra.Command {
	return &cobra.Command{
		Use:                "ssh-key",
		Hidden:             true,
		Long:               retiredSSHKeyMessage,
		DisableFlagParsing: true,
		ValidArgsFunction:  cobra.NoFileCompletions,
		RunE: func(cmd *cobra.Command, args []string) error {
			return errors.New(retiredSSHKeyMessage)
		},
	}
}
