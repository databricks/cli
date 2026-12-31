package apps

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io/fs"
	"net"
	"net/url"
	"os"
	"os/exec"
	"os/signal"
	"strconv"
	"syscall"
	"time"

	"github.com/databricks/cli/bundle/phases"
	"github.com/databricks/cli/cmd/root"
	"github.com/databricks/cli/libs/apps/prompt"
	"github.com/databricks/cli/libs/apps/vite"
	"github.com/databricks/cli/libs/cmdctx"
	"github.com/databricks/cli/libs/cmdio"
	"github.com/databricks/cli/libs/log"
	"github.com/databricks/databricks-sdk-go/apierr"
	"github.com/spf13/cobra"
)

const (
	vitePort               = 5173
	viteReadyCheckInterval = 100 * time.Millisecond
	viteReadyMaxAttempts   = 50
)

func isViteReady(port int) bool {
	conn, err := net.DialTimeout("tcp", "localhost:"+strconv.Itoa(port), viteReadyCheckInterval)
	if err != nil {
		return false
	}
	conn.Close()
	return true
}

// detectAppNameFromBundle tries to extract the app name from a databricks.yml bundle config.
// Returns the app name if found, or empty string if no bundle or no apps found.
// This properly loads and initializes the bundle to resolve variables and apply prefixes.
func detectAppNameFromBundle(cmd *cobra.Command) string {
	ctx := cmd.Context()

	// Try to configure bundle (returns nil if no bundle found)
	b := root.TryConfigureBundle(cmd)
	if b == nil {
		return ""
	}

	// Run initialization to resolve variables, apply prefixes, etc.
	phases.Initialize(ctx, b)

	// Check for apps in the bundle
	bundleApps := b.Config.Resources.Apps
	if len(bundleApps) == 0 {
		return ""
	}

	// If there's exactly one app, return its name
	if len(bundleApps) == 1 {
		for _, app := range bundleApps {
			return app.Name
		}
	}

	// Multiple apps - can't auto-detect
	return ""
}

// stopVite stops the Vite server and waits for it to exit. Windows has no
// os.Interrupt for other processes, so there it kills Vite instead.
func stopVite(ctx context.Context, viteCmd *exec.Cmd, viteErr <-chan error) {
	if viteCmd.Process == nil {
		return
	}
	if err := viteCmd.Process.Signal(os.Interrupt); err != nil {
		cmdio.LogString(ctx, fmt.Sprintf("Failed to interrupt Vite: %v", err))
		_ = viteCmd.Process.Kill()
	}
	log.Debugf(ctx, "Vite stopped: %v", <-viteErr)
}

func startViteDevServer(ctx context.Context, appURL string, port int) (*exec.Cmd, chan error, error) {
	// Pass script through stdin, and pass arguments in order <appURL> <port (optional)>
	viteCmd := exec.Command("node", "-", appURL, strconv.Itoa(port))
	viteCmd.Stdin = bytes.NewReader(vite.ServerScript)
	viteCmd.Stdout = os.Stdout
	viteCmd.Stderr = os.Stderr

	err := viteCmd.Start()
	if err != nil {
		return nil, nil, fmt.Errorf("failed to start Vite server: %w", err)
	}

	cmdio.LogString(ctx, fmt.Sprintf("🚀 Starting Vite development server on port %d...", port))

	viteErr := make(chan error, 1)
	go func() {
		if err := viteCmd.Wait(); err != nil {
			viteErr <- fmt.Errorf("vite server exited with error: %w", err)
		} else {
			viteErr <- errors.New("vite server exited unexpectedly")
		}
	}()

	for range viteReadyMaxAttempts {
		select {
		case err := <-viteErr:
			return nil, nil, err
		default:
			if isViteReady(port) {
				return viteCmd, viteErr, nil
			}
			time.Sleep(viteReadyCheckInterval) //nolint:forbidigo // waits for the local vite process
		}
	}

	_ = viteCmd.Process.Kill()
	return nil, nil, errors.New("timeout waiting for Vite server to be ready")
}

