package root

import (
	"context"
	"fmt"
	"io"
	"strings"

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
// call both steps itself, as air does: WriteSkillsHintToStderr before it writes
// any help, and WriteSkillsHint after. With hints off, the output is the
// default help.
func setHelpFunc(root *cobra.Command) {
	defaultHelp := root.HelpFunc()
	root.SetHelpFunc(func(c *cobra.Command, args []string) {
		WriteSkillsHintToStderr(c)
		defaultHelp(c, args)
		WriteSkillsHint(c)
	})
}

// WriteSkillsHint appends the skill hint to the help of c: the generic line
// for the root, or the footer for the skills of the closest mapped command
// path, so a command and its group show the same skills (see
// skills.CommandSkills). A coding agent gets a fallback line when no skill maps
// the path. It reads only the local skills catalog, so help never makes a
// network call.
func WriteSkillsHint(c *cobra.Command) {
	if !skillsHintEnabled(c) {
		return
	}
	writeSkillsHintTo(c.Context(), c, c.OutOrStdout())
}

// WriteSkillsHintToStderr writes the skill hint of c to stderr for a coding
// agent (see skillsHintOnStderr). It runs before the help, so a reader that
// closes stdout early, such as `--help | head`, cannot end the CLI before the
// copy prints.
func WriteSkillsHintToStderr(c *cobra.Command) {
	if !skillsHintOnStderr(c) {
		return
	}
	writeSkillsHintTo(c.Context(), c, c.ErrOrStderr())
}

// skillsHintEnabled reports whether the help of c has a skill hint. The footer
// and the root line address coding agents, so they stay out of output for a
// caller that DATABRICKS_NOT_AN_AGENT says is not one.
func skillsHintEnabled(c *cobra.Command) bool {
	ctx := c.Context()
	return skills.HintsEnabled(ctx) && !agent.NotAnAgent(ctx)
}

// writeSkillsHintTo writes the skill hint for the help of c to w.
func writeSkillsHintTo(ctx context.Context, c *cobra.Command, w io.Writer) {
	if !c.HasParent() {
		fmt.Fprintf(w, "\n%s\n", rootSkillsHint)
		return
	}
	group := skills.GroupPath(c.CommandPath(), c.Root().CommandPath())
	if isCodingAgent() && !isSkillsGroup(group) {
		skills.WriteAgentHelpHint(ctx, w, group)
		return
	}
	skills.WriteGroupHint(ctx, w, group)
}

// skillsGroupPath is the `databricks skills` command group. Its help already
// names the skills, so the agent fallback, which points at `skills list`, skips
// it.
const skillsGroupPath = "skills"

// isSkillsGroup reports whether group is the skills group or one of its
// subcommands.
func isSkillsGroup(group string) bool {
	return group == skillsGroupPath || strings.HasPrefix(group, skillsGroupPath+" ")
}

// skillsHintOnStderr reports whether the help of c writes its skill hint to
// stderr too: skill hints on and the caller a coding agent. Agents often
// filter help through `| head` or `| grep`, which drops the stdout footer
// but not a stderr line. A person's help output stays as it is.
func skillsHintOnStderr(c *cobra.Command) bool {
	return skillsHintEnabled(c) && isCodingAgent()
}

// isCodingAgent reports whether the caller is a coding agent, as the user agent
// names it. The help hints use this gate for both streams.
func isCodingAgent() bool {
	return useragent.AgentProvider() != ""
}
