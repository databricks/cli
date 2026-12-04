package skills

import (
	"testing"
	"time"

	"github.com/databricks/cli/libs/flags"
	"github.com/databricks/cli/libs/skills"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func skillNames(list []skills.Skill) []string {
	out := make([]string, 0, len(list))
	for _, s := range list {
		out = append(out, s.Name)
	}
	return out
}

var searchCatalog = []skills.Skill{
	{Name: "jobs-helper", Description: "Run and monitor jobs.", Commands: []string{"jobs"}},
	{Name: "pipeline-guide", Description: "Build and debug data flows.", Commands: []string{"pipelines"}},
	{Name: "warehouse-sql", Description: "Query SQL endpoints.", Commands: []string{"warehouses", "sql"}},
	// Its command group appears in neither the name nor the description, so only
	// a match on Commands finds it.
	{Name: "cluster-ops", Description: "Manage compute.", Commands: []string{"clusters"}},
}

func TestMatchSkills(t *testing.T) {
	tests := []struct {
		name  string
		words []string
		want  []string
	}{
		{name: "one word matches the name", words: []string{"guide"}, want: []string{"pipeline-guide"}},
		{name: "one word matches the description", words: []string{"monitor"}, want: []string{"jobs-helper"}},
		{name: "one word matches a command group", words: []string{"warehouses"}, want: []string{"warehouse-sql"}},
		{name: "several words match several skills", words: []string{"jobs", "sql"}, want: []string{"jobs-helper", "warehouse-sql"}},
		{name: "case is ignored", words: []string{"JOBS", "Pipelines"}, want: []string{"jobs-helper", "pipeline-guide"}},
		{name: "a part of a command group matches", words: []string{"lines"}, want: []string{"pipeline-guide"}},
		{name: "a command group matches when the name and description do not", words: []string{"clusters"}, want: []string{"cluster-ops"}},
		{name: "no match", words: []string{"nothing-here"}, want: []string{}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			assert.Equal(t, tt.want, skillNames(matchSkills(searchCatalog, tt.words)))
		})
	}
}

func TestMatchSkillsOrdersByMatchedWordsThenName(t *testing.T) {
	catalog := []skills.Skill{
		{Name: "c-skill", Description: "two"},
		{Name: "b-skill", Description: "one"},
		{Name: "a-skill", Description: "one two"},
		{Name: "d-skill", Description: "three"},
	}
	got := skillNames(matchSkills(catalog, []string{"one", "two"}))
	assert.Equal(t, []string{"a-skill", "b-skill", "c-skill"}, got)
}

func TestMatchSkillsScoresAWordByItsBestField(t *testing.T) {
	catalog := []skills.Skill{
		{Name: "pipeline-guide", Description: "pipeline tips", Commands: []string{"pipelines"}},
		{Name: "other", Description: "pipeline"},
	}
	// "pipeline" appears in the name, the description and the command group of
	// pipeline-guide, but its fields do not add up: the best one counts. The name
	// match outranks other's description match, and other still matches.
	got := skillNames(matchSkills(catalog, []string{"pipeline"}))
	assert.Equal(t, []string{"pipeline-guide", "other"}, got)
}

func TestMatchSkillsCountsARepeatedWordOnce(t *testing.T) {
	catalog := []skills.Skill{
		{Name: "a-skill", Description: "two"},
		{Name: "b-skill", Description: "one"},
	}
	// "one" repeated (in another case too) is one word, so b-skill has one hit,
	// the same as a-skill, and the name decides.
	got := skillNames(matchSkills(catalog, []string{"one", " ONE ", "two"}))
	assert.Equal(t, []string{"a-skill", "b-skill"}, got)
}

func TestVisibleSkillsHidesExperimentalUnlessAsked(t *testing.T) {
	catalog := []skills.Skill{
		{Name: "stable"},
		{Name: "beta", Experimental: true},
	}
	assert.Equal(t, []string{"stable"}, skillNames(searchableSkills(catalog, false)))
	assert.Equal(t, []string{"stable", "beta"}, skillNames(searchableSkills(catalog, true)))
	assert.Empty(t, skillNames(matchSkills(searchableSkills(catalog, false), []string{"beta"})))
}

func TestCheckWordsRejectsBlankWord(t *testing.T) {
	assert.NoError(t, checkWords([]string{"jobs", "sql"}))
	assert.Error(t, checkWords([]string{"jobs", ""}))
	assert.Error(t, checkWords([]string{"  \t"}))
	assert.Error(t, checkWords([]string{"jobs", "--"}))
	assert.NoError(t, checkWords([]string{"c++"}))
}

