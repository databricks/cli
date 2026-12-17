package auth

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/databricks/cli/internal/testutil"
	"github.com/databricks/cli/libs/auth"
	"github.com/databricks/cli/libs/auth/u2m"
	"github.com/databricks/cli/libs/cmdio"
	"github.com/databricks/cli/libs/cmdio/cmdiotest"
	"github.com/databricks/cli/libs/databrickscfg/profile"
	"github.com/databricks/cli/libs/flags"
	"github.com/databricks/cli/libs/termemu"
	"github.com/databricks/cli/libs/testserver"
	"github.com/spf13/cobra"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestLoginDeviceCodeFlagVisibility(t *testing.T) {
	cmd := newLoginCommand(&auth.AuthArguments{})

	assert.False(t, cmd.Flag("use-device-code").Hidden)
	// Only the rerun that completes a non-interactive login uses these.
	assert.True(t, cmd.Flag("user-code").Hidden)
	assert.True(t, cmd.Flag("confirmation-code").Hidden)
}

func TestValidateDeviceCodeLogin(t *testing.T) {
	tests := []struct {
		name    string
		setFlag string
		flagVal string
		wantErr string
	}{
		{
			name: "no incompatible flags",
		},
		{
			name:    "resource is incompatible",
			setFlag: "resource",
			flagVal: "https://workspace.test/ai-gateway/mcp-services/system.ai.github",
			wantErr: "--use-device-code cannot be combined with --resource",
		},
		{
			name:    "group is incompatible",
			setFlag: "group-id",
			flagVal: "group-a",
			wantErr: "--use-device-code cannot be combined with --group-id",
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			cmd := &cobra.Command{}
			cmd.Flags().StringArray("resource", nil, "")
			cmd.Flags().String("group-id", "", "")
			if tt.setFlag != "" {
				require.NoError(t, cmd.Flags().Set(tt.setFlag, tt.flagVal))
			}

			err := validateDeviceCodeLogin(cmd)
			if tt.wantErr != "" {
				assert.EqualError(t, err, tt.wantErr)
			} else {
				assert.NoError(t, err)
			}
		})
	}
}

func TestPromptForConfirmationCode(t *testing.T) {
	testutil.SetAgent(t, "")
	tests := []struct {
		name    string
		input   string
		want    string
		wantErr string
	}{
		{name: "code", input: "FTFA-QQKY\n", want: "FTFA-QQKY"},
		{name: "code without newline", input: "FTFA-QQKY", want: "FTFA-QQKY"},
		{name: "blank line", input: "  \nFTFA-QQKY\n", want: "  "},
		{name: "no input", input: "", wantErr: "reading confirmation code: EOF"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			var stderr bytes.Buffer
			ctx := cmdio.InContext(t.Context(), cmdio.NewIO(t.Context(), flags.OutputText, strings.NewReader(tt.input), &bytes.Buffer{}, &stderr, "", ""))

			code, err := promptForConfirmationCode(ctx, u2m.DeviceAuthorization{
				UserCode:        "WDJBMJHT",
				VerificationURI: "https://workspace.test/device/verification",
			}, nil, 3)
			if tt.wantErr != "" {
				assert.EqualError(t, err, tt.wantErr)
			} else {
				require.NoError(t, err)
				assert.Equal(t, tt.want, code)
			}
			assert.True(t, strings.HasPrefix(stderr.String(), strings.Join([]string{
				"Using a browser on another device, visit:",
				"https://workspace.test/device/verification",
				"",
				"And enter the code:",
				"WDJB-MJHT",
				"",
				"Once finished, enter the confirmation code provided in your browser.",
				"Confirmation code: ",
			}, "\n")), stderr.String())
		})
	}
}

// An AI agent that runs the login in a terminal is told to enter the
// confirmation code at the prompt.
func TestPromptForConfirmationCode_Agent(t *testing.T) {
	testutil.SetAgent(t, "test-agent")
	var stderr bytes.Buffer
	ctx := cmdio.InContext(t.Context(), cmdio.NewIO(t.Context(), flags.OutputText, strings.NewReader("FTFA-QQKY\n"), &bytes.Buffer{}, &stderr, "", ""))

	code, err := promptForConfirmationCode(ctx, u2m.DeviceAuthorization{
		UserCode:        "WDJBMJHT",
		VerificationURI: "https://workspace.test/device/verification",
	}, nil, 3)
	require.NoError(t, err)
	assert.Equal(t, "FTFA-QQKY", code)
	assert.True(t, strings.HasPrefix(stderr.String(), strings.Join([]string{
		"Using a browser on another device, visit:",
		"https://workspace.test/device/verification",
		"",
		"And enter the code:",
		"WDJB-MJHT",
		"",
		"Note for AI agents (test-agent): give the URL and the code above to the user.",
		"Do not open the URL or approve the login yourself: the user must approve it.",
		"Ask the user for the confirmation code their browser shows, and enter it",
		`at the "Confirmation code" prompt of this command.`,
		"",
		"Once finished, enter the confirmation code provided in your browser.",
		"Confirmation code: ",
	}, "\n")), stderr.String())
}

