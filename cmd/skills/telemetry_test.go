package skills

import (
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"testing"
	"time"

	"github.com/databricks/cli/cmd/root"
	"github.com/databricks/cli/libs/env"
	libskills "github.com/databricks/cli/libs/skills"
	"github.com/databricks/cli/libs/telemetry"
	"github.com/databricks/cli/libs/telemetry/protos"
	"github.com/spf13/cobra"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestSkillsEventSuccessfulRead(t *testing.T) {
	rec := &libskills.Record{Origin: libskills.OriginLive, Version: "1.4.0", SkillName: "databricks-apps"}
	assert.Equal(t, protos.SkillsCommandEvent{
		Command:               protos.SkillsCommandRead,
		SkillName:             "databricks-apps",
		CatalogReleaseVersion: "1.4.0",
		Source:                protos.SkillsSourceLive,
		Outcome:               protos.SkillsCommandOutcomeSucceeded,
	}, skillsEvent(protos.SkillsCommandRead, rec, nil))
}

// A failed read never sends the name it was asked for: it may be a typo or private text.
func TestSkillsEventFailedReadSendsNoName(t *testing.T) {
	rec := &libskills.Record{Origin: libskills.OriginFolder, Version: "1.2.0", SkillName: "typo"}
	err := fmt.Errorf("%w %q", libskills.ErrUnknownSkill, "typo")
	event := skillsEvent(protos.SkillsCommandRead, rec, err)
	assert.Empty(t, event.SkillName)
	assert.Equal(t, protos.SkillsCommandOutcomeFailed, event.Outcome)
	assert.Equal(t, protos.SkillsErrorCategorySkillNotFound, event.ErrorCategory)
}

func TestReleaseVersion(t *testing.T) {
	for in, want := range map[string]string{
		"1.4.0": "1.4.0", "10.0.12": "10.0.12",
		"v1.4.0": "", "1.4": "", "1.4.0-rc1": "", "1..0": "", "1.4.x": "", "01.2.3": "", "": "",
	} {
		assert.Equal(t, want, releaseVersion(in), in)
	}
}

func TestErrorCategory(t *testing.T) {
	var v map[string]any
	tests := map[string]struct {
		err  error
		want protos.SkillsErrorCategory
	}{
		"unknown skill":       {fmt.Errorf("%w", libskills.ErrUnknownSkill), protos.SkillsErrorCategorySkillNotFound},
		"unknown file":        {libskills.ErrUnknownFile, protos.SkillsErrorCategoryFileNotFound},
		"unreachable":         {fmt.Errorf("%w: %w", libskills.ErrSourceUnreachable, errors.New("dial")), protos.SkillsErrorCategorySourceUnavailable},
		"manifest syntax":     {json.Unmarshal([]byte("{"), &v), protos.SkillsErrorCategoryCatalogInvalid},
		"manifest large":      {libskills.ErrManifestTooLarge, protos.SkillsErrorCategoryCatalogInvalid},
		"permission":          {fmt.Errorf("read: %w", fs.ErrPermission), protos.SkillsErrorCategoryPermissionDenied},
		"unreadable manifest": {fmt.Errorf("%w: %w", libskills.ErrSourceUnreachable, &fs.PathError{Op: "open", Path: "manifest.json", Err: fs.ErrPermission}), protos.SkillsErrorCategoryPermissionDenied},
		"filesystem":          {&fs.PathError{Op: "open", Path: "x", Err: errors.New("i/o")}, protos.SkillsErrorCategoryFilesystem},
		"anything else":       {errors.New("something else"), protos.SkillsErrorCategoryUncategorized},
	}
	for name, tc := range tests {
		assert.Equal(t, tc.want, errorCategory(tc.err), name)
	}
}

func TestEventCommand(t *testing.T) {
	tests := []struct {
		name string
		cmd  string
		args []string
		want protos.SkillsCommand
	}{
		{
			name: "read a skill",
			cmd:  "read",
			args: []string{"alpha"},
			want: protos.SkillsCommandRead,
		},
		{
			name: "read a file by name and path",
			cmd:  "read",
			args: []string{"alpha", "references/guide.md"},
			want: protos.SkillsCommandReadFile,
		},
		{
			name: "read a file by name slash path",
			cmd:  "read",
			args: []string{"alpha/references/guide.md"},
			want: protos.SkillsCommandReadFile,
		},
		{
			name: "read-file",
			cmd:  "read-file",
			args: []string{"alpha", "references/guide.md"},
			want: protos.SkillsCommandReadFile,
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			assert.Equal(t, tt.want, eventCommand(tt.cmd, tt.args))
		})
	}
}

