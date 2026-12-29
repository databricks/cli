package root

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/databricks/cli/internal/testutil"
	"github.com/databricks/cli/libs/aitools/agents"
	"github.com/databricks/cli/libs/env"
	"github.com/databricks/databricks-sdk-go/apierr"
	sdkgoapierr "github.com/databricks/sdk-go/core/apierr"
	"github.com/spf13/cobra"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

type noticeRun struct {
	stdout, stderr string
	err            error
}

// runNotice runs the command at args under a root with the given RunE bodies,
// whose commands call run.
func runNotice(t *testing.T, ctx context.Context, args []string, run func(cmd *cobra.Command) error) noticeRun {
	t.Helper()
	root := &cobra.Command{Use: "databricks", SilenceUsage: true, SilenceErrors: true}
	for _, name := range []string{"clusters", "feedback"} {
		root.AddCommand(&cobra.Command{Use: name, RunE: func(cmd *cobra.Command, _ []string) error { return run(cmd) }})
	}
	auth := &cobra.Command{Use: "auth"}
	auth.AddCommand(&cobra.Command{Use: "token", RunE: func(cmd *cobra.Command, _ []string) error { return run(cmd) }})
	root.AddCommand(auth)
	var stdout, stderr bytes.Buffer
	root.SetOut(&stdout)
	root.SetErr(&stderr)
	err := execute(ctx, root, args)
	return noticeRun{stdout.String(), stderr.String(), err}
}

func noticeCtx(t *testing.T, agentVar string) context.Context {
	if agentVar != "" {
		testutil.SetAgentEnv(t, agentVar, "1")
	} else {
		testutil.SetAgentEnv(t)
	}
	ctx := env.Set(t.Context(), "DATABRICKS_CACHE_DIR", t.TempDir())
	ctx = env.Set(ctx, "DATABRICKS_CACHE_ENABLED", "true")
	return env.WithUserHomeDir(ctx, t.TempDir())
}

func invariant() error { return &InvariantError{Err: errors.New("internal error: x was not built")} }

func TestFeedbackNoticeOnWrappedInvariantError(t *testing.T) {
	ctx := noticeCtx(t, "CLAUDECODE")
	r := runNotice(t, ctx, []string{"clusters"}, func(*cobra.Command) error {
		return fmt.Errorf("wrapped: %w", invariant())
	})
	require.Error(t, r.err)
	assert.Equal(t, 1, ExitStatus(r.err))
	assert.Empty(t, r.stdout)
	assert.Equal(t, "Error: wrapped: internal error: x was not built\n"+agents.FeedbackNoticeText+"\n", r.stderr)
}

func TestFeedbackNoticeForAPIErrors(t *testing.T) {
	cases := map[string]struct {
		err    error
		notice bool
	}{
		"api 400": {
			err: &apierr.APIError{StatusCode: 400, Message: "bad"},
		},
		"api 429": {
			err: &apierr.APIError{StatusCode: 429, Message: "bad"},
		},
		"api 500": {
			err:    &apierr.APIError{StatusCode: 500, Message: "bad"},
			notice: true,
		},
		"api 503": {
			err:    &apierr.APIError{StatusCode: 503, Message: "bad"},
			notice: true,
		},
		"wrapped 500": {
			err:    fmt.Errorf("w: %w", &apierr.APIError{StatusCode: 500}),
			notice: true,
		},
		"api 400 does not exist": {
			err: &apierr.APIError{StatusCode: 400, ErrorCode: "INVALID_PARAMETER_VALUE", Message: "Cluster 1 does not exist"},
		},
		"api 409": {
			err: &apierr.APIError{StatusCode: 409, ErrorCode: "RESOURCE_ALREADY_EXISTS", Message: "exists"},
		},
		"api 401": {
			err: &apierr.APIError{StatusCode: 401, Message: "bad"},
		},
		"api 404": {
			err: &apierr.APIError{StatusCode: 404, Message: "bad"},
		},
		"api 403": {
			err: &apierr.APIError{StatusCode: 403, Message: "bad"},
		},
		"sdk-go 500": {
			err:    sdkgoapierr.FromHTTP(sdkgoapierr.HTTPInput{StatusCode: 500, Body: []byte(`{"error_code": "INTERNAL_ERROR", "message": "bad"}`)}),
			notice: true,
		},
		"sdk-go 400": {
			err: sdkgoapierr.FromHTTP(sdkgoapierr.HTTPInput{StatusCode: 400, Body: []byte(`{"error_code": "INVALID_PARAMETER_VALUE", "message": "bad"}`)}),
		},
		"untyped": {
			err: errors.New("boom"),
		},
		"canceled": {
			err: context.Canceled,
		},
		"invalid args": {
			err: &InvalidArgsError{Message: "bad args", Command: &cobra.Command{Use: "x"}},
		},
	}
	for name, c := range cases {
		t.Run(name, func(t *testing.T) {
			ctx := noticeCtx(t, "CLAUDECODE")
			r := runNotice(t, ctx, []string{"clusters"}, func(*cobra.Command) error { return c.err })
			require.Error(t, r.err)
			assert.Empty(t, r.stdout)
			if c.notice {
				assert.True(t, strings.HasSuffix(r.stderr, agents.FeedbackNoticeText+"\n"), r.stderr)
			} else {
				assert.NotContains(t, r.stderr, "databricks feedback")
			}
			assert.LessOrEqual(t, strings.Count(r.stderr, "databricks feedback"), 1)
		})
	}
}

