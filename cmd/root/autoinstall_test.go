package root_test

import (
	"context"
	"errors"
	"io"
	"os"
	"testing"

	"github.com/databricks/cli/cmd/root"
	"github.com/spf13/cobra"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func newAfterCommandTestRoot(t *testing.T, opts ...root.TreeOption) *root.Tree {
	r := root.NewTree(t.Context(), opts...)
	r.SetOut(io.Discard)
	r.SetErr(io.Discard)
	r.Add(root.CommandSpec{
		Use:   "jobs",
		Short: "jobs commands",
		Build: func(ctx context.Context, cmd *cobra.Command) {
			cmd.AddCommand(&cobra.Command{Use: "ok", RunE: func(*cobra.Command, []string) error { return nil }})
			cmd.AddCommand(&cobra.Command{Use: "fail", RunE: func(*cobra.Command, []string) error { return errors.New("failed") }})
		},
	})
	return r
}

func TestPostRunCallsAfterCommandWithTheCommand(t *testing.T) {
	var ran []string
	tree := newAfterCommandTestRoot(t, root.WithAfterCommand(func(_ context.Context, cmd *cobra.Command) os.Signal {
		ran = append(ran, cmd.CommandPath())
		return nil
	}))

	err := tree.Execute(t.Context(), []string{"jobs", "ok"})
	require.NoError(t, err)
	assert.Equal(t, []string{"databricks jobs ok"}, ran)
}

func TestPostRunSkipsAfterCommandAfterAFailedCommand(t *testing.T) {
	var ran []string
	tree := newAfterCommandTestRoot(t, root.WithAfterCommand(func(_ context.Context, cmd *cobra.Command) os.Signal {
		ran = append(ran, cmd.CommandPath())
		return nil
	}))

	err := tree.Execute(t.Context(), []string{"jobs", "fail"})
	require.Error(t, err)
	assert.Empty(t, ran)
}

func TestPostRunSkipsAfterCommandForHelpVersionAndParentCommands(t *testing.T) {
	for _, args := range [][]string{
		{"--help"},
		{"jobs", "--help"},
		{"--version"},
		{"jobs"},
	} {
		var ran []string
		tree := newAfterCommandTestRoot(t, root.WithAfterCommand(func(_ context.Context, cmd *cobra.Command) os.Signal {
			ran = append(ran, cmd.CommandPath())
			return nil
		}))

		err := tree.Execute(t.Context(), args)
		require.NoError(t, err, args)
		assert.Empty(t, ran, args)
	}
}

func TestPostRunWithoutAfterCommand(t *testing.T) {
	err := newAfterCommandTestRoot(t).Execute(t.Context(), []string{"jobs", "ok"})
	assert.NoError(t, err)
}
