package root

import (
	"bytes"
	"context"
	"fmt"
	"io"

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
// make the same calls itself, as air does: NewSkillsHelpHint first, WriteStderr
// before it writes any help, and WriteFooter after it. With hints off, the
// output is the default help.
func setHelpFunc(root *cobra.Command) {
	defaultHelp := root.HelpFunc()
	root.SetHelpFunc(func(c *cobra.Command, args []string) {
		hint := NewSkillsHelpHint(c)
		hint.WriteStderr(c)
		defaultHelp(c, args)
		hint.WriteFooter(c)
	})
}

// SkillsHelpHint is the skill hint of one help page. NewSkillsHelpHint renders
// it before the help, so the catalog is read once for both streams.
type SkillsHelpHint struct {
	// stderr is written before the help. It is empty unless the caller is a
	// coding agent.
	stderr string

	// footer is written after the help.
	footer string
}

// NewSkillsHelpHint renders the skill hint of the help of c. A coding agent gets
// the MUST line when the smart hint applies (see agents.SkillsHelp). Otherwise
// the hint is the footer for the skills of the closest mapped command path, so a
// command and its group show the same skills (see skills.CommandSkills), or the
// fallback line for a coding agent when no skill maps the path. It reads only the
// local skills catalog, so help never makes a network call. With hints off, the
// zero value writes nothing.
func NewSkillsHelpHint(c *cobra.Command) SkillsHelpHint {
	if !skillsHintEnabled(c) {
		return SkillsHelpHint{}
	}
	if smartHelpApplies(c) {
		if footer, stderr, ok := skillsHelp(c); ok {
			return SkillsHelpHint{stderr: "\n" + stderr + "\n", footer: "\n" + footer + "\n"}
		}
	}
	var buf bytes.Buffer
	writeSkillsHintTo(c.Context(), c, &buf)
	hint := SkillsHelpHint{footer: buf.String()}
	if skillsHintOnStderr(c) {
		hint.stderr = hint.footer
	}
	return hint
}

// WriteStderr writes the stderr copy of the hint. It runs before the help, so a
// reader that closes stdout early, such as `--help | head`, cannot end the CLI
// before the copy prints.
func (h SkillsHelpHint) WriteStderr(c *cobra.Command) {
	if h.stderr != "" {
		fmt.Fprint(c.ErrOrStderr(), h.stderr)
	}
}

// WriteFooter writes the footer of the hint to stdout, after the help.
func (h SkillsHelpHint) WriteFooter(c *cobra.Command) {
	if h.footer != "" {
		fmt.Fprint(c.OutOrStdout(), h.footer)
	}
}

// smartHelpApplies reports whether the help of c gets the smart hint of a coding
// agent. Like the fallback line, it stays off the skills commands and the
// commands the first-use hint keeps quiet.
func smartHelpApplies(c *cobra.Command) bool {
	group := skills.GroupPath(c.CommandPath(), c.Root().CommandPath())
	return isCodingAgent() && !skills.InSkillsGroup(group) && !helpFallbackExempt(c)
}

// skillsHintEnabled reports whether the help of c has a skill hint. The footer
// and the root line address coding agents, so they stay out of output for a
// caller that DATABRICKS_NOT_AN_AGENT says is not one.
func skillsHintEnabled(c *cobra.Command) bool {
	ctx := c.Context()
	return skills.HintsEnabled(ctx) && !agent.NotAnAgent(ctx)
}

// writeSkillsHintTo writes the skill hint for the help of c to w. A coding agent
// gets the fallback line for a command no skill maps, except the commands the
// first-use hint keeps quiet and the skills group: they already use the skills
// commands, so `skills list` would only repeat what they do.
func writeSkillsHintTo(ctx context.Context, c *cobra.Command, w io.Writer) {
	if !c.HasParent() {
		fmt.Fprintf(w, "\n%s\n", rootSkillsHint)
		return
	}
	group := skills.GroupPath(c.CommandPath(), c.Root().CommandPath())
	if isCodingAgent() && !skills.InSkillsGroup(group) && !helpFallbackExempt(c) {
		skills.WriteAgentHelpHint(ctx, w, group)
		return
	}
	skills.WriteGroupHint(ctx, w, group)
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