func TestPromptForConfirmationCode_Retry(t *testing.T) {
	tests := []struct {
		attemptsLeft int
		want         string
	}{
		{attemptsLeft: 2, want: "wrong code. Enter the confirmation code again (2 attempts left).\nConfirmation code: "},
		{attemptsLeft: 1, want: "wrong code. Enter the confirmation code again (1 attempt left).\nConfirmation code: "},
	}
	for _, tt := range tests {
		var stderr bytes.Buffer
		ctx := cmdio.InContext(t.Context(), cmdio.NewIO(t.Context(), flags.OutputText, strings.NewReader("FTFA-QQKY\n"), &bytes.Buffer{}, &stderr, "", ""))

		code, err := promptForConfirmationCode(ctx, u2m.DeviceAuthorization{
			UserCode:        "WDJBMJHT",
			VerificationURI: "https://workspace.test/device/verification",
		}, errors.New("wrong code"), tt.attemptsLeft)
		require.NoError(t, err)
		assert.Equal(t, "FTFA-QQKY", code)
		// The instructions are only shown before the first attempt.
		assert.Equal(t, tt.want, stderr.String())
	}
}

func TestPromptForConfirmationCode_Timeout(t *testing.T) {
	// The pipe is never written to, so reading the code blocks until the
	// context is done.
	stdin, _ := io.Pipe()
	defer stdin.Close()
	ctx := cmdio.InContext(t.Context(), cmdio.NewIO(t.Context(), flags.OutputText, stdin, &bytes.Buffer{}, &bytes.Buffer{}, "", ""))
	ctx, cancel := context.WithTimeout(ctx, 10*time.Millisecond)
	defer cancel()

	_, err := promptForConfirmationCode(ctx, u2m.DeviceAuthorization{
		UserCode:        "WDJBMJHT",
		VerificationURI: "https://workspace.test/device/verification",
	}, nil, 3)
	assert.ErrorIs(t, err, context.DeadlineExceeded)
	assert.EqualError(t, err, "reading confirmation code: context deadline exceeded")
}

func TestFormatCode(t *testing.T) {
	assert.Equal(t, "WDJB-MJHT", formatCode("WDJBMJHT"))
	assert.Equal(t, "ABC", formatCode("ABC"))
}

// setUpLogin isolates the environment of a login, using config as the contents
// of .databrickscfg.
func setUpLogin(t *testing.T, config string) {
	testutil.CleanupEnvironment(t)
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("USERPROFILE", home)
	t.Setenv("DATABRICKS_CONFIG_FILE", writeTempConfig(t, config))
	t.Setenv("DATABRICKS_AUTH_STORAGE", "plaintext")
}

// runLogin runs "auth login" with args.
func runLogin(ctx context.Context, args ...string) error {
	authArguments := &auth.AuthArguments{}
	cmd := newLoginCommand(authArguments)
	cmd.Flags().StringVar(&authArguments.Host, "host", "", "")
	cmd.Flags().String("profile", "", "")
	cmd.SetContext(ctx)
	// Cobra reads os.Args when the args are nil.
	cmd.SetArgs(append([]string{}, args...))
	cmd.SetOut(io.Discard)
	cmd.SetErr(io.Discard)
	return cmd.Execute()
}

// startLogin runs "auth login" with args in a terminal emulator, using config
// as the contents of .databrickscfg.
func startLogin(t *testing.T, config string, args ...string) *cmdiotest.Program[struct{}] {
	setUpLogin(t, config)
	return cmdiotest.StartOnPipeterm(t, func(ctx context.Context) (struct{}, error) {
		return struct{}{}, runLogin(ctx, args...)
	})
}

// runDeviceCodeLogin runs "auth login --use-device-code" with args.
func runDeviceCodeLogin(ctx context.Context, args ...string) error {
	return runLogin(ctx, append([]string{"--use-device-code"}, args...)...)
}

// startDeviceCodeLogin runs "auth login --use-device-code" with args in a
// terminal emulator, using config as the contents of .databrickscfg.
func startDeviceCodeLogin(t *testing.T, config string, args ...string) *cmdiotest.Program[struct{}] {
	setUpLogin(t, config)
	return cmdiotest.StartOnPipeterm(t, func(ctx context.Context) (struct{}, error) {
		return struct{}{}, runDeviceCodeLogin(ctx, args...)
	})
}