func TestMatchSkillsTrimsWords(t *testing.T) {
	got := skillNames(matchSkills(searchCatalog, []string{" jobs "}))
	assert.Equal(t, []string{"jobs-helper"}, got)
}

const searchStdout = "jobs-helper: Run and monitor jobs.\nTo read a skill, run: databricks skills read <name>\n"

func TestRunSearchStaleCatalogPrintsProvenanceOnStderr(t *testing.T) {
	catalog := &skills.Catalog{
		Label:     "cached",
		Version:   "1.2.3",
		FetchedAt: time.Date(2026, 11, 1, 0, 0, 0, 0, time.UTC),
		Stale:     true,
		Skills:    searchCatalog,
	}

	cmd, stdout, stderr := listTestCmd(t, flags.OutputText)
	require.NoError(t, runSearch(cmd, listFakeSource{catalog}, []string{"jobs"}, false))
	assert.Contains(t, stderr.String(), "Skills come from cached (release 1.2.3, fetched ")
	assert.Contains(t, stderr.String(), " The skills may be out of date.\n")
	assert.Equal(t, searchStdout, stdout.String())
}

func TestRunSearchFreshCatalogPrintsNothingExtra(t *testing.T) {
	catalog := &skills.Catalog{Label: "cached", Version: "1.2.3", Skills: searchCatalog}

	cmd, stdout, stderr := listTestCmd(t, flags.OutputText)
	require.NoError(t, runSearch(cmd, listFakeSource{catalog}, []string{"jobs"}, false))
	assert.Empty(t, stderr.String())
	assert.Equal(t, searchStdout, stdout.String())
}

func TestMatchSkillsRanksNameOverCommandOverDescription(t *testing.T) {
	catalog := []skills.Skill{
		{Name: "a-desc", Description: "covers widgets"},
		{Name: "b-cmd", Description: "other", Commands: []string{"widgets"}},
		{Name: "c-name-widgets", Description: "other"},
	}
	got := skillNames(matchSkills(catalog, []string{"widgets"}))
	assert.Equal(t, []string{"c-name-widgets", "b-cmd", "a-desc"}, got)
}

func TestMatchSkillsPrefersTheRareWord(t *testing.T) {
	catalog := []skills.Skill{
		{Name: "a-skill", Description: "common one"},
		{Name: "b-skill", Description: "common two"},
		{Name: "c-skill", Description: "common three"},
		{Name: "d-skill", Description: "common rare"},
	}
	// Three skills share "common"; only d-skill has "rare", so it comes first
	// even though every skill has one matching word besides it.
	got := skillNames(matchSkills(catalog, []string{"common", "rare"}))
	assert.Equal(t, "d-skill", got[0])
}

func TestMatchSkillsIgnoresStopWords(t *testing.T) {
	catalog := []skills.Skill{
		{Name: "a-skill", Description: "how to run a job in the cloud"},
		{Name: "b-skill", Description: "plots"},
	}
	// "a", "to" and "the" would match a-skill's description, so only the real
	// words count.
	got := skillNames(matchSkills(catalog, []string{"how", "do", "I", "plot", "a", "chart", "to", "the"}))
	assert.Equal(t, []string{"b-skill"}, got)

	// A query of only stop words keeps them rather than matching nothing.
	assert.Equal(t, []string{"a-skill"}, skillNames(matchSkills(catalog, []string{"how", "the"})))

	// A stop word stays one in another form: "uses" is "use".
	assert.Equal(t, []string{"plot"}, queryTerms([]string{"uses", "plot"}))
	// Forms of one word count once.
	assert.Equal(t, []string{"job"}, queryTerms([]string{"job", "jobs"}))
}

func TestMatchSkillsMatchesWordForms(t *testing.T) {
	catalog := []skills.Skill{
		{Name: "pipeline-guide", Description: "Build data flows."},
		{Name: "stream-guide", Description: "Process events."},
	}
	assert.Equal(t, []string{"pipeline-guide"}, skillNames(matchSkills(catalog, []string{"pipelines"})))
	assert.Equal(t, []string{"stream-guide"}, skillNames(matchSkills(catalog, []string{"streaming"})))

	// Both forms of a word reach the same stem, whichever way round.
	for _, pair := range [][2]string{{"process", "processes"}, {"class", "classes"}, {"embedding", "embeddings"}, {"access", "accessing"}, {"run", "running"}, {"query", "queries"}, {"install", "installing"}, {"install", "installed"}, {"call", "calling"}, {"pull", "pulling"}} {
		assert.Equal(t, stem(pair[0]), stem(pair[1]), pair)
	}
}

