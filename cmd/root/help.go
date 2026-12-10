package root

import (
	"context"
	"fmt"
	"io"
	"os/signal"
	"syscall"

	"github.com/databricks/cli/libs/agent"
	"github.com/databricks/cli/libs/skills"
	"github.com/databricks/databricks-sdk-go/useragent"
	"github.com/spf13/cobra"
)

// rootSkillsHint is the line the root help ends with when skill hints are on.
const rootSkillsHint = "Coding agents: run `databricks skills list` to find skills for the commands you use."

// setHelpFunc wraps the default help of root. Every command without a help
// func of its own inherits it, so this is where command groups get skill
// hints. A command that sets its own help func bypasses this wrapper and must
// call WriteSkillsHint itself, as air does. With hints off, the output is the
// default help.
func setHelpFunc(root *cobra.Command) {
	defaultHelp := root.HelpFunc()
	root.SetHelpFunc(func(c *cobra.Command, args []string) {
		// `--help | head` closes stdout early, and a write to the closed pipe
		// would end the CLI before the stderr copy of the hint prints. With
		// SIGPIPE ignored, that write fails instead and the copy still prints.
		if skillsHintOnStderr(c) {
			signal.Ignore(syscall.SIGPIPE)
		}
		defaultHelp(c, args)
		WriteSkillsHint(c)
	})
}

// WriteSkillsHint appends the skill hint to the help of c: the generic line
// for the root, or the footer for the skills of the closest mapped command
// path, so a command and its group show the same skills (see
// skills.CommandSkills). For a coding agent it also writes the hint to stderr
// (see skillsHintOnStderr). It reads only the local skills catalog, so help
// never makes a network call.
func WriteSkillsHint(c *cobra.Command) {
	ctx := c.Context()
	// The footer and the root line address coding agents, so they stay out of output for a caller that
	// DATABRICKS_NOT_AN_AGENT says is not one.
	if !skills.HintsEnabled(ctx) || agent.NotAnAgent(ctx) {
		return
	}
	writeSkillsHintTo(ctx, c, c.OutOrStdout())
	if skillsHintOnStderr(c) {
		writeSkillsHintTo(ctx, c, c.ErrOrStderr())
	}
}

// writeSkillsHintTo writes the skill hint for the help of c to w.
func writeSkillsHintTo(ctx context.Context, c *cobra.Command, w io.Writer) {
	if !c.HasParent() {
		fmt.Fprintf(w, "\n%s\n", rootSkillsHint)
		return
	}
	group := skills.GroupPath(c.CommandPath(), c.Root().CommandPath())
	skills.WriteGroupHint(ctx, w, group)
}

// skillsHintOnStderr reports whether the help of c writes its skill hint to
// stderr too: skill hints on and the caller a coding agent. Agents often
// filter help through `| head` or `| grep`, which drops the stdout footer
// but not a stderr line. A person's help output stays as it is.
func skillsHintOnStderr(c *cobra.Command) bool {
	ctx := c.Context()
	return skills.HintsEnabled(ctx) && !agent.NotAnAgent(ctx) && useragent.AgentProvider() != ""
}