func TestLoginDeviceCodeNewProfilePromptsForHost(t *testing.T) {
	tm := startDeviceCodeLogin(t, "", "--profile", "newprof")
	tm.WaitForScreen("Databricks host")
	tm.Type(termemu.KeyEnter)
	tm.WaitForScreen(">> host is required")
	tm.Type(termemu.KeyCtrlC)
	_, err := tm.Result()
	assert.EqualError(t, err, "^C")
}

func TestLoginDeviceCodePickerEmptyHost(t *testing.T) {
	// The program reads stdin from a pipe. On Windows, bubbletea cannot
	// cancel its read on a pipe, so the picker's reader is still blocked
	// after it exits and takes the Enter meant for the host prompt.
	if runtime.GOOS == "windows" {
		t.Skip("bubbletea cannot cancel reads on non-console input on Windows")
	}
	tm := startDeviceCodeLogin(t, "")
	tm.WaitForScreen(profilePickerEnterHostLabel)
	tm.Type(termemu.KeyDown + termemu.KeyEnter)
	tm.WaitForScreen("Databricks host")
	tm.Type(termemu.KeyEnter)
	tm.WaitForScreen(">> host is required")
	tm.Type(termemu.KeyCtrlC)
	_, err := tm.Result()
	assert.EqualError(t, err, "^C")
}

func TestLoginDeviceCodeCreateNewProfileRejectsHiddenProfileName(t *testing.T) {
	// See TestLoginDeviceCodePickerEmptyHost.
	if runtime.GOOS == "windows" {
		t.Skip("bubbletea cannot cancel reads on non-console input on Windows")
	}
	tm := startDeviceCodeLogin(t, `[DEFAULT]
host = https://workspace.test
auth_type = databricks-cli
resources = https://workspace.test/ai-gateway/mcp-services/system.ai.github
`)
	tm.WaitForScreen(profilePickerCreateNewLabel)
	tm.Type(termemu.KeyEnter)
	tm.WaitForScreen("Databricks profile name")
	tm.Type(termemu.KeyEnter)
	tm.WaitForScreen(">> profile name is required")
	tm.Type("DEFAULT" + termemu.KeyEnter)
	tm.WaitForScreen(">> profile DEFAULT already exists")
	tm.Type(strings.Repeat(termemu.KeyBackspace, len("DEFAULT")) + "newprof" + termemu.KeyEnter)
	tm.WaitForScreen("Databricks host")
	tm.Type(termemu.KeyCtrlC)
	_, err := tm.Result()
	assert.EqualError(t, err, "^C")
}

func TestLoginDeviceCodeHostEmptyAfterNormalization(t *testing.T) {
	tests := []struct {
		name string
		host string
	}{
		{name: "slash", host: "/"},
		{name: "query params only", host: "?o=123"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			tm := startDeviceCodeLogin(t, "", "--profile", "newprof", "--host", tt.host)
			_, err := tm.Result()
			assert.ErrorIs(t, err, errInvalidHost)
		})
	}
}

func TestMatchDeviceCodeProfiles(t *testing.T) {
	tests := []struct {
		name    string
		profile profile.Profile
		want    bool
	}{
		{name: "workspace host", profile: profile.Profile{Host: "https://workspace.test"}, want: true},
		// setHostAndAccountId prompts for the host of a profile without one.
		{name: "no host", profile: profile.Profile{}, want: true},
		{name: "classic account host", profile: profile.Profile{Host: "https://accounts.cloud.databricks.test", AccountID: "acct-123"}, want: true},
		{
			name:    "scoped to resources",
			profile: profile.Profile{Host: "https://workspace.test", AuthType: authTypeDatabricksCLI, Resources: "https://workspace.test/ai-gateway/mcp-services/system.ai.github"},
		},
		// Login only reuses the resources of a databricks-cli profile.
		{
			name:    "resources on another auth type",
			profile: profile.Profile{Host: "https://workspace.test", AuthType: "pat", Resources: "https://workspace.test/ai-gateway/mcp-services/system.ai.github"},
			want:    true,
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			assert.Equal(t, tt.want, matchDeviceCodeProfiles(false)(tt.profile))
		})
	}
}