func TestMatchSkillsSplitsQueryWordsLikeSkillText(t *testing.T) {
	catalog := []skills.Skill{
		{Name: "ai-functions", Description: "Call ai_classify and ai_query from SQL."},
		{Name: "other", Description: "Nothing here."},
	}
	assert.Equal(t, []string{"ai-functions"}, skillNames(matchSkills(catalog, []string{"AI/classify"})))
}

func TestMatchSkillsShortWordsMatchWholeWordsOnly(t *testing.T) {
	catalog := []skills.Skill{
		{Name: "uv-setup", Description: "Provision a venv."},
		{Name: "other", Description: "A guide to buses and avenues."},
	}
	got := skillNames(matchSkills(catalog, []string{"uv"}))
	assert.Equal(t, []string{"uv-setup"}, got)
}

func TestMatchSkillsDropsMatchesFarBelowTheBest(t *testing.T) {
	var catalog []skills.Skill
	for _, name := range []string{"a", "b", "c", "d", "e", "f", "g", "h"} {
		catalog = append(catalog, skills.Skill{Name: name + "-skill", Description: "shared " + name})
	}
	catalog = append(catalog, skills.Skill{Name: "rare-thing", Description: "x"})
	// "rare" and "thing" name rare-thing; "shared" appears in every other skill
	// description and adds almost nothing, so those skills fall below the cutoff.
	// The best minResults stay, so a miss is a low rank and not an absent skill.
	got := skillNames(matchSkills(catalog, []string{"rare", "thing", "shared"}))
	require.Len(t, got, minResults)
	assert.Equal(t, "rare-thing", got[0])
}

func TestMatchSkillsKeepsUpAndSetWords(t *testing.T) {
	catalog := []skills.Skill{
		{Name: "setup-local", Description: "Provision a local environment."},
		{Name: "other", Description: "Nothing here."},
	}
	assert.Equal(t, []string{"setup-local"}, skillNames(matchSkills(catalog, []string{"setup"})))
	// "up" is not a stop word, so it reaches names and descriptions that carry it.
	catalog = append(catalog, skills.Skill{Name: "backup-tool", Description: "Back up data."})
	assert.Equal(t, []string{"backup-tool"}, skillNames(matchSkills(catalog, []string{"up"})))
}

func TestMatchSkillsReachesCompoundNames(t *testing.T) {
	catalog := []skills.Skill{
		{Name: "databricks-setup-local", Description: "Provision a local environment."},
		{Name: "databricks-aibi-dashboards", Description: "Dashboards."},
		{Name: "databricks-mlflow-tracing", Description: "Tracing."},
		{Name: "avenue-guide", Description: "A guide to avenues."},
		{Name: "unrelated", Description: "Nothing."},
	}
	// Neighbouring words join ("set" and "up" give "setup"), and a short word
	// starts a longer one ("ml" in "mlflow"), but "uv" does not match "avenues".
	assert.Equal(t, "databricks-setup-local", skillNames(matchSkills(catalog, []string{"set", "up", "databricks"}))[0])
	assert.Equal(t, "databricks-aibi-dashboards", skillNames(matchSkills(catalog, []string{"ai/bi"}))[0])
	assert.Equal(t, []string{"databricks-mlflow-tracing"}, skillNames(matchSkills(catalog, []string{"ml"})))
	assert.Empty(t, matchSkills(catalog, []string{"uv"}))
}

func TestMatchSkillsSubstringHitsDoNotMakeAWordCommon(t *testing.T) {
	catalog := []skills.Skill{
		{Name: "synthetic-data-gen", Description: "Generate rows."},
	}
	for _, n := range []string{"alpha", "beta", "gamma", "delta"} {
		catalog = append(catalog, skills.Skill{Name: "databricks-" + n, Description: "Other."})
	}
	// "data" is inside "databricks" in four names but is a word of only one, so
	// it still points at synthetic-data-gen first.
	got := skillNames(matchSkills(catalog, []string{"data"}))
	assert.Equal(t, "synthetic-data-gen", got[0])
}

func TestMatchSkillsIgnoresPronounsAndAuxiliaries(t *testing.T) {
	assert.Equal(t, []string{"notebooks"}, queryTerms([]string{"can", "you", "tell", "me", "about", "notebooks"}))
}
