package skills

import (
	"bytes"
	"context"
	"fmt"
	"math/rand/v2"
	"os"
	"strings"
	"testing"
	"testing/fstest"
	"time"

	"github.com/databricks/cli/internal/build"
	"github.com/databricks/cli/libs/cmdio"
	"github.com/databricks/cli/libs/env"
	"github.com/databricks/cli/libs/flags"
	libskills "github.com/databricks/cli/libs/skills"
	"github.com/spf13/cobra"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

type listFakeSource struct {
	catalog *libskills.Catalog
}

func (f listFakeSource) Catalog(context.Context) (*libskills.Catalog, error) {
	return f.catalog, nil
}

func (f listFakeSource) ReadFile(context.Context, string, string) ([]byte, error) {
	return nil, libskills.ErrUnknownFile
}

// listTestCmd returns a command with the root's output flag. The same stdout
// buffer receives cmdio's rendered output and what the command writes itself,
// so a test sees both.
func listTestCmd(t *testing.T, output flags.Output) (*cobra.Command, *bytes.Buffer, *bytes.Buffer) {
	t.Helper()
	var stdout, stderr bytes.Buffer
	ctx := cmdio.InContext(t.Context(), cmdio.NewIO(t.Context(), output, nil, &stdout, &stderr, "", ""))
	cmd := &cobra.Command{}
	cmd.SetContext(ctx)
	out := output
	cmd.Flags().Var(&out, "output", "")
	cmd.SetOut(&stdout)
	return cmd, &stdout, &stderr
}

// longSkills returns n skills whose descriptions are far longer than the budget
// allows for each one.
func longSkills(n int) []libskills.Skill {
	var list []libskills.Skill
	for i := range n {
		desc := strings.TrimSpace(strings.Repeat(fmt.Sprintf("word%d describes the skill in detail. ", i), 12))
		list = append(list, libskills.Skill{Name: fmt.Sprintf("skill-%02d", i), Description: desc})
	}
	return list
}

func TestRenderTextFortySkillsFitsBudget(t *testing.T) {
	list := visibleSkills(longSkills(40), false)
	require.Len(t, list, 40)

	out := renderText("Pick the skill whose description matches the task.", list)

	assert.LessOrEqual(t, len(out), textBudget)
	for _, s := range list {
		assert.Contains(t, out, s.Name+": "+strings.Fields(s.Description)[0])
	}
	assert.True(t, strings.HasPrefix(out, "Pick the skill whose description matches the task.\n\n"))
	assert.True(t, strings.HasSuffix(out, readHint+"\n"))
	assert.NotContains(t, out, "databricks skills search")
}

func TestRenderTextKeepsFullDescriptionsWhenTheyFit(t *testing.T) {
	list := []libskills.Skill{
		{Name: "alpha", Description: "Alpha does one thing well."},
		{Name: "beta", Description: "Beta does another."},
	}
	out := renderText("", list)
	assert.Equal(t, "alpha: Alpha does one thing well.\nbeta: Beta does another.\n"+readHint+"\n", out)
}

func TestRenderTextKeepsOneLinePerSkill(t *testing.T) {
	list := []libskills.Skill{{Name: "alpha", Description: "Line one.\nLine two.\tTabbed  text."}}
	assert.Equal(t, "alpha: Line one. Line two. Tabbed text.\n"+readHint+"\n", renderText("", list))
}

func TestRenderTextNamesOnlyWhenNamesExceedBudget(t *testing.T) {
	var list []libskills.Skill
	for i := range 400 {
		list = append(list, libskills.Skill{
			Name:        fmt.Sprintf("a-rather-long-skill-name-%03d", i),
			Description: "Short.",
		})
	}
	out := renderText("", visibleSkills(list, false))

	assert.Contains(t, out, "a-rather-long-skill-name-000\n")
	assert.Contains(t, out, "a-rather-long-skill-name-399\n")
	assert.NotContains(t, out, "Short.")
	assert.Contains(t, out, "databricks skills search <words>")
	assert.Contains(t, out, readHint)
}

func TestRenderTextNeverCutsDescriptionToNothing(t *testing.T) {
	var list []libskills.Skill
	for i := range 130 {
		list = append(list, libskills.Skill{
			Name:        fmt.Sprintf("skill-%014d", i),
			Description: "Deploys the workspace resources, then reports every step taken and any error found.",
		})
	}
	out := renderText("", list)

	assert.LessOrEqual(t, len(out), textBudget)
	assert.NotContains(t, out, ": ...\n")
	for _, s := range list {
		assert.Contains(t, out, s.Name+"\n")
	}
	assert.Contains(t, out, "databricks skills search <words>")
}

func TestRenderTextOneUnbreakableDescriptionDropsOnlyItself(t *testing.T) {
	list := visibleSkills(longSkills(40), false)
	list = append(list, libskills.Skill{Name: "blob", Description: strings.Repeat("x", 300)})

	out := renderText("", list)

	assert.LessOrEqual(t, len(out), textBudget)
	assert.Contains(t, out, "\nblob\n")
	assert.Contains(t, out, "skill-39: word39 ")
	assert.Contains(t, out, "databricks skills search <words>")
}

// The search hint goes away once the last dropped description gets its first
// word. Widths 35 to 37 are over the budget here, 39 is the widest that fits, and
// a binary search settles on 34, which fits only with the hint.
func TestRenderTextKeepsWidestFittingWidth(t *testing.T) {
	var list []libskills.Skill
	for i := range 84 {
		list = append(list, libskills.Skill{
			Name:        fmt.Sprintf("skill-%02d", i),
			Description: "Deploys the workspace resources, then reports every step taken and any error found.",
		})
	}
	list = append(list, libskills.Skill{
		Name:        "odd",
		Description: strings.Repeat("x", 35) + " more.",
	})

	out := renderText("", list)

	assert.LessOrEqual(t, len(out), textBudget)
	assert.Contains(t, out, "odd: "+strings.Repeat("x", 35)+"...\n")
	assert.NotContains(t, out, "databricks skills search")
}

// renderTextScan is a brute-force reference for the width search: it tries
// every width from the widest down and keeps the first that fits. It shares
// oneLineSkills and layoutText with renderText, so it checks the search only.
func renderTextScan(rules string, list []libskills.Skill) string {
	if len(list) == 0 {
		return withRules(rules) + "No skills found.\n"
	}
	list = oneLineSkills(list)
	notes := make([]string, len(list))
	for i, s := range list {
		notes[i] = newerCLINote(s)
	}
	names := layoutText(rules, list, notes, 0)
	if len(names)-len(searchHint)-1 > textBudget {
		return names
	}
	maxLen := 0
	for _, s := range list {
		maxLen = max(maxLen, len(s.Description))
	}
	for w := min(maxLen, textBudget); w > 0; w-- {
		if out := layoutText(rules, list, notes, w); len(out) <= textBudget {
			return out
		}
	}
	return names
}

// randomCatalog returns a catalog whose sizes, names, descriptions and rules
// vary with the random source, so the width search meets every case.
func randomCatalog(r *rand.Rand) (string, []libskills.Skill) {
	words := []string{"a", "deploy", "the", "workspace", "x", "notebook-run", "describes", "it.", "averyveryverylongwordthatkeepsgoing", "  "}
	var rules string
	if r.IntN(2) == 0 {
		rules = strings.Repeat("Pick the skill whose description matches. ", 1+r.IntN(3))
	}
	// Some catalogs have names long enough that the names alone exceed the budget.
	nameLen := 70
	if r.IntN(6) == 0 {
		nameLen = 200
	}
	var list []libskills.Skill
	for i := range r.IntN(60) {
		var desc []string
		for range r.IntN(40) {
			desc = append(desc, words[r.IntN(len(words))])
		}
		sep := " "
		if r.IntN(10) == 0 {
			sep = "\n"
		}
		text := strings.Join(desc, sep)
		if r.IntN(8) == 0 {
			// An unbreakable description has no word boundary to cut at.
			text = strings.Repeat("x", r.IntN(300))
		}
		list = append(list, libskills.Skill{
			Name:        fmt.Sprintf("skill-%d-%s", i, strings.Repeat("n", r.IntN(nameLen))),
			Description: text,
		})
	}
	return rules, list
}

func TestRenderTextMatchesWidthScan(t *testing.T) {
	for seed := range uint64(300) {
		r := rand.New(rand.NewPCG(seed, 1))
		rules, list := randomCatalog(r)
		want := renderTextScan(rules, list)
		got := renderText(rules, list)
		if !assert.Equal(t, want, got, "seed %d", seed) {
			return
		}
	}
}

// fourHundredLongSkills returns 400 skills whose descriptions are each far
// longer than the text budget.
func fourHundredLongSkills() []libskills.Skill {
	var list []libskills.Skill
	for i := range 400 {
		desc := strings.Repeat(fmt.Sprintf("word%d describes the skill in detail. ", i), 40)
		list = append(list, libskills.Skill{Name: fmt.Sprintf("s%03d", i), Description: desc})
	}
	return list
}

func TestRenderTextFourHundredLongDescriptionsFitsBudget(t *testing.T) {
	out := renderText("Pick the skill whose description matches the task.", fourHundredLongSkills())
	assert.LessOrEqual(t, len(out), textBudget)
	assert.Contains(t, out, "s399")
	// Names alone would also fit, so check that descriptions are kept.
	assert.Contains(t, out, "s000: word0")
}

// BenchmarkRenderTextFourHundredLongDescriptions measures the width search on
// a 400-skill catalog with long descriptions. The time per op is the figure to
// watch; the full width scan takes seconds on the same catalog.
func BenchmarkRenderTextFourHundredLongDescriptions(b *testing.B) {
	list := fourHundredLongSkills()
	const rules = "Pick the skill whose description matches the task."
	b.ReportAllocs()
	for b.Loop() {
		renderText(rules, list)
	}
}

func TestRenderTextNoSearchHintWithoutDescriptions(t *testing.T) {
	list := []libskills.Skill{{Name: "alpha"}, {Name: "beta"}}
	assert.Equal(t, "alpha\nbeta\n"+readHint+"\n", renderText("", list))
}

func TestRenderTextMarksSkillThatNeedsNewerCLI(t *testing.T) {
	list := []libskills.Skill{
		{Name: "alpha", Description: "Alpha does one thing well."},
		{Name: "future", Description: "Needs a newer CLI.", MinCLIVer: "99.0.0"},
	}
	assert.Equal(t, "alpha: Alpha does one thing well.\nfuture: Needs a newer CLI. (needs CLI 99.0.0 or newer)\n"+readHint+"\n",
		renderText("", list))
}

func TestRenderTextMarksNamesOnlyLineThatNeedsNewerCLI(t *testing.T) {
	list := []libskills.Skill{{Name: "alpha"}, {Name: "future", MinCLIVer: "99.0.0"}}
	assert.Equal(t, "alpha\nfuture: (needs CLI 99.0.0 or newer)\n"+readHint+"\n", renderText("", list))
}

func TestRenderTextNoMarkWhenCLIIsNewEnough(t *testing.T) {
	list := []libskills.Skill{{Name: "current", Description: "Current.", MinCLIVer: build.GetInfo().Version}}
	assert.Equal(t, "current: Current.\n"+readHint+"\n", renderText("", list))
}

func TestRenderTextNoSkills(t *testing.T) {
	assert.Equal(t, "No skills found.\n", renderText("", nil))
}

func TestCutWords(t *testing.T) {
	tests := []struct {
		desc  string
		width int
		want  string
	}{
		{"short text", 20, "short text"},
		{"Hello world again", 12, "Hello..."},
		{"Hello world again", 11, "Hello..."},
		{"Hello world again", 9, "Hello..."},
		{"Hello world again", 8, "Hello..."},
		{"Hello world again", 7, ""},
		{"Unbreakable", 6, ""},
	}
	for _, tt := range tests {
		assert.Equal(t, tt.want, cutWords(tt.desc, tt.width), "cutWords(%q, %d)", tt.desc, tt.width)
	}
}

func TestVisibleSkillsHidesExperimentalKeepsOrder(t *testing.T) {
	all := []libskills.Skill{
		{Name: "alpha"},
		{Name: "preview", Experimental: true},
		{Name: "zeta"},
	}

	stable := visibleSkills(all, false)
	assert.Equal(t, []string{"alpha", "zeta"}, names(stable))

	withExperimental := visibleSkills(all, true)
	assert.Equal(t, []string{"alpha", "preview", "zeta"}, names(withExperimental))
}

func TestRunListHintsAtExperimentalWhenAllHidden(t *testing.T) {
	catalog := &libskills.Catalog{Skills: []libskills.Skill{{Name: "preview", Experimental: true}}}

	cmd, stdout, _ := listTestCmd(t, flags.OutputText)
	require.NoError(t, runList(cmd, listFakeSource{catalog}, false))
	assert.Equal(t, "No skills found.\n"+experimentalHint+"\n", stdout.String())
}

func TestRunListStaleCatalogPrintsProvenanceOnStderr(t *testing.T) {
	catalog := &libskills.Catalog{
		Label:     "cached",
		Version:   "1.2.3",
		FetchedAt: time.Date(2026, 11, 1, 0, 0, 0, 0, time.UTC),
		Stale:     true,
		Skills:    []libskills.Skill{{Name: "alpha", Description: "First."}},
	}

	cmd, stdout, stderr := listTestCmd(t, flags.OutputText)
	require.NoError(t, runList(cmd, listFakeSource{catalog}, false))
	assert.Contains(t, stderr.String(), "Skills come from cached (release 1.2.3, fetched ")
	assert.NotContains(t, stdout.String(), "Skills come from")
}

// The bundled copy was never refreshed, so its line must not say a refresh failed.
func TestProvenanceLineForBundledCopyClaimsNoRefresh(t *testing.T) {
	catalog := &libskills.Catalog{Label: libskills.BundledLabel, Version: "1.2.3", Stale: true}
	assert.Equal(t, "Skills come from bundled copy (release 1.2.3). The skills may be out of date.",
		libskills.ProvenanceLine(catalog, time.Now()))
}

// A catalog with an unknown fetch time must not print the zero time.
func TestProvenanceLineOmitsUnknownFetchTime(t *testing.T) {
	catalog := &libskills.Catalog{Label: "other", Version: "1.2.3", Stale: true}
	assert.NotContains(t, libskills.ProvenanceLine(catalog, time.Now()), "fetched")
}

func names(list []libskills.Skill) []string {
	var out []string
	for _, s := range list {
		out = append(out, s.Name)
	}
	return out
}

// With no skills folder set, `skills list` serves the bundled copy and says so,
// without a fetch time.
func TestListServesBundledCopyWithoutFetchTime(t *testing.T) {
	t.Cleanup(libskills.SetBundledFSForTest(os.DirFS("../../libs/skills/testdata/release")))
	cmd, stdout, stderr := listTestCmd(t, flags.OutputText)
	cmd.SetContext(offlineContext(cmd.Context()))

	require.NoError(t, newListCmd().RunE(cmd, nil))

	assert.Contains(t, stderr.String(), "Skills come from bundled copy (release 1.2.0). ")
	assert.NotContains(t, stderr.String(), "fetched")
	assert.NotEmpty(t, stdout.String())
}

// offlineContext points the live source at a port nobody listens on and
// unsets the skills folder, so a command falls back to the bundled copy
// without a network call.
func offlineContext(ctx context.Context) context.Context {
	ctx = env.Set(ctx, "DATABRICKS_SKILLS_DIR", "")
	// The embedded compatibility data keeps the release lookup off the network.
	ctx = env.Set(ctx, "DATABRICKS_FORCE_EMBEDDED_COMPAT", "true")
	return env.Set(ctx, "DATABRICKS_SKILLS_BASE_URL", "http://127.0.0.1:1")
}

// With an unreachable release, no cache and an empty bundled copy, `skills list`
// fails with the cause and leaves the internals out.
func TestListWithoutAnySourceFails(t *testing.T) {
	t.Cleanup(libskills.SetBundledFSForTest(fstest.MapFS{}))
	cmd, _, _ := listTestCmd(t, flags.OutputText)
	cmd.SetContext(offlineContext(cmd.Context()))

	err := newListCmd().RunE(cmd, nil)
	require.Error(t, err)
	assert.Contains(t, err.Error(), "cannot get the skills")
	assert.ErrorIs(t, err, libskills.ErrSourceUnreachable)
	assert.NotContains(t, err.Error(), "bundled source")
}