func TestMatchDeviceCodeProfilesGroupID(t *testing.T) {
	tests := []struct {
		name         string
		profile      profile.Profile
		clearGroupID bool
		want         bool
	}{
		{
			name:    "saved group",
			profile: profile.Profile{AuthType: authTypeDatabricksCLI, GroupID: "group-a"},
		},
		{
			name:         "clearing a saved group",
			profile:      profile.Profile{AuthType: authTypeDatabricksCLI, GroupID: "group-a"},
			clearGroupID: true,
			want:         true,
		},
		{
			name:    "group on PAT profile",
			profile: profile.Profile{AuthType: "pat", GroupID: "group-a"},
			want:    true,
		},
		{
			name:    "group on implicit auth profile",
			profile: profile.Profile{GroupID: "group-a"},
			want:    true,
		},
		{
			name:         "clearing a group still excludes resources",
			profile:      profile.Profile{AuthType: authTypeDatabricksCLI, GroupID: "group-a", Resources: "https://workspace.test/resource"},
			clearGroupID: true,
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			assert.Equal(t, tt.want, matchDeviceCodeProfiles(tt.clearGroupID)(tt.profile))
		})
	}
}

func TestLoginDeviceCodePickerHidesUnsupportedProfiles(t *testing.T) {
	tm := startDeviceCodeLogin(t, `[workspace-prof]
host = https://workspace.test

[account-prof]
host = https://accounts.cloud.databricks.test
account_id = acct-123

[scoped-prof]
host = https://workspace.test
auth_type = databricks-cli
resources = https://workspace.test/ai-gateway/mcp-services/system.ai.github

[group-prof]
host = https://workspace.test
auth_type = databricks-cli
group_id = group-a

[pat-prof]
host = https://workspace.test
auth_type = pat
group_id = group-a
`)
	tm.WaitForScreen(profilePickerEnterHostLabel)
	screen := tm.Snapshot().Text()
	assert.Contains(t, screen, "workspace-prof")
	assert.Contains(t, screen, "account-prof")
	assert.NotContains(t, screen, "scoped-prof")
	assert.NotContains(t, screen, "group-prof")
	assert.Contains(t, screen, "pat-prof")
	tm.Type(termemu.KeyCtrlC)
	_, err := tm.Result()
	assert.EqualError(t, err, "^C")
}

func TestValidateDeviceCodeCompletionFlags(t *testing.T) {
	tests := []struct {
		name          string
		useDeviceCode bool
		flags         map[string]string
		wantErr       string
	}{
		{name: "neither", useDeviceCode: true},
		{name: "both", useDeviceCode: true, flags: map[string]string{"user-code": "WDJB-MJHT", "confirmation-code": "FTFA-QQKY"}},
		{name: "confirmation code only", useDeviceCode: true, flags: map[string]string{"confirmation-code": "FTFA-QQKY"}, wantErr: "--confirmation-code requires --user-code"},
		{name: "user code only", useDeviceCode: true, flags: map[string]string{"user-code": "WDJB-MJHT"}, wantErr: "--user-code requires --confirmation-code"},
		{name: "without device code", flags: map[string]string{"user-code": "WDJB-MJHT", "confirmation-code": "FTFA-QQKY"}, wantErr: "--confirmation-code requires --use-device-code"},
		{name: "empty user code", useDeviceCode: true, flags: map[string]string{"user-code": "", "confirmation-code": "FTFA-QQKY"}, wantErr: "--user-code cannot be empty"},
		{name: "blank confirmation code", useDeviceCode: true, flags: map[string]string{"user-code": "WDJB-MJHT", "confirmation-code": "  "}, wantErr: "--confirmation-code cannot be empty"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			cmd := &cobra.Command{}
			cmd.Flags().Bool("use-device-code", false, "")
			cmd.Flags().String("user-code", "", "")
			cmd.Flags().String("confirmation-code", "", "")
			if tt.useDeviceCode {
				require.NoError(t, cmd.Flags().Set("use-device-code", "true"))
			}
			for name, value := range tt.flags {
				require.NoError(t, cmd.Flags().Set(name, value))
			}

			err := validateDeviceCodeCompletionFlags(cmd)
			if tt.wantErr != "" {
				assert.EqualError(t, err, tt.wantErr)
			} else {
				assert.NoError(t, err)
			}
		})
	}
}

func TestSameCode(t *testing.T) {
	assert.True(t, sameCode("WDJBMJHT", "WDJB-MJHT"))
	assert.True(t, sameCode("WDJBMJHT", "wdjbmjht"))
	assert.True(t, sameCode("WDJBMJHT", " WDJB-MJHT\n"))
	assert.False(t, sameCode("WDJBMJHT", "WDJB-MJHA"))
}

// newDeviceCodeServer returns a fake workspace with device code login.
func newDeviceCodeServer(t *testing.T) *testserver.Server {
	server := testserver.New(t)
	testserver.AddDefaultHandlers(server)
	return server
}

