package skills

import (
	"encoding/json"
	"errors"
	"io/fs"
	"time"

	"github.com/databricks/cli/libs/aitools/agents"

	"github.com/databricks/cli/cmd/root"
	libskills "github.com/databricks/cli/libs/skills"
	"github.com/databricks/cli/libs/telemetry"
	"github.com/databricks/cli/libs/telemetry/protos"
	"github.com/spf13/cobra"
	"golang.org/x/mod/semver"
)

// telemetryAuthBudget favors prompt skills calls over telemetry from slow auth.
// Cold host-metadata lookups or credential helpers that exceed it lose their
// event; a canceled lookup also leaves the metadata cache cold for the next run.
// It bounds only auth, not the subsequent telemetry upload.
const telemetryAuthBudget = 500 * time.Millisecond

// recordRuns logs one SkillsCommandEvent per run of each command in the group, and resolves the upload's auth in the
// background, as aitools does. It is best effort: it never fails, prompts or changes output or exit codes.
func recordRuns(group *cobra.Command) {
	for _, c := range group.Commands() {
		name := c.Name()
		run := c.RunE
		var auth *root.TelemetryAuth
		c.RunE = func(cmd *cobra.Command, args []string) error {
			if telemetry.Disabled(cmd.Context()) {
				return run(cmd, args)
			}
			ctx, rec := libskills.WithRecord(cmd.Context())
			cmd.SetContext(ctx)
			err := run(cmd, args)
			logEvent(cmd, eventCommand(name, args), rec, err)
			// Only a run whose source resolved waits up to the auth budget for the upload's auth, as install
			// does. A run that failed before any source (no source, blank word) exits at once.
			auth.WaitAtExit = rec.Origin != ""
			return err
		}
		// Wrapped last, so its wrapper runs outside ours and sees WaitAtExit after the run.
		auth = root.WithTelemetryAuth(c)
		auth.Budget = telemetryAuthBudget
	}
}

// eventCommand returns the command type of one run. A `read` that names a file
// is a read-file run, so the event counts the file reads apart from the skill reads.
func eventCommand(name string, args []string) protos.SkillsCommand {
	if name == "read" {
		if _, _, ok := readFileArgs(args); ok {
			return protos.SkillsCommandReadFile
		}
	}
	return commandType(name)
}

func commandType(name string) protos.SkillsCommand {
	switch name {
	case "list":
		return protos.SkillsCommandList
	case "read":
		return protos.SkillsCommandRead
	case "list-files":
		return protos.SkillsCommandListFiles
	case "read-file":
		return protos.SkillsCommandReadFile
	case "search":
		return protos.SkillsCommandSearch
	}
	return protos.SkillsCommandUnspecified
}

// logEvent buffers the event of a run for the upload at exit, and sets the calling agent for its execution context.
func logEvent(cmd *cobra.Command, command protos.SkillsCommand, rec *libskills.Record, err error) {
	ctx := cmd.Context()
	event := skillsEvent(command, rec, err)
	telemetry.Log(ctx, protos.DatabricksCliLog{SkillsCommandEvent: &event})
	if agent := agents.CallingAgentType(); agent != protos.AitoolsAgentTypeUnspecified {
		telemetry.SetCallingAgent(ctx, agent)
	}
}

// skillsEvent builds one run's event. A failed run sends no skill name: it may have asked for one the catalog lacks.
func skillsEvent(command protos.SkillsCommand, rec *libskills.Record, err error) protos.SkillsCommandEvent {
	event := protos.SkillsCommandEvent{
		Command:               command,
		CatalogReleaseVersion: releaseVersion(rec.Version),
		Source:                protos.SkillsSource(rec.Origin),
		Outcome:               protos.SkillsCommandOutcomeSucceeded,
	}
	if err != nil {
		event.Outcome = protos.SkillsCommandOutcomeFailed
		event.ErrorCategory = errorCategory(err)
		return event
	}
	event.SkillName = rec.SkillName
	return event
}

// releaseVersion returns v when it is <major>.<minor>.<patch> with no leading "v", as the proto requires, else "".
func releaseVersion(v string) string {
	s := "v" + v
	if semver.Canonical(s) != s || semver.Prerelease(s) != "" {
		return ""
	}
	return v
}

// errorCategory classifies a failed run by its error kind. A permission error comes first: an unreadable manifest
// is also wrapped as unreachable. The error's text is never sent: it can carry a typed name.
func errorCategory(err error) protos.SkillsErrorCategory {
	_, syntax := errors.AsType[*json.SyntaxError](err)
	_, typed := errors.AsType[*json.UnmarshalTypeError](err)
	_, pathErr := errors.AsType[*fs.PathError](err)
	switch {
	case errors.Is(err, libskills.ErrUnknownSkill):
		return protos.SkillsErrorCategorySkillNotFound
	case errors.Is(err, libskills.ErrUnknownFile):
		return protos.SkillsErrorCategoryFileNotFound
	case errors.Is(err, fs.ErrPermission):
		return protos.SkillsErrorCategoryPermissionDenied
	case errors.Is(err, libskills.ErrSourceUnreachable):
		return protos.SkillsErrorCategorySourceUnavailable
	case errors.Is(err, libskills.ErrUnsafeManifestPath), errors.Is(err, libskills.ErrManifestTooLarge), syntax, typed:
		return protos.SkillsErrorCategoryCatalogInvalid
	case pathErr:
		return protos.SkillsErrorCategoryFilesystem
	}
	return protos.SkillsErrorCategoryUncategorized
}
