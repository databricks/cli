package skills

import (
	"encoding/json"
	"fmt"
	"os"
	"slices"
	"strings"
	"testing"

	"github.com/databricks/cli/libs/skills"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// The query set in testdata/search_queries.json is reviewed by hand against the
// published catalog in testdata/search_catalog.json (a copy of the skills
// release manifest, with each skill's full SKILL.md description added as
// full_description). It stands in for what agents type into skills search:
// sentence-like and keyword queries for the published skills, and unrelated
// queries that should find nothing. Refresh the catalog when the release changes.

type relevanceQuery struct {
	Query        string   `json:"query"`
	Relevant     []string `json:"relevant"`
	Experimental bool     `json:"experimental"`
	Note         string   `json:"note"`
}

type catalogEntry struct {
	Name            string   `json:"name"`
	Description     string   `json:"description"`
	FullDescription string   `json:"full_description"`
	Commands        []string `json:"commands"`
	Experimental    bool     `json:"experimental"`
}

func loadRelevanceData(t testing.TB) ([]catalogEntry, []relevanceQuery) {
	t.Helper()
	var catalog struct {
		Skills []catalogEntry `json:"skills"`
	}
	var queries struct {
		Queries []relevanceQuery `json:"queries"`
	}
	for file, into := range map[string]any{
		"testdata/search_catalog.json": &catalog,
		"testdata/search_queries.json": &queries,
	} {
		data, err := os.ReadFile(file)
		require.NoError(t, err)
		require.NoError(t, json.Unmarshal(data, into))
	}
	return catalog.Skills, queries.Queries
}

// catalogSkills converts the fixture to skills. With fullDescriptions, each
// skill carries its whole SKILL.md description, which measures what richer
// catalog metadata would give the ranking.
func catalogSkills(entries []catalogEntry, fullDescriptions bool) []skills.Skill {
	out := make([]skills.Skill, 0, len(entries))
	for _, e := range entries {
		desc := e.Description
		if fullDescriptions {
			desc = e.FullDescription
		}
		out = append(out, skills.Skill{Name: e.Name, Description: desc, Commands: e.Commands, Experimental: e.Experimental})
	}
	return out
}

type relevanceResult struct {
	Queries     int // queries that have a relevant skill
	Top1, Top3  int
	Found       int // queries with a relevant skill anywhere in the results
	Noise       int // results returned for queries that have no relevant skill
	NoiseCount  int // queries with no relevant skill
	OutputBytes int // size of the text output summed over all queries
	ResultLines int
}

// measureRelevance runs every query through the search path (as runSearch does:
// searchableSkills, then matchSkills) and scores the ranking.
func measureRelevance(all []skills.Skill, queries []relevanceQuery) relevanceResult {
	var r relevanceResult
	for _, q := range queries {
		got := matchSkills(searchableSkills(all, q.Experimental), strings.Fields(q.Query))
		names := skillNames(got)
		for _, s := range got {
			// The 3 is the ": " and the newline of the output template.
			r.OutputBytes += len(s.Name) + len(s.Description) + 3
		}
		r.ResultLines += len(got)
		if len(q.Relevant) == 0 {
			r.NoiseCount++
			r.Noise += len(got)
			continue
		}
		r.Queries++
		if len(names) > 0 && slices.Contains(q.Relevant, names[0]) {
			r.Top1++
		}
		if slices.ContainsFunc(names[:min(3, len(names))], func(n string) bool { return slices.Contains(q.Relevant, n) }) {
			r.Top3++
		}
		if slices.ContainsFunc(names, func(n string) bool { return slices.Contains(q.Relevant, n) }) {
			r.Found++
		}
	}
	return r
}

func (r relevanceResult) String() string {
	return fmt.Sprintf("top1 %d/%d  top3 %d/%d  found %d/%d  noise %d results over %d unrelated queries  lines %d  bytes %d",
		r.Top1, r.Queries, r.Top3, r.Queries, r.Found, r.Queries, r.Noise, r.NoiseCount, r.ResultLines, r.OutputBytes)
}

// Floors for TestSearchRelevance, the level the ranking reached on the query set.
// Raise them when the ranking improves.
const (
	minTop1  = 33
	minTop3  = 36
	minFound = 38
	maxNoise = 0
)

// TestSearchRelevance fails if the ranking gets worse on the query set.
func TestSearchRelevance(t *testing.T) {
	entries, queries := loadRelevanceData(t)
	r := measureRelevance(catalogSkills(entries, false), queries)
	t.Log("published descriptions: " + r.String())
	t.Log("full descriptions:      " + measureRelevance(catalogSkills(entries, true), queries).String())

	assert.GreaterOrEqual(t, r.Top3, minTop3, "top-3 relevance dropped")
	assert.GreaterOrEqual(t, r.Top1, minTop1, "top-1 relevance dropped")
	assert.GreaterOrEqual(t, r.Found, minFound, "coverage dropped")
	assert.LessOrEqual(t, r.Noise, maxNoise, "unrelated queries return more results")
}

// TestSearchRelevanceProbes pins the queries that motivated the ranking. The
// service principal probe is not here: no word of it occurs in databricks-core's
// published metadata, so only richer metadata from the skills release can fix it.
func TestSearchRelevanceProbes(t *testing.T) {
	entries, _ := loadRelevanceData(t)
	all := catalogSkills(entries, false)
	kafka := skillNames(matchSkills(all, strings.Fields("Kafka streaming serverless")))
	require.NotEmpty(t, kafka)
	assert.Equal(t, "databricks-spark-structured-streaming", kafka[0])
	assert.Contains(t, kafka, "databricks-lakeflow-connect-saas")
	assert.NotContains(t, kafka[:min(3, len(kafka))], "databricks-ai-runtime")

	// The positive control: it ranked first before and must still.
	connect := skillNames(matchSkills(all, strings.Fields("Databricks Connect uv setup")))
	require.NotEmpty(t, connect)
	assert.Equal(t, "databricks-setup-local", connect[0])

	// "set up" is "setup": both spellings find it.
	setUp := skillNames(matchSkills(all, strings.Fields("set up databricks connect")))
	require.NotEmpty(t, setUp)
	assert.Equal(t, "databricks-setup-local", setUp[0])
}

// BenchmarkSearchRanking times the ranking alone, in microseconds per query.
func BenchmarkSearchRanking(b *testing.B) {
	entries, queries := loadRelevanceData(b)
	all := catalogSkills(entries, false)
	for b.Loop() {
		for _, q := range queries {
			matchSkills(searchableSkills(all, q.Experimental), strings.Fields(q.Query))
		}
	}
	b.ReportMetric(float64(b.Elapsed().Microseconds())/float64(b.N*len(queries)), "µs/query")
}