func newDevRemoteCmd() *cobra.Command {
	var (
		appName     string
		clientPath  string
		port        int
		autoApprove bool
	)

	cmd := &cobra.Command{
		Use:   "dev-remote",
		Short: "Run AppKit app locally with WebSocket bridge to remote server",
		Long: `Run AppKit app locally with WebSocket bridge to remote server.

Starts a local Vite development server and establishes a WebSocket bridge
to the remote Databricks app for development with hot module replacement.

Examples:
  # Interactive mode - select app from picker
  databricks apps dev-remote

  # Start development server for a specific app
  databricks apps dev-remote --name my-app

  # Use a custom client path
  databricks apps dev-remote --name my-app --client-path ./frontend

  # Use a custom port
  databricks apps dev-remote --name my-app --port 3000`,
		Args:    root.NoArgs,
		PreRunE: root.MustWorkspaceClient,
		RunE: func(cmd *cobra.Command, args []string) error {
			ctx := cmd.Context()

			// Validate client path early (before any network calls)
			if _, err := os.Stat(clientPath); errors.Is(err, fs.ErrNotExist) {
				return fmt.Errorf("client directory not found: %s", clientPath)
			}

			// Check if port is already in use
			if isViteReady(port) {
				return fmt.Errorf("port %d is already in use; try --port <other>", port)
			}

			w := cmdctx.WorkspaceClient(ctx)

			// Resolve app name with priority: flag > bundle config > prompt
			if appName == "" {
				// Try to detect from bundle config
				appName = detectAppNameFromBundle(cmd)
				if appName != "" {
					cmdio.LogString(ctx, fmt.Sprintf("Using app '%s' from bundle configuration", appName))
				}
			}

			if appName == "" {
				// Fall back to interactive prompt
				selected, err := prompt.PromptForAppSelection(ctx, "Select an app to connect to")
				if err != nil {
					return err
				}
				appName = selected
			}

			bridge := vite.NewBridge(ctx, w, appName, port, autoApprove)

			// Validate app exists and get domain before starting Vite
			var appDomain *url.URL
			err := prompt.RunWithSpinnerCtx(ctx, "Connecting to app...", func() error {
				var domainErr error
				appDomain, domainErr = bridge.GetAppDomain()
				return domainErr
			})
			if err != nil {
				// The Apps API reports both a never-created and a deleted app with a 404.
				if errors.Is(err, apierr.ErrNotFound) {
					return fmt.Errorf("application '%s' has not been deployed yet. Run `databricks apps deploy` to deploy and then try again", appName)
				}
				return fmt.Errorf("failed to get app domain: %w", err)
			}

			viteCmd, viteErr, err := startViteDevServer(ctx, appDomain.String(), port)
			if err != nil {
				return err
			}

			done := make(chan error, 1)
			sigChan := make(chan os.Signal, 1)
			signal.Notify(sigChan, os.Interrupt, syscall.SIGTERM)

			go func() {
				done <- bridge.Start()
			}()

			select {
			case err := <-viteErr:
				bridge.Stop()
				if bridgeErr := <-done; bridgeErr != nil {
					log.Debugf(ctx, "Bridge stopped: %v", bridgeErr)
				}
				return err
			case err := <-done:
				cmdio.LogString(ctx, "Bridge stopped")
				stopVite(ctx, viteCmd, viteErr)
				return err
			case <-sigChan:
				cmdio.LogString(ctx, "\n🛑 Shutting down...")
				bridge.Stop()
				if err := <-done; err != nil {
					log.Debugf(ctx, "Bridge stopped: %v", err)
				}
				stopVite(ctx, viteCmd, viteErr)
				return nil
			}
		},
	}

	cmd.Flags().StringVar(&appName, "name", "", "Name of the app to connect to (prompts if not provided)")
	cmd.Flags().StringVar(&clientPath, "client-path", "./client", "Path to the Vite client directory")
	cmd.Flags().IntVar(&port, "port", vitePort, "Port to run the Vite server on")
	cmd.Flags().BoolVar(&autoApprove, "auto-approve", false, "Automatically approve every viewer connection. Anyone with the shareable dev URL will be trusted for the life of the session; use only in trusted environments.")

	return cmd
}