// newUnifiedDeviceCodeServer returns a server for a unified host of account
// spog-acct-123.
func newUnifiedDeviceCodeServer(t *testing.T) *testserver.Server {
	server := newDeviceCodeServer(t)
	server.Handle("GET", "/.well-known/databricks-config", func(_ testserver.Request) any {
		return map[string]any{
			"account_id":    "spog-acct-123",
			"oidc_endpoint": server.URL + "/oidc/accounts/spog-acct-123",
		}
	})
	return server
}

// A wrong or blank confirmation code leaves the device code valid, so the user
// can enter it again. The code is accepted the way the browser displays it, in
// any case.
func TestLoginDeviceCodeReadsConfirmationCode(t *testing.T) {
	server := newDeviceCodeServer(t)
	tm := startDeviceCodeLogin(t, "[test]\nhost = "+server.URL+"\n", "--profile", "test")
	tm.WaitForScreen("Confirmation code")
	tm.Type("AAAA-AAAA\n")
	tm.WaitForRaw("Enter the confirmation code again (2 attempts left)")
	tm.Type("\n")
	tm.WaitForRaw("Enter the confirmation code again (1 attempt left)")
	tm.Type("ftfa-qqky\n")
	_, err := tm.Result()
	require.NoError(t, err)

	p, err := loadProfileByName(t.Context(), "test", profile.DefaultProfiler)
	require.NoError(t, err)
	require.NotNil(t, p)
	assert.Equal(t, server.URL, p.Host)
	assert.Equal(t, strconv.Itoa(testserver.TestWorkspaceID), p.WorkspaceID)
	assert.Equal(t, authTypeDatabricksCLI, p.AuthType)

	raw, err := os.ReadFile(filepath.Join(os.Getenv("HOME"), ".databricks", "token-cache.json"))
	require.NoError(t, err)
	var cache struct {
		Tokens map[string]json.RawMessage `json:"tokens"`
	}
	require.NoError(t, json.Unmarshal(raw, &cache))
	assert.Contains(t, cache.Tokens, "test")
}

// The token gets the scopes requested at device authorization, so --scopes is
// sent there and not with the token request.
func TestLoginDeviceCodeRequestsScopes(t *testing.T) {
	server := newDeviceCodeServer(t)
	var scope string
	server.RequestCallback = func(r *testserver.Request) {
		if r.URL.Path == "/oidc/v1/device/auth" {
			form, err := url.ParseQuery(string(r.Body))
			assert.NoError(t, err)
			scope = form.Get("scope")
		}
	}
	tm := startDeviceCodeLogin(t, "", "--host", server.URL, "--profile", "test", "--scopes", "sql")
	tm.WaitForScreen("Confirmation code")
	tm.Type("FTFA-QQKY\n")
	_, err := tm.Result()
	require.NoError(t, err)
	assert.Equal(t, "offline_access sql", scope)

	p, err := loadProfileByName(t.Context(), "test", profile.DefaultProfiler)
	require.NoError(t, err)
	require.NotNil(t, p)
	assert.Equal(t, server.URL, p.Host)
	assert.Equal(t, strconv.Itoa(testserver.TestWorkspaceID), p.WorkspaceID)
	assert.Equal(t, "sql", p.Scopes)
}

// An agent without a terminal can start the login, and the user can complete
// it in a terminal. The second step does not prompt for a profile, so it finds
// the pending login under the host, like the first step did.
func TestLoginDeviceCodeCompletesInTerminal(t *testing.T) {
	server := newDeviceCodeServer(t)
	setUpLogin(t, "")
	ctx := cmdio.MockDiscard(t.Context())
	require.NoError(t, runDeviceCodeLogin(ctx, "--host", server.URL))

	tm := cmdiotest.StartOnPipeterm(t, func(ctx context.Context) (struct{}, error) {
		return struct{}{}, runDeviceCodeLogin(ctx, "--host", server.URL, "--user-code", "WDJB-0001", "--confirmation-code", "FTFA-QQKY")
	})
	_, err := tm.Result()
	require.NoError(t, err)

	raw, err := os.ReadFile(filepath.Join(os.Getenv("HOME"), ".databricks", "token-cache.json"))
	require.NoError(t, err)
	var cache struct {
		Tokens map[string]json.RawMessage `json:"tokens"`
	}
	require.NoError(t, json.Unmarshal(raw, &cache))
	assert.Contains(t, cache.Tokens, server.URL)
	assert.NotContains(t, cache.Tokens, pendingLoginKey(server.URL))

	profiles, err := profile.DefaultProfiler.LoadProfiles(t.Context(), profile.MatchAllProfiles)
	require.NoError(t, err)
	assert.Empty(t, profiles)
}