func TestFeedbackNoticeSkippedForFlagErrors(t *testing.T) {
	ctx := noticeCtx(t, "CLAUDECODE")
	r := runNotice(t, ctx, []string{"clusters", "--nope"}, func(*cobra.Command) error { return nil })
	require.Error(t, r.err)
	assert.NotContains(t, r.stderr, "databricks feedback")
}

func TestFeedbackNoticeSkippedWhenIneligible(t *testing.T) {
	cases := map[string]struct {
		agentVar string
		args     []string
		envVar   string
	}{
		"no agent": {
			args: []string{"clusters"},
		},
		"not an agent": {
			agentVar: "CLAUDECODE",
			args:     []string{"clusters"},
			envVar:   "DATABRICKS_NOT_AN_AGENT",
		},
		"features off": {
			agentVar: "CLAUDECODE",
			args:     []string{"clusters"},
			envVar:   "DATABRICKS_CLI_DISABLE_AGENT_FEATURES",
		},
		"feedback itself": {
			agentVar: "CLAUDECODE",
			args:     []string{"feedback"},
		},
		"credential token": {
			agentVar: "CLAUDECODE",
			args:     []string{"auth", "token"},
		},
		"self exec": {
			agentVar: "CLAUDECODE",
			args:     []string{"clusters"},
			envVar:   "DATABRICKS_CLI_SELF_EXEC",
		},
	}
	for name, c := range cases {
		t.Run(name, func(t *testing.T) {
			ctx := noticeCtx(t, c.agentVar)
			if c.envVar != "" {
				ctx = env.Set(ctx, c.envVar, "1")
			}
			r := runNotice(t, ctx, c.args, func(*cobra.Command) error { return invariant() })
			require.Error(t, r.err)
			assert.Contains(t, r.stderr, "internal error: x was not built")
			assert.NotContains(t, r.stderr, "databricks feedback")
		})
	}
}

// runInvariantWithCache runs a command that fails with an invariant error, as
// the agent that agentVar detects, with its hint markers in cacheDir.
func runInvariantWithCache(t *testing.T, cacheDir, agentVar string) noticeRun {
	ctx := noticeCtx(t, agentVar)
	ctx = env.Set(ctx, "DATABRICKS_CACHE_DIR", cacheDir)
	return runNotice(t, ctx, []string{"clusters"}, func(*cobra.Command) error { return invariant() })
}

func TestFeedbackNoticeCooldownPerProviderAndExpiry(t *testing.T) {
	cacheDir := t.TempDir()
	run := func(agentVar string) noticeRun { return runInvariantWithCache(t, cacheDir, agentVar) }
	assert.Contains(t, run("CLAUDECODE").stderr, "databricks feedback")
	// Repeated call within the cooldown: quiet.
	assert.NotContains(t, run("CLAUDECODE").stderr, "databricks feedback")
	// Another provider has its own cooldown.
	assert.Contains(t, run("CURSOR_AGENT").stderr, "databricks feedback")
	assert.NotContains(t, run("CURSOR_AGENT").stderr, "databricks feedback")

	// The fake clock: age every marker past 24 hours.
	old := time.Now().Add(-25 * time.Hour)
	require.NoError(t, filepath.WalkDir(cacheDir, func(p string, d os.DirEntry, err error) error {
		if err == nil && !d.IsDir() {
			return os.Chtimes(p, old, old)
		}
		return err
	}))
	assert.Contains(t, run("CLAUDECODE").stderr, "databricks feedback")
}

