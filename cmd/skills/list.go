package skills

import (
	"fmt"
	"io"
	"path/filepath"
	"sort"
	"strings"
	"time"

	"github.com/databricks/cli/cmd/root"
	"github.com/databricks/cli/libs/cmdio"
	"github.com/databricks/cli/libs/flags"
	libskills "github.com/databricks/cli/libs/skills"
	"github.com/spf13/cobra"
)

// textBudget is the most bytes the text output of `skills list` may have.
// Descriptions are cut to fit it, so an agent sees the whole catalog at once.
const textBudget = 4000

const (
	readHint         = "To read a skill, run: databricks skills read <name>"
	searchHint       = "Descriptions are left out to fit the output. To find a skill, run: databricks skills search <words>"
	experimentalHint = "Experimental skills are hidden. To list them, run: databricks skills list --experimental"
)

func newListCmd() *cobra.Command {
	var experimental bool
	cmd := &cobra.Command{
		Use:   "list",
		Short: "List the available skills",
		Args:  cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			src, err := libskills.Resolve(cmd.Context())
			if err != nil {
				return err
			}
			return runList(cmd, src, experimental)
		},
	}
	cmd.Flags().BoolVar(&experimental, "experimental", false, "Include experimental skills")
	return cmd
}

func runList(cmd *cobra.Command, src libskills.Source, experimental bool) error {
	catalog, err := src.Catalog(cmd.Context())
	if err != nil {
		return err
	}
	if catalog.Stale {
		cmdio.LogString(cmd.Context(), provenanceLine(catalog))
	}

	list := visibleSkills(catalog.Skills, experimental)
	if root.OutputType(cmd) == flags.OutputJSON {
		return cmdio.Render(cmd.Context(), newListJSON(catalog, list))
	}
	text := renderText(catalog.Rules, list)
	if len(list) == 0 && len(catalog.Skills) > 0 {
		// Every skill is experimental, so an agent would otherwise read "No skills found."
		text += experimentalHint + "\n"
	}
	_, err = io.WriteString(cmd.OutOrStdout(), text)
	return err
}

// visibleSkills returns the skills to list in the order the source serves them,
// which is sorted by name. Experimental skills are left out unless asked for.
func visibleSkills(all []libskills.Skill, experimental bool) []libskills.Skill {
	var list []libskills.Skill
	for _, s := range all {
		if s.Experimental && !experimental {
			continue
		}
		list = append(list, s)
	}
	return list
}

// provenanceLine says where a stale catalog came from. A bundled copy was never
// refreshed, so its line names no fetch time and claims no failed refresh.
func provenanceLine(catalog *libskills.Catalog) string {
	label := filepath.ToSlash(catalog.Label)
	if catalog.Label == libskills.BundledLabel {
		return fmt.Sprintf("Skills come from %s (release %s). The skills may be out of date.", label, catalog.Version)
	}
	if catalog.FetchedAt.IsZero() {
		return fmt.Sprintf("Skills come from %s (release %s). The source could not be refreshed, so the skills may be out of date.",
			label, catalog.Version)
	}
	return fmt.Sprintf("Skills come from %s (release %s, fetched %s). The source could not be refreshed, so the skills may be out of date.",
		label, catalog.Version, catalog.FetchedAt.Format(time.RFC3339))
}

// renderText returns the text output of `skills list`: the catalog rules, then
// one line per skill, then a line on how to read a skill. A skill that needs a
// newer CLI keeps its line and gets a note after it. When the whole output is
// over textBudget, descriptions are cut at a word boundary to the widest width
// that fits. When even the names do not fit, only the names are printed.
func renderText(rules string, list []libskills.Skill) string {
	if len(list) == 0 {
		return withRules(rules) + "No skills found.\n"
	}
	// Every width lays the list out again, so each description is joined into
	// one line once, here.
	list = oneLineSkills(list)
	notes := make([]string, len(list))
	for i, s := range list {
		notes[i] = newerCLINote(s)
	}
	// A description only makes its line longer, and the search hint is the one
	// line a wider width can leave out. So when the names do not fit even with
	// the hint, no width does, and the names-only text is the answer.
	names := layoutText(rules, list, notes, 0)
	if len(names)-len(searchHint)-1 > textBudget {
		return names
	}
	maxLen := 0
	for _, s := range list {
		maxLen = max(maxLen, len(s.Description))
	}
	// No width above maxLen cuts a description, so the widest width to try is
	// the smaller of maxLen and the budget.
	top := min(maxLen, textBudget)
	fits := func(w int) bool { return len(layoutText(rules, list, notes, w)) <= textBudget }
	// The length is not monotonic in width: once no description is left out, the
	// search hint goes away, so a wider width can be shorter. Below the first
	// width at which no description is left out the hint is always there, and from
	// that width on it never is, so the length only grows within each part. The
	// widest fitting width is searched in the upper part first, then the lower.
	complete := 1 + sort.Search(top, func(i int) bool { return !dropsAny(list, i+1) })
	if w := widestFitIn(complete, top, fits); w > 0 {
		return layoutText(rules, list, notes, w)
	}
	if w := widestFitIn(1, complete-1, fits); w > 0 {
		return layoutText(rules, list, notes, w)
	}
	return names
}