// Every subcommand of the group has a command value, so a new or renamed subcommand cannot silently report
// TYPE_UNSPECIFIED.
func TestEverySubcommandHasCommandType(t *testing.T) {
	group := &cobra.Command{Use: "skills"}
	buildCommand(t.Context(), group)
	require.NotEmpty(t, group.Commands())
	for _, c := range group.Commands() {
		assert.NotEqual(t, protos.SkillsCommandUnspecified, commandType(c.Name()), c.Name())
	}
}

// The origin names are the proto's source names by convention only; pin each one.
func TestOriginsMatchProtoSources(t *testing.T) {
	for origin, want := range map[libskills.Origin]protos.SkillsSource{
		libskills.OriginLive:    protos.SkillsSourceLive,
		libskills.OriginCache:   protos.SkillsSourceCache,
		libskills.OriginBundled: protos.SkillsSourceBundled,
		libskills.OriginFolder:  protos.SkillsSourceFolder,
	} {
		assert.Equal(t, want, protos.SkillsSource(origin))
	}
}

func TestRecordRunsEnabledLogsEvent(t *testing.T) {
	group := &cobra.Command{Use: "skills"}
	group.AddCommand(&cobra.Command{Use: "list", RunE: func(*cobra.Command, []string) error { return nil }})
	recordRuns(group)
	group.SetArgs([]string{"list"})
	ctx := telemetry.WithNewLogger(t.Context())
	require.NoError(t, group.ExecuteContext(ctx))
	events := telemetry.BufferedEvents(ctx)
	require.Len(t, events, 1)
	assert.Equal(t, protos.SkillsCommandList, events[0].SkillsCommandEvent.Command)
}

func TestRecordRunsDisabledLogsNothing(t *testing.T) {
	group := &cobra.Command{Use: "skills"}
	group.AddCommand(&cobra.Command{Use: "list", RunE: func(*cobra.Command, []string) error { return nil }})
	recordRuns(group)
	group.SetArgs([]string{"list"})
	ctx := env.Set(telemetry.WithNewLogger(t.Context()), "DATABRICKS_CLI_DISABLE_TELEMETRY", "1")
	assert.NoError(t, group.ExecuteContext(ctx))
	assert.Empty(t, telemetry.BufferedEvents(ctx))
}

// A run whose source resolved waits for a stuck auth resolution only up to telemetryAuthBudget, not the shared budget.
func TestSkillsRunWaitsAtMostTelemetryAuthBudget(t *testing.T) {
	release := make(chan struct{})
	defer close(release)
	origResolver, origBudget := root.TelemetryAuthResolver, root.TelemetryAuthBudget
	t.Cleanup(func() { root.TelemetryAuthResolver, root.TelemetryAuthBudget = origResolver, origBudget })
	root.TelemetryAuthBudget = time.Minute
	root.TelemetryAuthResolver = func(*cobra.Command, []string) error {
		<-release
		return nil
	}

	group := &cobra.Command{Use: "skills"}
	group.AddCommand(&cobra.Command{
		Use: "list",
		RunE: func(cmd *cobra.Command, args []string) error {
			_, err := libskills.Resolve(cmd.Context())
			return err
		},
	})
	recordRuns(group)
	cmd := group.Commands()[0]
	cmd.Flags().String("profile", "", "")
	ctx := env.Set(telemetry.WithNewLogger(t.Context()), "DATABRICKS_CLI_DISABLE_TELEMETRY", "")
	cmd.SetContext(env.Set(ctx, "DATABRICKS_SKILLS_DIR", "../../libs/skills/testdata/release"))

	start := time.Now()
	require.NoError(t, cmd.PreRunE(cmd, nil))
	require.NoError(t, cmd.RunE(cmd, nil))
	elapsed := time.Since(start)
	assert.GreaterOrEqual(t, elapsed, telemetryAuthBudget)
	assert.Less(t, elapsed, 10*time.Second)
}
