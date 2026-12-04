package skills

import (
	"cmp"
	"errors"
	"fmt"
	"math"
	"slices"
	"strings"
	"unicode"
	"unicode/utf8"

	"github.com/databricks/cli/libs/cmdio"
	"github.com/databricks/cli/libs/skills"
	"github.com/spf13/cobra"
)

// searchTemplate prints the matches as name and description lines like
// skills list, without its newer-CLI note, then the line that says how to read
// a skill. With no match it points at skills list.
const searchTemplate = `{{if .Skills}}{{range .Skills}}{{.Name}}{{with .Description}}: {{.}}{{end}}
{{end}}To read a skill, run: databricks skills read <name>
{{else}}No skill matches. Run databricks skills list to see every skill.
{{end}}`

func newSearchCmd() *cobra.Command {
	var experimental bool
	cmd := &cobra.Command{
		Use:   "search <words...>",
		Short: "Search the skills for words",
		Args:  cobra.MinimumNArgs(1),
		RunE: func(cmd *cobra.Command, words []string) error {
			if err := checkWords(words); err != nil {
				return err
			}
			src, err := skills.Resolve(cmd.Context())
			if err != nil {
				return err
			}
			return runSearch(cmd, src, words, experimental)
		},
	}
	cmd.Flags().BoolVar(&experimental, "experimental", false, "Also search the experimental skills")
	return cmd
}

func runSearch(cmd *cobra.Command, src skills.Source, words []string, experimental bool) error {
	ctx := cmd.Context()
	catalog, err := src.Catalog(ctx)
	if err != nil {
		return err
	}
	printProvenance(ctx, catalog)
	matches := matchSkills(searchableSkills(catalog.Skills, experimental), words)
	out := newCatalogJSON(catalog, matches)
	return cmdio.RenderWithTemplate(ctx, out, "", searchTemplate)
}

// checkWords rejects a word with nothing to search for: a blank one, or one with
// no letter or digit, such as "--", which search would silently ignore.
func checkWords(words []string) error {
	for _, w := range words {
		if strings.TrimSpace(w) == "" {
			return errors.New("search words must not be blank")
		}
		if len(tokenize(w)) == 0 {
			return fmt.Errorf("search word %q has no letter or digit", w)
		}
	}
	return nil
}

// searchableSkills returns the skills that search covers. Experimental skills are
// left out unless experimental is set, as skills list leaves them out.
func searchableSkills(all []skills.Skill, experimental bool) []skills.Skill {
	if experimental {
		return all
	}
	out := make([]skills.Skill, 0, len(all))
	for _, s := range all {
		if !s.Experimental {
			out = append(out, s)
		}
	}
	return out
}

// Match weights. A word found as a whole token of a skill's name counts most,
// then one of its command groups, then its description. A stemmed match is a
// little weaker than an exact one, and a bare substring (a word inside a longer
// one, such as "lines" in "pipelines") is a weak hint: it can add a skill to the
// results and break ties, but it does not count toward how common a word is.
const (
	nameWeight        = 3.0
	commandWeight     = 2.5
	descriptionWeight = 1.0
	stemFactor        = 0.8
	substringFactor   = 0.25

	// minSubstringLen is the shortest word that matches inside another word.
	// Shorter words, such as "uv" or "ai", match a whole token or the start of one.
	minSubstringLen = 4

	// relativeCutoff drops a match that scores below this share of the best
	// score, so one rare word's strong match is not buried under a long tail of
	// skills that share only a common word.
	relativeCutoff = 0.15

	// minResults is how many of the best matches are kept whatever the cutoff, so
	// a ranking miss stays a low rank instead of an absent skill.
	minResults = 5

	// wholeWordScore is the lowest score of a whole-word or stem match: a stem
	// match in a description. Substring and prefix matches score below it.
	wholeWordScore = descriptionWeight * stemFactor
)

// stopWords are the words of a task phrased as a sentence that say nothing
// about the skill. They are left out of the query unless it has nothing else.
var stopWords = map[string]bool{
	"a": true, "an": true, "and": true, "any": true, "are": true, "as": true, "at": true, "be": true,
	"can": true, "do": true, "for": true, "from": true, "how": true, "i": true, "in": true, "into": true,
	"is": true, "it": true, "my": true, "of": true, "on": true, "or": true, "so": true, "that": true,
	"the": true, "then": true, "this": true, "to": true, "use": true, "using": true,
	"want": true, "what": true, "when": true, "where": true, "which": true, "with": true,
	"about": true, "am": true, "did": true, "does": true, "get": true, "have": true, "help": true,
	"me": true, "need": true, "not": true, "our": true, "please": true, "should": true, "show": true,
	"tell": true, "we": true, "will": true, "would": true, "you": true, "your": true, "could": true,
	"has": true, "its": true, "just": true, "make": true, "way": true,
}

// tokenize lowercases s and splits it into letter and digit runs, so "ai_query" and "uv-managed" give their parts.
func tokenize(s string) []string {
	return strings.FieldsFunc(strings.ToLower(s), func(r rune) bool {
		return !unicode.IsLetter(r) && !unicode.IsDigit(r)
	})
}

// stem trims a plural or verb ending so "pipelines" and "streaming" meet
// "pipeline" and "stream". It is deliberately crude: it only has to make two
// forms of one word equal, so it repeats until the word stops changing.
func stem(w string) string {
	for range 3 {
		next := stemOnce(w)
		if next == w {
			return w
		}
		w = next
	}
	return w
}