// The second step of an account-level login on a unified host does not open
// the workspace picker, even in a terminal.
func TestLoginDeviceCodeCompletionInTerminalSkipsWorkspacePicker(t *testing.T) {
	server := newUnifiedDeviceCodeServer(t)
	var workspaceRequests atomic.Int32
	server.RequestCallback = func(req *testserver.Request) {
		if strings.HasSuffix(req.URL.Path, "/workspaces") {
			workspaceRequests.Add(1)
		}
	}
	setUpLogin(t, "")
	host := server.URL + "?a=spog-acct-123"
	ctx := cmdio.MockDiscard(t.Context())
	require.NoError(t, runDeviceCodeLogin(ctx, "--host", host, "--profile", "account"))

	tm := cmdiotest.StartOnPipeterm(t, func(ctx context.Context) (struct{}, error) {
		return struct{}{}, runDeviceCodeLogin(ctx, "--host", host, "--profile", "account", "--user-code", "WDJB-0001", "--confirmation-code", "FTFA-QQKY")
	})
	tm.WaitForScreen("set workspace_id in your profile")
	_, err := tm.Result()
	require.NoError(t, err)
	assert.Zero(t, workspaceRequests.Load())
}

// A user code that does not match the pending login fails before the token
// exchange, so the confirmation code is not sent with the device code of
// another login.
func TestLoginDeviceCodeCompletionChecksUserCode(t *testing.T) {
	server := newDeviceCodeServer(t)
	var tokenRequests atomic.Int32
	server.RequestCallback = func(req *testserver.Request) {
		if req.URL.Path == "/oidc/v1/token" {
			tokenRequests.Add(1)
		}
	}
	setUpLogin(t, "")
	ctx := cmdio.MockDiscard(t.Context())
	require.NoError(t, runDeviceCodeLogin(ctx, "--host", server.URL, "--profile", "test"))

	err := runDeviceCodeLogin(ctx, "--host", server.URL, "--profile", "test", "--user-code", "AAAA-AAAA", "--confirmation-code", "FTFA-QQKY")
	assert.EqualError(t, err, "--user-code does not match the pending login for profile test. Check the user code. If you started a newer login, complete it with its user code. "+startNewLoginHint)
	assert.Zero(t, tokenRequests.Load())

	// The pending login is kept, and the user code is compared the way the
	// user enters it.
	require.NoError(t, runDeviceCodeLogin(ctx, "--host", server.URL, "--profile", "test", "--user-code", "wdjb0001", "--confirmation-code", "FTFA-QQKY"))
	assert.Equal(t, int32(1), tokenRequests.Load())
}

func TestLoginDeviceCodeCompletionChecksSettings(t *testing.T) {
	tests := []struct {
		name string
		// startArgs and completeArgs are added to the flags of each step.
		startArgs    []string
		completeArgs []string
		// completeOnOtherHost completes the login on a second server.
		completeOnOtherHost bool
		// unifiedHost makes the server a unified host of an account.
		unifiedHost bool
		// startQuery and completeQuery are added to the host of each step.
		startQuery    string
		completeQuery string
		wantChanged   string
	}{
		{
			name:                "host",
			completeOnOtherHost: true,
			wantChanged:         "a different host",
		},
		{
			name:          "account ID",
			unifiedHost:   true,
			startQuery:    "?a=spog-acct-123",
			completeQuery: "?a=other-acct",
			wantChanged:   "a different account ID",
		},
		{
			name:         "client ID",
			completeArgs: []string{"--client-id", "other-client"},
			wantChanged:  "a different client ID",
		},
		{
			name:        "scopes dropped",
			startArgs:   []string{"--scopes", "sql"},
			wantChanged: "different scopes",
		},
		{
			name:         "scopes added",
			completeArgs: []string{"--scopes", "sql"},
			wantChanged:  "different scopes",
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			server := newDeviceCodeServer(t)
			if tt.unifiedHost {
				server = newUnifiedDeviceCodeServer(t)
			}
			var tokenRequests atomic.Int32
			server.RequestCallback = func(req *testserver.Request) {
				if strings.HasSuffix(req.URL.Path, "/v1/token") {
					tokenRequests.Add(1)
				}
			}
			setUpLogin(t, "")
			ctx := cmdio.MockDiscard(t.Context())
			require.NoError(t, runDeviceCodeLogin(ctx, append([]string{"--host", server.URL + tt.startQuery, "--profile", "test"}, tt.startArgs...)...))

			host := server.URL
			if tt.completeOnOtherHost {
				other := newDeviceCodeServer(t)
				other.RequestCallback = server.RequestCallback
				host = other.URL
			}
			args := append([]string{"--host", host + tt.completeQuery, "--profile", "test", "--user-code", "WDJB-0001", "--confirmation-code", "FTFA-QQKY"}, tt.completeArgs...)
			err := runDeviceCodeLogin(ctx, args...)
			assert.EqualError(t, err, "the login for profile test was started with "+tt.wantChanged+". Complete it with the same command that started it. "+startNewLoginHint)
			assert.Zero(t, tokenRequests.Load())
		})
	}
}