// widestFitIn returns the widest width in [lo, hi] that fits, or 0 when lo does
// not fit. Within [lo, hi] fits must hold up to some width and fail above it.
func widestFitIn(lo, hi int, fits func(int) bool) int {
	if hi < lo || !fits(lo) {
		return 0
	}
	first := sort.Search(hi-lo+1, func(i int) bool { return !fits(lo + i) })
	return lo + first - 1
}

// dropsAny reports whether layoutText at width leaves some description out.
// It goes false once no description is left out, and stays false above it. It
// must match the dropped rule in layoutText.
func dropsAny(list []libskills.Skill, width int) bool {
	for _, s := range list {
		if desc := s.Description; desc != "" && cutWords(desc, width) == "" {
			return true
		}
	}
	return false
}

// layoutText lays out the text output with descriptions cut to width. A width
// of 0 leaves every description out. A skill is listed by its name, followed
// by its newer-CLI note if it has one, when its description is left out or has
// no word boundary within width, so one long description does not drop the
// others. Descriptions must be one line.
// The search hint must stay the only line a wider width can leave out: the
// width search in renderText relies on it, together with dropsAny.
func layoutText(rules string, list []libskills.Skill, notes []string, width int) string {
	var b strings.Builder
	b.WriteString(withRules(rules))
	dropped := false
	for i, s := range list {
		desc := s.Description
		cut := ""
		if width > 0 {
			cut = cutWords(desc, width)
		}
		note := notes[i]
		switch {
		case cut == "" && note == "":
			b.WriteString(s.Name + "\n")
		case cut == "":
			// Keep the colon so the name is the text before it.
			b.WriteString(s.Name + ": " + note + "\n")
		case note == "":
			fmt.Fprintf(&b, "%s: %s\n", s.Name, cut)
		default:
			fmt.Fprintf(&b, "%s: %s %s\n", s.Name, cut, note)
		}
		dropped = dropped || (cut == "" && desc != "")
	}
	if dropped {
		b.WriteString(searchHint + "\n")
	}
	b.WriteString(readHint + "\n")
	return b.String()
}

// newerCLINote returns the note that marks a skill which needs a newer CLI than
// the running one, or "" when this CLI is new enough. The skill stays listed,
// as `skills read` still serves it with a warning.
func newerCLINote(s libskills.Skill) string {
	if !needsNewerCLI(s) {
		return ""
	}
	return fmt.Sprintf("(needs CLI %s or newer)", s.MinCLIVer)
}

// oneLineSkills returns list with each description joined into one line.
func oneLineSkills(list []libskills.Skill) []libskills.Skill {
	out := make([]libskills.Skill, len(list))
	for i, s := range list {
		s.Description = oneLine(s.Description)
		out[i] = s
	}
	return out
}

// oneLine joins the words of s with single spaces, so a description takes
// exactly one line of output.
func oneLine(s string) string {
	return strings.Join(strings.Fields(s), " ")
}

func withRules(rules string) string {
	rules = strings.TrimSpace(rules)
	if rules == "" {
		return ""
	}
	return rules + "\n\n"
}

// cutWords returns desc unchanged when it fits in width. Otherwise it cuts desc
// at the last word boundary that leaves room for "..." within width. It returns
// "" when there is no such boundary.
func cutWords(desc string, width int) string {
	if len(desc) <= width {
		return desc
	}
	for i := min(width-3, len(desc)-1); i > 0; i-- {
		if desc[i] == ' ' {
			return desc[:i] + "..."
		}
	}
	return ""
}

type listJSON struct {
	Source         string          `json:"source"`
	ReleaseVersion string          `json:"release_version"`
	Skills         []listJSONSkill `json:"skills"`
}

type listJSONSkill struct {
	Name          string   `json:"name"`
	Description   string   `json:"description"`
	Version       string   `json:"version"`
	MinCLIVersion string   `json:"min_cli_version,omitempty"`
	Files         []string `json:"files"`
	Commands      []string `json:"commands"`
}

// nonNilList keeps an absent list as [] in JSON rather than null.
func nonNilList(list []string) []string {
	if list == nil {
		return make([]string, 0)
	}
	return list
}

func newListJSON(catalog *libskills.Catalog, list []libskills.Skill) listJSON {
	out := listJSON{
		Source:         filepath.ToSlash(catalog.Label),
		ReleaseVersion: catalog.Version,
		Skills:         make([]listJSONSkill, 0, len(list)),
	}
	for _, s := range list {
		out.Skills = append(out.Skills, listJSONSkill{
			Name:          s.Name,
			Description:   s.Description,
			Version:       s.Version,
			MinCLIVersion: s.MinCLIVer,
			Files:         nonNilList(s.Files),
			Commands:      nonNilList(s.Commands),
		})
	}
	return out
}