func stemOnce(w string) string {
	if t, ok := strings.CutSuffix(w, "ies"); ok && len(t) >= 2 {
		return t + "y"
	}
	for _, suffix := range []string{"ing", "ed", "s"} {
		if t, ok := strings.CutSuffix(w, suffix); ok && len(t) >= 3 && (suffix != "s" || !strings.HasSuffix(t, "s")) {
			// "running" gives "runn", "embedding" gives "embedd": drop the doubled
			// letter, except for letters that double in base words ("install", "call").
			if suffix != "s" && len(t) >= 4 && t[len(t)-1] == t[len(t)-2] && !strings.ContainsRune("lsfz", rune(t[len(t)-1])) {
				t = t[:len(t)-1]
			}
			return t
		}
	}
	if t, ok := strings.CutSuffix(w, "e"); ok && len(t) >= 3 {
		return t
	}
	return w
}

// searchField is one place a word can match, with how much a match there counts.
type searchField struct {
	text   string
	tokens []string
	stems  []string
	weight float64
}

func newSearchField(text string, weight float64) searchField {
	tokens := tokenize(text)
	stems := make([]string, len(tokens))
	for i, t := range tokens {
		stems[i] = stem(t)
	}
	return searchField{text: strings.ToLower(text), tokens: tokens, stems: stems, weight: weight}
}

// score returns how well word matches the field: the field's weight for a whole
// token, less for a stem or a substring, and 0 for no match.
func (f searchField) score(word, wordStem string) float64 {
	switch {
	case slices.Contains(f.tokens, word):
		return f.weight
	case slices.Contains(f.stems, wordStem):
		return f.weight * stemFactor
	case utf8.RuneCountInString(word) >= minSubstringLen && strings.Contains(f.text, word):
		return f.weight * substringFactor
	case utf8.RuneCountInString(word) >= 2 && slices.ContainsFunc(f.tokens, func(tok string) bool { return strings.HasPrefix(tok, word) }):
		// A short word may start a longer one ("ml" in "mlflow"), but it does not
		// match inside one ("uv" in "avenues").
		return f.weight * substringFactor
	}
	return 0
}

// queryTerms returns the distinct words of the query (forms of one word, such as
// "job" and "jobs", count once), split like skill text, without stop words. A
// query made only of stop words keeps them. Two neighbouring words also give
// their join, so "set up" reaches "setup" and "ai/bi" reaches "aibi".
func queryTerms(words []string) []string {
	var all, kept, seen, joins []string
	prev := ""
	for _, w := range words {
		for _, t := range tokenize(w) {
			st := stem(t)
			if slices.Contains(seen, st) {
				continue
			}
			seen = append(seen, st)
			all = append(all, t)
			if stopWords[t] || stopWords[st] {
				prev = ""
				continue
			}
			kept = append(kept, t)
			if prev != "" {
				joins = append(joins, prev+t)
			}
			prev = t
		}
	}
	if len(kept) == 0 {
		return all
	}
	for _, j := range joins {
		if !slices.Contains(kept, j) {
			kept = append(kept, j)
		}
	}
	return kept
}

// matchSkills returns the skills that match at least one of words, best match
// first, then by name. Each word scores a skill by where it occurs: a whole
// word of the name counts most, then of a command group, then of the
// description, and a stem or substring match counts less. A word that few
// skills contain counts more than one most of them contain, so "kafka" decides
// the order where "databricks" does not. Matches far weaker than the best are
// dropped, but the best few always stay. This is the only matching code, so a source with server-side search
// can replace it.
func matchSkills(all []skills.Skill, words []string) []skills.Skill {
	terms := queryTerms(words)
	stems := make([]string, len(terms))
	for i, t := range terms {
		stems[i] = stem(t)
	}

	// scores[i][j] is how well term j matches skill i.
	scores := make([][]float64, len(all))
	docFreq := make([]int, len(terms))
	for i, s := range all {
		fields := []searchField{newSearchField(s.Name, nameWeight), newSearchField(s.Description, descriptionWeight)}
		for _, c := range s.Commands {
			fields = append(fields, newSearchField(c, commandWeight))
		}
		scores[i] = make([]float64, len(terms))
		for j, t := range terms {
			for _, f := range fields {
				scores[i][j] = max(scores[i][j], f.score(t, stems[j]))
			}
			if scores[i][j] >= wholeWordScore {
				docFreq[j]++
			}
		}
	}

	type scored struct {
		skill skills.Skill
		score float64
	}
	var matched []scored
	best := 0.0
	for i, s := range all {
		total := 0.0
		for j := range terms {
			total += scores[i][j] * inverseDocFreq(len(all), docFreq[j])
		}
		if total > 0 {
			matched = append(matched, scored{skill: s, score: total})
			best = max(best, total)
		}
	}
	slices.SortFunc(matched, func(a, b scored) int {
		if c := cmp.Compare(b.score, a.score); c != 0 {
			return c
		}
		return strings.Compare(a.skill.Name, b.skill.Name)
	})
	out := make([]skills.Skill, 0, len(matched))
	for i, m := range matched {
		if i < minResults || m.score >= best*relativeCutoff {
			out = append(out, m.skill)
		}
	}
	return out
}

// inverseDocFreq is the BM25 weight of a word found in df of n skills: close
// to 0 for a word every skill has, and growing as the word gets rarer.
func inverseDocFreq(n, df int) float64 {
	return math.Log(1 + (float64(n-df)+0.5)/(float64(df)+0.5))
}