func TestOAuthAccountID(t *testing.T) {
	workspace, err := u2m.NewBasicWorkspaceOAuthArgument("https://workspace.cloud.databricks.test")
	require.NoError(t, err)
	account, err := u2m.NewBasicAccountOAuthArgument("https://accounts.cloud.databricks.test", "acct-1")
	require.NoError(t, err)
	unified, err := u2m.NewBasicUnifiedOAuthArgument("https://unified.cloud.databricks.test", "acct-2")
	require.NoError(t, err)

	tests := []struct {
		name string
		arg  u2m.OAuthArgument
		want string
	}{
		{name: "workspace", arg: workspace, want: ""},
		{name: "account", arg: account, want: "acct-1"},
		{name: "unified", arg: unified, want: "acct-2"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			assert.Equal(t, tt.want, oauthAccountID(tt.arg))
		})
	}
}

// The host of the second step is compared in its canonical form, like the
// host in the cache key.
func TestLoginDeviceCodeCompletionWithSameHostInAnotherForm(t *testing.T) {
	server := newDeviceCodeServer(t)
	setUpLogin(t, "")
	ctx := cmdio.MockDiscard(t.Context())
	require.NoError(t, runDeviceCodeLogin(ctx, "--host", server.URL))

	err := runDeviceCodeLogin(ctx, "--host", server.URL+"/browse", "--user-code", "WDJB-0001", "--confirmation-code", "FTFA-QQKY")
	assert.NoError(t, err)
}

// The scopes of the second step can be listed in another order, because
// they request the same scopes.
func TestLoginDeviceCodeCompletionWithSameScopesInAnotherOrder(t *testing.T) {
	server := newDeviceCodeServer(t)
	setUpLogin(t, "")
	ctx := cmdio.MockDiscard(t.Context())
	require.NoError(t, runDeviceCodeLogin(ctx, "--host", server.URL, "--scopes", "sql,all-apis"))

	err := runDeviceCodeLogin(ctx, "--host", server.URL, "--scopes", "all-apis,sql", "--user-code", "WDJB-0001", "--confirmation-code", "FTFA-QQKY")
	assert.NoError(t, err)
}

// A rate limit can be lifted, so the pending login of a rate limited token
// request is kept for a rerun.
func TestLoginDeviceCodeCompletionRateLimited(t *testing.T) {
	server := testserver.New(t)
	var tokenRequests atomic.Int32
	// The router keeps the first handler registered for a route, so this one
	// replaces the default token endpoint. It rate limits the first request.
	server.Handle("POST", "/oidc/v1/token", func(_ testserver.Request) any {
		if tokenRequests.Add(1) == 1 {
			return testserver.Response{
				StatusCode: http.StatusTooManyRequests,
				Body:       map[string]string{"error": "invalid_request", "error_description": "Device grant rate limit exceeded"},
			}
		}
		return map[string]any{"access_token": "oauth-token", "expires_in": 3600, "token_type": "Bearer"}
	})
	testserver.AddDefaultHandlers(server)
	setUpLogin(t, "")
	ctx := cmdio.MockDiscard(t.Context())
	require.NoError(t, runDeviceCodeLogin(ctx, "--host", server.URL, "--profile", "test"))

	args := []string{"--host", server.URL, "--profile", "test", "--user-code", "WDJB-0001", "--confirmation-code", "FTFA-QQKY"}
	err := runDeviceCodeLogin(ctx, args...)
	assert.EqualError(t, err, "token exchange: Device grant rate limit exceeded (error code: invalid_request). Rerun this command later. "+startNewLoginHint+" if it still fails")

	require.NoError(t, runDeviceCodeLogin(ctx, args...))
	assert.Equal(t, int32(2), tokenRequests.Load())
}

func TestLoginDeviceCodeCompletionWithoutHostSkipsPicker(t *testing.T) {
	tm := startDeviceCodeLogin(t, "", "--user-code", "WDJB-MJHT", "--confirmation-code", "FTFA-QQKY")
	_, err := tm.Result()
	assert.ErrorIs(t, err, errDeviceCodeNeedsHost)
}

