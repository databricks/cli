package root

import (
	"fmt"
	"strings"

	"github.com/databricks/cli/libs/agent"
	"github.com/databricks/cli/libs/skills"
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
		defaultHelp(c, args)
		WriteSkillsHint(c)
	})
}

// WriteSkillsHint appends the skill hint to the help of c: the generic line
// for the root, or the footer for the skills of the closest mapped command
// path, so a command and its group show the same skills (see
// skills.CommandSkills). It reads only the local skills catalog, so help never
// makes a network call.
func WriteSkillsHint(c *cobra.Command) {
	ctx := c.Context()
	// The footer and the root line address coding agents, so they stay out of output for a caller that
	// DATABRICKS_NOT_AN_AGENT says is not one.
	if !skills.HintsEnabled(ctx) || agent.NotAnAgent(ctx) {
		return
	}
	w := c.OutOrStdout()
	if !c.HasParent() {
		fmt.Fprintf(w, "\n%s\n", rootSkillsHint)
		return
	}
	group := strings.TrimPrefix(c.CommandPath(), c.Root().CommandPath()+" ")
	skills.WriteGroupHint(ctx, w, group)
}
