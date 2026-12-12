package root

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/databricks/cli/internal/testutil"
	"github.com/databricks/cli/libs/aitools/agents"
	"github.com/databricks/cli/libs/env"
	"github.com/databricks/databricks-sdk-go/apierr"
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
	// The pre-run hook of newRootCommand records the active command the same way.
	root.PersistentPreRunE = func(cmd *cobra.Command, _ []string) error {
		if active, ok := cmd.Context().Value(activeCommandKey{}).(**cobra.Command); ok {
			*active = cmd
		}
		return nil
	}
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

func TestFeedbackNoticeSkippedForOtherErrors(t *testing.T) {
	errs := map[string]error{
		"untyped":      errors.New("boom"),
		"api 400":      &apierr.APIError{StatusCode: 400, Message: "bad"},
		"api 401":      &apierr.APIError{StatusCode: 401, Message: "bad"},
		"api 403":      &apierr.APIError{StatusCode: 403, Message: "bad"},
		"api 429":      &apierr.APIError{StatusCode: 429, Message: "bad"},
		"api 500":      &apierr.APIError{StatusCode: 500, Message: "bad"},
		"api 503":      &apierr.APIError{StatusCode: 503, Message: "bad"},
		"wrapped api":  fmt.Errorf("w: %w", &apierr.APIError{StatusCode: 500}),
		"cancellation": context.Canceled,
		"invalid args": &InvalidArgsError{Message: "bad args", Command: &cobra.Command{Use: "x"}},
	}
	for name, e := range errs {
		t.Run(name, func(t *testing.T) {
			ctx := noticeCtx(t, "CLAUDECODE")
			r := runNotice(t, ctx, []string{"clusters"}, func(*cobra.Command) error { return e })
			require.Error(t, r.err)
			assert.NotContains(t, r.stderr, "databricks feedback")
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
		env      map[string]string
	}{
		"no agent":         {"", []string{"clusters"}, nil},
		"not an agent":     {"CLAUDECODE", []string{"clusters"}, map[string]string{"DATABRICKS_NOT_AN_AGENT": "1"}},
		"features off":     {"CLAUDECODE", []string{"clusters"}, map[string]string{"DATABRICKS_CLI_DISABLE_AGENT_FEATURES": "1"}},
		"feedback itself":  {"CLAUDECODE", []string{"feedback"}, nil},
		"credential token": {"CLAUDECODE", []string{"auth", "token"}, nil},
		"self exec":        {"CLAUDECODE", []string{"clusters"}, map[string]string{"DATABRICKS_CLI_SELF_EXEC": "1"}},
	}
	for name, c := range cases {
		t.Run(name, func(t *testing.T) {
			ctx := noticeCtx(t, c.agentVar)
			for k, v := range c.env {
				ctx = env.Set(ctx, k, v)
			}
			r := runNotice(t, ctx, c.args, func(*cobra.Command) error { return invariant() })
			require.Error(t, r.err)
			assert.Contains(t, r.stderr, "internal error: x was not built")
			assert.NotContains(t, r.stderr, "databricks feedback")
		})
	}
}

func TestFeedbackNoticeCooldownPerProviderAndExpiry(t *testing.T) {
	cacheDir := t.TempDir()
	run := func(agentVar string) noticeRun {
		ctx := noticeCtx(t, agentVar)
		ctx = env.Set(ctx, "DATABRICKS_CACHE_DIR", cacheDir)
		return runNotice(t, ctx, []string{"clusters"}, func(*cobra.Command) error { return invariant() })
	}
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

func TestFeedbackNoticeConcurrentCallsPrintOnce(t *testing.T) {
	ctx := noticeCtx(t, "CLAUDECODE")
	cmd := &cobra.Command{Use: "clusters"}
	(&cobra.Command{Use: "databricks"}).AddCommand(cmd)
	var wg sync.WaitGroup
	var mu sync.Mutex
	n := 0
	for range 8 {
		wg.Go(func() {
			if agents.ClaimFeedbackNotice(ctx, cmd) {
				mu.Lock()
				n++
				mu.Unlock()
			}
		})
	}
	wg.Wait()
	assert.Equal(t, 1, n)
}

func TestFeedbackNoticeSkippedWhenCacheCannotBeWritten(t *testing.T) {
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
	assert.NotContains(t, r.stderr, "github.com/databricks/cli\n\nCLI Version")
	assert.True(t, strings.HasSuffix(r.stderr, agents.FeedbackNoticeText+"\n"))
	assert.Equal(t, 1, strings.Count(r.stderr, "databricks feedback"))
}

func TestPanicKeepsGitHubLineForPeopleAndInFeedback(t *testing.T) {
	for name, c := range map[string]struct {
		agentVar string
		args     []string
	}{
		"person":          {"", []string{"clusters"}},
		"feedback itself": {"CLAUDECODE", []string{"feedback"}},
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
	var stderr bytes.Buffer
	tree.SetErr(&stderr)
	// Run the placeholder without building it.
	err := tree.cmd.Commands()[0].RunE(tree.cmd.Commands()[0], nil)
	require.Error(t, err)
	assert.ErrorAs(t, err, new(*InvariantError))
	assert.Equal(t, "internal error: databricks demo was not built before running", err.Error())
}