func TestFeedbackNoticeSkippedWhenCacheIsDisabled(t *testing.T) {
	ctx := noticeCtx(t, "CLAUDECODE")
	ctx = env.Set(ctx, "DATABRICKS_CACHE_ENABLED", "false")
	r := runNotice(t, ctx, []string{"clusters"}, func(*cobra.Command) error { return invariant() })
	require.Error(t, r.err)
	assert.NotContains(t, r.stderr, "databricks feedback")
}

func TestFeedbackNoticeOnPanicKeepsDiagnosticAndStatus(t *testing.T) {
	ctx := noticeCtx(t, "CLAUDECODE")
	r := runNotice(t, ctx, []string{"clusters"}, func(*cobra.Command) error { panic("kaboom") })
	require.EqualError(t, r.err, "panic: kaboom")
	assert.Equal(t, 1, ExitStatus(r.err))
	assert.Empty(t, r.stdout)
	assert.Contains(t, r.stderr, "The Databricks CLI unexpectedly had a fatal error.")
	assert.Contains(t, r.stderr, "Panic Payload: kaboom")
	assert.Contains(t, r.stderr, "Stack Trace:")
	assert.Contains(t, r.stderr, "https://github.com/databricks/cli\n\nCLI Version")
	assert.True(t, strings.HasSuffix(r.stderr, agents.FeedbackNoticeText+"\n"))
	assert.Equal(t, 1, strings.Count(r.stderr, "databricks feedback"))
}

func TestPanicKeepsGitHubLineAndNoNoticeForPeopleAndExcludedCommands(t *testing.T) {
	for name, c := range map[string]struct {
		agentVar string
		args     []string
	}{
		"person": {
			args: []string{"clusters"},
		},
		"feedback itself": {
			agentVar: "CLAUDECODE",
			args:     []string{"feedback"},
		},
		"credential helper": {
			agentVar: "CLAUDECODE",
			args:     []string{"auth", "token"},
		},
	} {
		t.Run(name, func(t *testing.T) {
			ctx := noticeCtx(t, c.agentVar)
			r := runNotice(t, ctx, c.args, func(*cobra.Command) error { panic("kaboom") })
			require.EqualError(t, r.err, "panic: kaboom")
			assert.Contains(t, r.stderr, "https://github.com/databricks/cli")
			assert.NotContains(t, r.stderr, "databricks feedback")
		})
	}
}

func TestPlaceholderErrorIsInvariant(t *testing.T) {
	tree := NewTree(t.Context())
	tree.Add(CommandSpec{Use: "demo", Short: "demo"})
	// Run the placeholder without building it.
	err := tree.cmd.Commands()[0].RunE(tree.cmd.Commands()[0], nil)
	require.Error(t, err)
	assert.ErrorAs(t, err, new(*InvariantError))
	assert.Equal(t, "internal error: databricks demo was not built before running", err.Error())
}

// A failure that prints the feedback pointer drops the deferred install hint;
// a failure that does not still gets the install hint after the error.
func TestFeedbackNoticeDropsInstallHint(t *testing.T) {
	for _, tc := range []struct {
		name         string
		err          error
		wantFeedback bool
		wantHint     bool
	}{
		{
			name:         "5xx prints feedback pointer and drops install hint",
			err:          &apierr.APIError{StatusCode: 500, Message: "boom"},
			wantFeedback: true,
			wantHint:     false,
		},
		{
			name:         "4xx keeps install hint",
			err:          &apierr.APIError{StatusCode: 400, Message: "bad"},
			wantFeedback: false,
			wantHint:     true,
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			ctx := noticeCtx(t, "CLAUDECODE")
			ctx = env.Set(ctx, "CLAUDE_CODE_SESSION_ID", "sess-"+tc.name)
			tree := NewTree(ctx)
			tree.Add(CommandSpec{
				Use: "clusters",
				Build: func(_ context.Context, cmd *cobra.Command) {
					cmd.RunE = func(*cobra.Command, []string) error { return tc.err }
				},
			})
			var stdout, stderr bytes.Buffer
			tree.SetOut(&stdout)
			tree.SetErr(&stderr)
			err := tree.Execute(ctx, []string{"clusters"})
			require.Error(t, err)
			if tc.wantFeedback {
				assert.Contains(t, stderr.String(), agents.FeedbackNoticeText)
			} else {
				assert.NotContains(t, stderr.String(), agents.FeedbackNoticeText)
			}
			if tc.wantHint {
				assert.Contains(t, stderr.String(), "databricks aitools install")
			} else {
				assert.NotContains(t, stderr.String(), "databricks aitools install")
			}
		})
	}
}