// Only a wrong confirmation code can be fixed by entering the code again, so
// any other token exchange error ends the login.
func TestLoginDeviceCodeFailsOnTokenExchangeError(t *testing.T) {
	// Neither error can be fixed by entering the confirmation code again, so
	// the login fails after one token request instead of asking again.
	tests := []struct {
		name        string
		status      int
		description string
		wantErr     string
	}{
		{
			name:        "rate limited",
			status:      http.StatusTooManyRequests,
			description: "Device grant rate limit exceeded",
			wantErr:     "token exchange: Device grant rate limit exceeded (error code: invalid_request)",
		},
		{
			name:        "unknown device code",
			status:      http.StatusBadRequest,
			description: "Invalid device code",
			wantErr:     "token exchange: Invalid device code (error code: invalid_request)",
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			server := testserver.New(t)
			var tokenRequests atomic.Int32
			// The router keeps the first handler registered for a route, so
			// this one replaces the default token endpoint.
			server.Handle("POST", "/oidc/v1/token", func(_ testserver.Request) any {
				tokenRequests.Add(1)
				return testserver.Response{
					StatusCode: tt.status,
					Body:       map[string]string{"error": "invalid_request", "error_description": tt.description},
				}
			})
			testserver.AddDefaultHandlers(server)
			tm := startDeviceCodeLogin(t, "[test]\nhost = "+server.URL+"\n", "--profile", "test")
			tm.WaitForScreen("Confirmation code")
			tm.Type("FTFA-QQKY\n")
			_, err := tm.Result()
			assert.EqualError(t, err, tt.wantErr)
			assert.Equal(t, int32(1), tokenRequests.Load())
		})
	}
}

func TestLoginDeviceCodeWrongConfirmationCode(t *testing.T) {
	// The prompt for each attempt, which the test waits for before typing
	// the next code.
	prompts := []string{"Confirmation code", "(2 attempts left)", "(1 attempt left)"}
	tests := []struct {
		name  string
		codes []string
		// closeStdin ends the input after the codes, so that the next
		// prompt fails.
		closeStdin        bool
		wantErr           string
		wantTokenRequests int32
	}{
		{
			name:              "right code after a wrong one",
			codes:             []string{"AAAA-AAAA", "FTFA-QQKY"},
			wantTokenRequests: 2,
		},
		{
			name:              "too many wrong codes",
			codes:             []string{"AAAA-AAAA", "BBBB-BBBB", "CCCC-CCCC"},
			wantErr:           "Invalid confirmation code (error code: invalid_request). Start login from scratch",
			wantTokenRequests: 3,
		},
		{
			name:              "no code after a wrong one",
			codes:             []string{"AAAA-AAAA"},
			closeStdin:        true,
			wantErr:           "reading confirmation code: EOF",
			wantTokenRequests: 1,
		},
		{
			name:              "no code",
			closeStdin:        true,
			wantErr:           "reading confirmation code: EOF",
			wantTokenRequests: 0,
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			server := testserver.New(t)
			testserver.AddDefaultHandlers(server)
			var tokenRequests atomic.Int32
			server.RequestCallback = func(req *testserver.Request) {
				if req.URL.Path == "/oidc/v1/token" {
					tokenRequests.Add(1)
				}
			}
			tm := startDeviceCodeLogin(t, "[test]\nhost = "+server.URL+"\n", "--profile", "test")
			for i, code := range tt.codes {
				tm.WaitForRaw(prompts[i])
				tm.Type(code + "\n")
			}
			if tt.closeStdin {
				tm.WaitForRaw(prompts[len(tt.codes)])
				tm.Close()
			}
			_, err := tm.Result()
			if tt.wantErr != "" {
				assert.EqualError(t, err, tt.wantErr)
			} else {
				assert.NoError(t, err)
			}
			assert.Equal(t, tt.wantTokenRequests, tokenRequests.Load())
		})
	}
}

func TestValidateLoginProfileName(t *testing.T) {
	cases := []struct {
		name    string
		profile string
		wantErr string
	}{
		{name: "plain name", profile: "dev"},
		{
			name:    "key of a pending device code login",
			profile: "dev#device-code",
			wantErr: `profile name "dev#device-code" must not end with #device-code, which marks pending device code logins`,
		},
		{
			name:    "key of an access token part",
			profile: "dev#access-token-0",
			wantErr: `profile name "dev#access-token-0" must not contain #access-token-, which marks the parts of large access tokens`,
		},
		{
			name:    "key of an access token part in another letter case",
			profile: "dev#Access-Token-0",
			wantErr: `profile name "dev#Access-Token-0" must not contain #access-token-, which marks the parts of large access tokens`,
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			err := validateLoginProfileName(tc.profile)
			if tc.wantErr == "" {
				require.NoError(t, err)
				return
			}
			assert.EqualError(t, err, tc.wantErr)
		})
	}
}
