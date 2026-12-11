package plantext

import (
	"bytes"
	"encoding/json"
	"os"
	"regexp"
	"slices"
	"strings"
	"testing"

	"github.com/databricks/cli/bundle/deployplan"
	"github.com/databricks/cli/libs/cmdio"
	"github.com/databricks/cli/libs/structs/structvar"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

var styleNames = map[style]string{
	styleFaint:     "faint",
	styleDim:       "gray",
	styleBold:      "bold",
	styleGreen:     "green",
	styleYellow:    "yellow",
	styleRed:       "red",
	styleBoldGreen: "bold-green",
	styleBoldRed:   "bold-red",
}

// markup prints lines with each styled run of text in a tag, <red>like this</>,
// so that a test shows where the colors fall without terminal escape codes.
func markup(lines []line) string {
	var out strings.Builder
	for _, l := range lines {
		current := styleNone
		for _, s := range l {
			if s.style != current {
				if current != styleNone {
					out.WriteString("</>")
				}
				if s.style != styleNone {
					out.WriteString("<" + styleNames[s.style] + ">")
				}
				current = s.style
			}
			out.WriteString(s.text)
		}
		if current != styleNone {
			out.WriteString("</>")
		}
		out.WriteString("\n")
	}
	return out.String()
}

func TestFieldLines(t *testing.T) {
	longOld := "Loads raw order events from the landing volume, deduplicates them by order_id, joins them with the customer dimension and writes the result to the sales.orders table every night at 02:00 UTC. Owned by the data platform team."
	longNew := "Loads raw order events from the landing volume, deduplicates them by event_id, joins them with the customer dimension and writes the result to the sales.orders table every hour. Owned by the data platform team."

	cases := []struct {
		name           string
		field          string
		change         deployplan.ChangeDesc
		ref            string
		hasFieldsBelow bool
		want           string
	}{
		{
			name: "number",
			change: deployplan.ChangeDesc{
				Action: deployplan.Update,
				Old:    1,
				New:    4,
				Remote: 1,
			},
			want: "  <yellow>~</> <faint>f:</> 1<faint> → </>4\n",
		},
		{
			name: "numbers are not compared digit by digit",
			change: deployplan.ChangeDesc{
				Action: deployplan.Update,
				Old:    1000,
				New:    10000,
			},
			want: "  <yellow>~</> <faint>f:</> 1000<faint> → </>10000\n",
		},
		{
			name: "boolean",
			change: deployplan.ChangeDesc{
				Action: deployplan.Update,
				Old:    true,
				New:    false,
			},
			want: "  <yellow>~</> <faint>f:</> true<faint> → </>false\n",
		},
		{
			name: "string with text added",
			change: deployplan.ChangeDesc{
				Action: deployplan.Update,
				Old:    "dbfs:/storage",
				New:    "dbfs:/storage_v2",
			},
			want: "  <yellow>~</> <faint>f:</> \"dbfs:/storage\"<faint> → </>\"dbfs:/storage<bold-green>_v2</>\"\n",
		},
		{
			name: "string with text removed and added",
			change: deployplan.ChangeDesc{
				Action: deployplan.Update,
				Old:    "Nightly ETL for sales data",
				New:    "Hourly ETL for sales and returns data",
			},
			want: "  <yellow>~</> <faint>f:</>\n      <red>-</> \"<bold-red>Night</>ly ETL for sales data\"\n      <green>+</> \"<bold-green>Hour</>ly ETL for sales <bold-green>and returns </>data\"\n",
		},
		{
			name: "unrelated strings are shown whole, not colored",
			change: deployplan.ChangeDesc{
				Action: deployplan.Update,
				Old:    "LEGACY",
				New:    "ENHANCED",
			},
			want: "  <yellow>~</> <faint>f:</> \"LEGACY\"<faint> → </>\"ENHANCED\"\n",
		},
		{
			name: "empty string to a value",
			change: deployplan.ChangeDesc{
				Action: deployplan.Update,
				Old:    "",
				New:    "prod",
			},
			want: "  <yellow>~</> <faint>f:</> \"\"<faint> → </>\"prod\"\n",
		},
		{
			name: "string to number",
			change: deployplan.ChangeDesc{
				Action: deployplan.Update,
				Old:    "10",
				New:    10,
			},
			want: "  <yellow>~</> <faint>f:</> \"10\"<faint> → </>10\n",
		},
		{
			name: "a differing part is escaped like the string",
			change: deployplan.ChangeDesc{
				Action: deployplan.Update,
				Old:    "SELECT *\nFROM a",
				New:    "SELECT *\nFROM \"b\"",
			},
			want: "  <yellow>~</> <faint>f:</> \"SELECT *\\nFROM <bold-red>a</>\"<faint> → </>\"SELECT *\\nFROM <bold-green>\\\"b\\\"</>\"\n",
		},
		{
			name: "characters outside ASCII",
			change: deployplan.ChangeDesc{
				Action: deployplan.Update,
				Old:    "données brutes",
				New:    "données nettes",
			},
			want: "  <yellow>~</> <faint>f:</> \"données <bold-red>bru</>tes\"<faint> → </>\"données <bold-green>net</>tes\"\n",
		},
		{
			name: "objects are compared key by key",
			change: deployplan.ChangeDesc{
				Action: deployplan.Update,
				Old:    map[string]any{"package": "requests", "repo": "https://pypi.org/simple"},
				New:    map[string]any{"package": "requests", "repo": "https://example.test/simple"},
			},
			want: "  <yellow>~</> <faint>f:</>\n      <red>-</> {package: \"requests\", repo: \"https://<bold-red>pypi.org</>/simple\"}\n      <green>+</> {package: \"requests\", repo: \"https://<bold-green>example.test</>/simple\"}\n",
		},
		{
			name: "list to object",
			change: deployplan.ChangeDesc{
				Action: deployplan.Update,
				Old:    []any{"a"},
				New:    map[string]any{"a": 1},
			},
			want: "  <yellow>~</> <faint>f:</> [\"a\"]<faint> → </>{a: 1}\n",
		},
		{
			name: "added",
			change: deployplan.ChangeDesc{
				Action: deployplan.Update,
				New:    "data",
			},
			want: "  <green>+</> <faint>f:</> \"data\"\n",
		},
		{
			name: "added, already set in the remote",
			change: deployplan.ChangeDesc{
				Action: deployplan.Update,
				New:    false,
				Remote: false,
			},
			want: "  <green>+</> <faint>f:</> false\n",
		},
		{
			name: "added object",
			change: deployplan.ChangeDesc{
				Action: deployplan.Update,
				New:    map[string]any{"level": "CAN_VIEW", "group_name": "data-team"},
			},
			want: "  <green>+</> <faint>f:</>\n      <green>+</> {group_name: \"data-team\", level: \"CAN_VIEW\"}\n",
		},
		{
			name: "removed",
			change: deployplan.ChangeDesc{
				Action: deployplan.Update,
				Old:    "200",
				Remote: "200",
			},
			want: "  <red>-</> <faint>f:</> \"200\"\n",
		},
		{
			name: "removed, changed in the remote",
			change: deployplan.ChangeDesc{
				Action: deployplan.Update,
				Old:    "200",
				Remote: "400",
			},
			want: "  <red>-</> <faint>f:</> \"200\" <gray>(remote: </>\"400\"<gray>)</>\n",
		},
		{
			name: "removed, an input-only field has no remote value",
			change: deployplan.ChangeDesc{
				Action: deployplan.Update,
				Old:    "200",
			},
			want: "  <red>-</> <faint>f:</> \"200\"\n",
		},
		{
			name: "set only in the remote",
			change: deployplan.ChangeDesc{
				Action: deployplan.Update,
				Remote: "new_value",
			},
			want: "  <red>-</> <faint>f:</> <gray>(remote: </>\"new_value\"<gray>)</>\n",
		},
		{
			name: "config unchanged, remote changed",
			change: deployplan.ChangeDesc{
				Action: deployplan.Update,
				Old:    3600,
				New:    3600,
				Remote: 0,
			},
			want: "  <yellow>~</> <faint>f:</> 3600 <gray>(remote: </>0<gray>)</>\n",
		},
		{
			name: "config unchanged, removed in the remote",
			change: deployplan.ChangeDesc{
				Action: deployplan.Update,
				Old:    "UTC",
				New:    "UTC",
			},
			want: "  <green>+</> <faint>f:</> \"UTC\" <gray>(remote: not set)</>\n",
		},
		{
			name: "config changed and remote changed",
			change: deployplan.ChangeDesc{
				Action: deployplan.Update,
				Old:    "SPOT",
				New:    "SPOT_WITH_FALLBACK",
				Remote: "ON_DEMAND",
			},
			want: "  <yellow>~</> <faint>f:</> \"SPOT\"<faint> → </>\"SPOT<bold-green>_WITH_FALLBACK</>\" <gray>(remote: </>\"ON_DEMAND\"<gray>)</>\n",
		},
		{
			name: "config changed, an input-only field has no remote value",
			change: deployplan.ChangeDesc{
				Action: deployplan.Update,
				Old:    2,
				New:    3,
			},
			want: "  <yellow>~</> <faint>f:</> 2<faint> → </>3\n",
		},
		{
			name: "config changed, remote already has the new value",
			change: deployplan.ChangeDesc{
				Action: deployplan.Update,
				Old:    2,
				New:    3,
				Remote: 3,
			},
			want: "  <yellow>~</> <faint>f:</> 2<faint> → </>3\n",
		},
		{
			name: "a list unchanged in the config, with an item added in the workspace",
			change: deployplan.ChangeDesc{
				Action: deployplan.Update,
				Old:    []any{"sql", "files.files"},
				New:    []any{"sql", "files.files"},
				Remote: []any{"sql", "files.files", "jobs"},
			},
			want: "  <yellow>~</> <faint>f:</> [\"sql\", \"files.files\"] <gray>(remote: </>[\"sql\", \"files.files\", <bold-red>\"jobs\"</>]<gray>)</>\n",
		},
		{
			name: "a long list is cut around the item that differs",
			change: deployplan.ChangeDesc{
				Action: deployplan.Update,
				Old:    []any{"team-finance", "team-sales", "team-marketing", "team-support", "team-platform", "team-security", "team-legal", "team-data", "team-ops", "team-research"},
				New:    []any{"team-finance", "team-sales", "team-marketing", "team-support", "team-platform", "team-compliance", "team-legal", "team-data", "team-ops", "team-research"},
				Remote: []any{"team-finance", "team-sales", "team-marketing", "team-support", "team-platform", "team-security", "team-legal", "team-data", "team-ops", "team-research", "team-oncall"},
			},
			want: "  <yellow>~</> <faint>f:</>\n      <red>-</> [<gray>…</>, \"team-platform\", <bold-red>\"team-security\"</>, \"team-legal\", <gray>…</>]\n      <green>+</> [<gray>…</>, \"team-platform\", <bold-green>\"team-compliance\"</>, \"team-legal\", <gray>…</>]\n      <gray>@</> [<gray>…</>, \"team-platform\", <bold-red>\"team-security\"</>, \"team-legal\", <gray>…</>, \"team-research\", <bold-red>\"team-oncall\"</>]\n",
		},
		{
			name: "forces recreate",
			change: deployplan.ChangeDesc{
				Action: deployplan.Recreate,
				Reason: "immutable",
				Old:    "dbfs:/pipelines/events",
				New:    "dbfs:/pipelines/events_v2",
				Remote: "dbfs:/pipelines/events",
			},
			want: "  <bold-red>~</> <faint>f:</> \"dbfs:/pipelines/events\"<faint> → </>\"dbfs:/pipelines/events<bold-green>_v2</>\" <gray>(forces recreate)</>\n",
		},
		{
			name: "forces recreate, with a note",
			change: deployplan.ChangeDesc{
				Action: deployplan.Recreate,
				Old:    "MANAGED",
				New:    "MANAGED",
				Remote: "EXTERNAL",
			},
			want: "  <bold-red>~</> <faint>f:</> \"MANAGED\" <gray>(remote: </>\"EXTERNAL\"<gray>, forces recreate)</>\n",
		},
		{
			name: "changes the ID",
			change: deployplan.ChangeDesc{
				Action: deployplan.UpdateWithID,
				Reason: "id_changes",
				Old:    "raw_files",
				New:    "landing_files",
			},
			want: "  <yellow>~</> <faint>f:</> \"<bold-red>raw</>_files\"<faint> → </>\"<bold-green>landing</>_files\" <gray>(changes ID)</>\n",
		},
		{
			name: "follows a renamed parent",
			change: deployplan.ChangeDesc{
				Action: deployplan.UpdateWithID,
				Reason: deployplan.ReasonParentRenamed,
				Old:    "sales_dev",
				New:    "sales",
				Remote: "sales_dev",
			},
			want: "  <yellow>~</> <faint>f:</> \"sales<bold-red>_dev</>\"<faint> → </>\"sales\" <gray>(parent renamed)</>\n",
		},
		{
			name: "follows a renamed parent, changed in the remote",
			change: deployplan.ChangeDesc{
				Action: deployplan.UpdateWithID,
				Reason: deployplan.ReasonParentRenamed,
				Old:    "sales_dev",
				New:    "sales",
				Remote: "other",
			},
			want: "  <yellow>~</> <faint>f:</> \"sales<bold-red>_dev</>\"<faint> → </>\"sales\" <gray>(remote: </>\"other\"<gray>, parent renamed)</>\n",
		},
		{
			name: "resize is an update of the field",
			change: deployplan.ChangeDesc{
				Action: deployplan.Resize,
				Reason: "custom",
				Old:    3,
				New:    4,
				Remote: 3,
			},
			want: "  <yellow>~</> <faint>f:</> 3<faint> → </>4\n",
		},
		{
			name: "a value over maxInlineValue columns puts the values below the name",
			change: deployplan.ChangeDesc{
				Action: deployplan.Update,
				Old:    "./notebook.py",
				New:    "/Workspace/Users/someone@example.test/.bundle/task-source/default/files/notebook",
			},
			want: "  <yellow>~</> <faint>f:</>\n      <red>-</> \"<bold-red>.</>/notebook<bold-red>.py</>\"\n      <green>+</> \"<bold-green>/Workspace/Users/someone@example.test/.bundle/task-source/default/files</>/notebook\"\n",
		},
		{
			name: "long text keeps what is around each difference",
			change: deployplan.ChangeDesc{
				Action: deployplan.Update,
				Old:    longOld,
				New:    longNew,
			},
			want: "  <yellow>~</> <faint>f:</>\n      <red>-</> \"<gray>…</> deduplicates them by <bold-red>order</>_id, joins them with <gray>…</> table every <bold-red>night at 02:00 UTC</>. Owned by the data <gray>…</>\"\n      <green>+</> \"<gray>…</> deduplicates them by <bold-green>event</>_id, joins them with <gray>…</> table every <bold-green>hour</>. Owned by the data <gray>…</>\"\n",
		},
		{
			name: "long text changed only in the remote keeps what is around the difference",
			change: deployplan.ChangeDesc{
				Action: deployplan.Update,
				Old:    longNew,
				New:    longNew,
				Remote: longOld,
			},
			want: "  <yellow>~</> <faint>f:</>\n      = \"<gray>…</> deduplicates them by <bold-green>event</>_id, joins them with <gray>…</> table every <bold-green>hour</>. Owned by the data <gray>…</>\"\n      <gray>@</> \"<gray>…</> deduplicates them by <bold-red>order</>_id, joins them with <gray>…</> table every <bold-red>night at 02:00 UTC</>. Owned by the data <gray>…</>\"\n",
		},
		{
			name: "a long value shown whole is cut",
			change: deployplan.ChangeDesc{
				Action: deployplan.Update,
				New:    strings.Repeat("0123456789", 20),
			},
			want: "  <green>+</> <faint>f:</>\n      <green>+</> \"" + strings.Repeat("0123456789", 15) + "0123456…\"\n",
		},
		{
			name: "a long differing part is cut",
			change: deployplan.ChangeDesc{
				Action: deployplan.Update,
				Old:    strings.Repeat("The quick brown fox jumps over the lazy dog. ", 5) + strings.Repeat("a", 200) + ". The end.",
				New:    strings.Repeat("The quick brown fox jumps over the lazy dog. ", 5) + strings.Repeat("b", 200) + ". The end.",
			},
			want: "  <yellow>~</> <faint>f:</>\n      <red>-</> \"<gray>…</> over the lazy dog. <bold-red>" + strings.Repeat("a", 159) + "…</>. The end.\"\n      <green>+</> \"<gray>…</> over the lazy dog. <bold-green>" + strings.Repeat("b", 159) + "…</>. The end.\"\n",
		},
		{
			// Too large to search whole: only the start and the end that the
			// values share are found, and what is between them is one difference.
			name: "a large value with two edits far apart",
			change: deployplan.ChangeDesc{
				Action: deployplan.Update,
				Old:    "SELECT a FROM t WHERE " + strings.Repeat("x = 1 AND ", 60) + "y = 2 AND " + strings.Repeat("x = 1 AND ", 60) + "z = 3",
				New:    "SELECT b FROM t WHERE " + strings.Repeat("x = 1 AND ", 60) + "y = 9 AND " + strings.Repeat("x = 1 AND ", 60) + "z = 3",
			},
			want: "  <yellow>~</> <faint>f:</>\n      <red>-</> \"SELECT <bold-red>a FROM t WHERE " + strings.Repeat("x = 1 AND ", 14) + "x = …</> AND x = 1 AND x = 1 <gray>…</>\"\n      <green>+</> \"SELECT <bold-green>b FROM t WHERE " + strings.Repeat("x = 1 AND ", 14) + "x = …</> AND x = 1 AND x = 1 <gray>…</>\"\n",
		},
		{
			name: "a reference resolved during deploy is shown instead of its placeholder",
			change: deployplan.ChangeDesc{
				Action: deployplan.UpdateWithID,
				Reason: "id_changes",
				Old:    "main.fspec.myspec",
				New:    "",
				Remote: "main.fspec.myspec",
			},
			ref:  "${resources.feature_specs.my_feature_spec.id}",
			want: "  <yellow>~</> <faint>f:</> <gray>(changes ID)</>\n      <red>-</> \"main.fspec.myspec\"\n      <green>+</> \"${resources.feature_specs.my_feature_spec.id}\"\n",
		},
		{
			name: "a reference inside a string",
			change: deployplan.ChangeDesc{
				Action: deployplan.Update,
				Old:    "refers to main.referent",
				New:    "refers to ${resources.schemas.referent.id}",
			},
			ref:  "refers to ${resources.schemas.referent.id}",
			want: "  <yellow>~</> <faint>f:</>\n      <red>-</> \"refers to main.referent\"\n      <green>+</> \"refers to ${resources.schemas.referent.id}\"\n",
		},
		{
			name: "a remote digest of the content is not a remote change",
			change: deployplan.ChangeDesc{
				Action: deployplan.Update,
				Old:    `{"pages":[{"displayName":"Page 1"}]}`,
				New:    `{"pages":[{"displayName":"Page One"}]}`,
				Remote: "sha256:" + strings.Repeat("0123456789abcdef", 4),
			},
			want: "  <yellow>~</> <faint>f:</>\n      <red>-</> \"{\\\"pages\\\":[{\\\"displayName\\\":\\\"Page <bold-red>1</>\\\"}]}\"\n      <green>+</> \"{\\\"pages\\\":[{\\\"displayName\\\":\\\"Page <bold-green>One</>\\\"}]}\"\n",
		},
		{
			name: "a value that only looks like a digest is still a remote change",
			change: deployplan.ChangeDesc{
				Action: deployplan.Update,
				Old:    "a",
				New:    "b",
				Remote: "sha256:xyz",
			},
			want: "  <yellow>~</> <faint>f:</> \"a\"<faint> → </>\"b\" <gray>(remote: </>\"sha256:xyz\"<gray>)</>\n",
		},
		{
			name:  "a credential given in plain text is not shown",
			field: "openai_config.openai_api_key_plaintext",
			change: deployplan.ChangeDesc{
				Action: deployplan.Update,
				Old:    "sk-old",
				New:    "sk-new",
			},
			want: "  <yellow>~</> <faint>openai_config.openai_api_key_plaintext:</> <gray>(value not shown)</>\n",
		},
		{
			name:  "a credential given in plain text, added",
			field: "openai_api_key_plaintext",
			change: deployplan.ChangeDesc{
				Action: deployplan.Update,
				New:    "sk-new",
			},
			want: "  <green>+</> <faint>openai_api_key_plaintext:</> <gray>(value not shown)</>\n",
		},
		{
			name:  "a credential inside an added block is not shown",
			field: "config.served_entities[1]",
			change: deployplan.ChangeDesc{
				Action: deployplan.Update,
				New:    map[string]any{"name": "chat", "external_model": map[string]any{"openai_config": map[string]any{"openai_api_key_plaintext": "sk-secret"}}},
			},
			want: "  <green>+</> <faint>config.served_entities[1]:</>\n      <green>+</> {external_model: {openai_config: {openai_api_key_plaintext: (value not shown)}}, name: \"chat\"}\n",
		},
		{
			name: "a sensitive field arrives redacted from the planner",
			change: deployplan.ChangeDesc{
				Action: deployplan.Update,
				Old:    "",
				New:    "[redacted]",
				Remote: "[redacted]",
			},
			want: "  <yellow>~</> <faint>f:</> <gray>(value not shown)</>\n",
		},
		{
			name:  "the whole value of the resource has no name",
			field: "-",
			change: deployplan.ChangeDesc{
				Action: deployplan.Update,
				Old:    []any{map[string]any{"principal": "a", "privileges": []any{"SELECT"}}},
				New:    []any{map[string]any{"principal": "a", "privileges": []any{"SELECT", "MODIFY"}}},
				Remote: []any{},
			},
			want: "  <red>-</> [{principal: \"a\", privileges: [\"SELECT\"]}]\n  <green>+</> [{principal: \"a\", privileges: [\"SELECT\", <bold-green>\"MODIFY\"</>]}]\n  <gray>@</> []\n",
		},
		{
			name: "a block that changed as a whole shows only its notes",
			change: deployplan.ChangeDesc{
				Action: deployplan.Update,
				Old:    map[string]any{"timezone_id": "UTC"},
				New:    map[string]any{"timezone_id": "America/New_York"},
			},
			hasFieldsBelow: true,
			want:           "  <yellow>~</> <faint>f:</> <gray>(remote: not set)</>\n",
		},
		{
			name: "a block that changed as a whole, same in the remote",
			change: deployplan.ChangeDesc{
				Action: deployplan.Update,
				Old:    map[string]any{"timezone_id": "UTC"},
				New:    map[string]any{"timezone_id": "America/New_York"},
				Remote: map[string]any{"timezone_id": "UTC"},
			},
			hasFieldsBelow: true,
			want:           "  <yellow>~</> <faint>f:</>\n",
		},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			// The field is "f" unless the case names it; "-" is the unnamed root.
			name := c.field
			switch name {
			case "":
				name = "f"
			case "-":
				name = ""
			}
			lines, err := fieldLines("  ", name, &c.change, fieldOptions{ref: c.ref, hasFieldsBelow: c.hasFieldsBelow})
			require.NoError(t, err)
			assert.Equal(t, c.want, markup(lines))
		})
	}
}

func TestFieldLinesWidth(t *testing.T) {
	values := func(n int) *deployplan.ChangeDesc {
		// A string of n columns, quotes included.
		return &deployplan.ChangeDesc{Action: deployplan.Update, Old: strings.Repeat("a", n-2), New: strings.Repeat("b", n-2)}
	}
	cases := []struct {
		name   string
		field  string
		change *deployplan.ChangeDesc
		lines  int
	}{
		{name: "values of maxInlineValue columns stay on one line", field: "f", change: values(maxInlineValue), lines: 1},
		{name: "a value one column wider goes below the name", field: "f", change: values(maxInlineValue + 1), lines: 3},
		// "~ name: 1 → 2" is the name and 9 more columns.
		{name: "a line of maxLineWidth columns stays one line", field: strings.Repeat("n", maxLineWidth-9), change: &deployplan.ChangeDesc{Action: deployplan.Update, Old: 1, New: 2}, lines: 1},
		{name: "a longer name puts the values below it", field: strings.Repeat("n", maxLineWidth-8), change: &deployplan.ChangeDesc{Action: deployplan.Update, Old: 1, New: 2}, lines: 3},
		// A wide character takes two columns: 14 of them and the quotes are 30.
		{name: "wide characters count two columns", field: "f", change: &deployplan.ChangeDesc{Action: deployplan.Update, Old: strings.Repeat("日", 14), New: strings.Repeat("月", 14)}, lines: 1},
		{name: "wide characters over the limit", field: "f", change: &deployplan.ChangeDesc{Action: deployplan.Update, Old: strings.Repeat("日", 15), New: strings.Repeat("月", 15)}, lines: 3},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			lines, err := fieldLines("", c.field, c.change, fieldOptions{})
			require.NoError(t, err)
			assert.Len(t, lines, c.lines)
		})
	}
}

func TestFieldLinesError(t *testing.T) {
	_, err := fieldLines("", "f", &deployplan.ChangeDesc{Action: deployplan.Update, New: make(chan int)}, fieldOptions{})
	assert.Error(t, err)
}

func TestPlanLines(t *testing.T) {
	cases := []struct {
		name string
		plan map[string]*deployplan.PlanEntry
		want string
	}{
		{
			name: "empty plan",
			plan: map[string]*deployplan.PlanEntry{},
			want: "",
		},
		{
			name: "nothing changes",
			plan: map[string]*deployplan.PlanEntry{
				"resources.jobs.a": {Action: deployplan.Skip},
			},
			want: "",
		},
		{
			name: "create and delete show no fields",
			plan: map[string]*deployplan.PlanEntry{
				"resources.jobs.new": {
					Action: deployplan.Create,
				},
				"resources.schemas.old": {
					Action: deployplan.Delete,
					Changes: deployplan.Changes{
						"name": {Action: deployplan.Update, Old: "a", New: "b"},
					},
				},
				"resources.jobs.same": {
					Action: deployplan.Skip,
				},
			},
			want: `<bold-green>create</> <bold>jobs.new</>
<bold-red>delete</> <bold>schemas.old</>
`,
		},
		{
			name: "an empty line sets apart a resource with fields",
			plan: map[string]*deployplan.PlanEntry{
				"resources.jobs.a": {
					Action: deployplan.Create,
				},
				"resources.jobs.b": {
					Action: deployplan.Update,
					Changes: deployplan.Changes{
						"name":                  {Action: deployplan.Update, Old: 1, New: 2},
						"email_notifications":   {Action: deployplan.Skip, Reason: "empty", Remote: map[string]any{}},
						"tasks[task_key='t'].x": {Action: deployplan.Skip, Reason: "backend_default", Remote: 1},
					},
				},
				"resources.jobs.c": {
					Action: deployplan.Update,
					Changes: deployplan.Changes{
						"name": {Action: deployplan.Update, Old: 1, New: 2},
					},
				},
				"resources.jobs.d": {
					Action: deployplan.Delete,
				},
				"resources.jobs.e": {
					Action: deployplan.Create,
				},
			},
			want: `<bold-green>create</> <bold>jobs.a</>

<bold>update</> <bold>jobs.b</>
  <yellow>~</> <faint>name:</> 1<faint> → </>2

<bold>update</> <bold>jobs.c</>
  <yellow>~</> <faint>name:</> 1<faint> → </>2

<bold-red>delete</> <bold>jobs.d</>
<bold-green>create</> <bold>jobs.e</>
`,
		},
		{
			name: "an update without a field to show",
			plan: map[string]*deployplan.PlanEntry{
				"resources.jobs.a": {
					Action: deployplan.Update,
					Changes: deployplan.Changes{
						"timeout_seconds": {Action: deployplan.Skip, Reason: "empty", Remote: 0},
					},
				},
			},
			want: "<bold>update</> <bold>jobs.a</>\n",
		},
		{
			name: "nested fields",
			plan: map[string]*deployplan.PlanEntry{
				"resources.jobs.etl": {
					Action: deployplan.Update,
					Changes: deployplan.Changes{
						"max_concurrent_runs": {Action: deployplan.Update, Old: 1, New: 4},
						"tasks[task_key='ingest'].for_each_task.task.new_cluster.autoscale.max_workers":               {Action: deployplan.Update, Old: 4, New: 8},
						"tasks[task_key='ingest'].for_each_task.task.new_cluster.spark_conf['spark.executor.memory']": {Action: deployplan.Update, Old: "4g", New: "8g"},
						"tasks[task_key='ingest'].for_each_task.concurrency":                                          {Action: deployplan.Update, Old: 2, New: 10},
						"tasks[task_key='ingest'].timeout_seconds":                                                    {Action: deployplan.Update, Old: 3600, New: 3600, Remote: 0},
						"tasks[task_key='transform'].libraries[0].whl":                                                {Action: deployplan.Update, Old: "dist/etl-0.1.0-py3-none-any.whl", New: "dist/etl-0.2.0-py3-none-any.whl"},
						"tags.team":  {Action: deployplan.Update, New: "data"},
						"tags.owner": {Action: deployplan.Update, Old: "alice"},
					},
				},
			},
			want: `<bold>update</> <bold>jobs.etl</>
  <yellow>~</> <faint>max_concurrent_runs:</> 1<faint> → </>4
  <yellow>~</> <faint>tags:</>
    <red>-</> <faint>owner:</> "alice"
    <green>+</> <faint>team:</> "data"
  <yellow>~</> <faint>tasks[task_key='ingest']:</>
    <yellow>~</> <faint>for_each_task:</>
      <yellow>~</> <faint>concurrency:</> 2<faint> → </>10
      <yellow>~</> <faint>task.new_cluster:</>
        <yellow>~</> <faint>autoscale.max_workers:</> 4<faint> → </>8
        <yellow>~</> <faint>spark_conf['spark.executor.memory']:</> "4g"<faint> → </>"8g"
    <yellow>~</> <faint>timeout_seconds:</> 3600 <gray>(remote: </>0<gray>)</>
  <yellow>~</> <faint>tasks[task_key='transform'].libraries[0].whl:</>
      <red>-</> "dist/etl-0.<bold-red>1</>.0-py3-none-any.whl"
      <green>+</> "dist/etl-0.<bold-green>2</>.0-py3-none-any.whl"
`,
		},
		{
			name: "recreate",
			plan: map[string]*deployplan.PlanEntry{
				"resources.pipelines.events": {
					Action: deployplan.Recreate,
					Changes: deployplan.Changes{
						"clusters[label='default'].autoscale.max_workers": {Action: deployplan.Update, Old: 4, New: 8},
						"storage": {Action: deployplan.Recreate, Reason: "immutable", Old: "dbfs:/a/events", New: "dbfs:/b/events"},
					},
				},
			},
			want: `<bold-red>recreate</> <bold>pipelines.events</>
  <yellow>~</> <faint>clusters[label='default'].autoscale.max_workers:</> 4<faint> → </>8
  <bold-red>~</> <faint>storage:</> "dbfs:/<bold-red>a</>/events"<faint> → </>"dbfs:/<bold-green>b</>/events" <gray>(forces recreate)</>
`,
		},
		{
			name: "resize",
			plan: map[string]*deployplan.PlanEntry{
				"resources.clusters.c": {
					Action: deployplan.Resize,
					Changes: deployplan.Changes{
						"autoscale.max_workers": {Action: deployplan.Resize, Old: 5, New: 6},
						"autoscale.min_workers": {Action: deployplan.Resize, Old: 3, New: 4},
					},
				},
			},
			want: `<bold>resize</> <bold>clusters.c</>
  <yellow>~</> <faint>autoscale:</>
    <yellow>~</> <faint>max_workers:</> 5<faint> → </>6
    <yellow>~</> <faint>min_workers:</> 3<faint> → </>4
`,
		},
		{
			name: "rename: the renamed resource and one that follows it with its own change; one that only follows it needs -v",
			plan: map[string]*deployplan.PlanEntry{
				"resources.catalogs.sales": {
					Action: deployplan.UpdateWithID,
					Changes: deployplan.Changes{
						"name": {Action: deployplan.UpdateWithID, Reason: "id_changes", Old: "sales_dev", New: "sales"},
					},
				},
				"resources.schemas.orders": {
					Action: deployplan.UpdateWithID,
					Changes: deployplan.Changes{
						"catalog_name": {Action: deployplan.UpdateWithID, Reason: deployplan.ReasonParentRenamed, Old: "sales_dev", New: "sales"},
						"name":         {Action: deployplan.UpdateWithID, Reason: "id_changes", Old: "orders", New: "orders_v2"},
						"schema_id":    {Action: deployplan.Skip, Reason: deployplan.ReasonInternalID, Old: "abc", Remote: "abc"},
					},
				},
				"resources.volumes.landing": {
					Action:    deployplan.UpdateWithID,
					StateOnly: true,
					Changes: deployplan.Changes{
						"catalog_name": {Action: deployplan.UpdateWithID, Reason: deployplan.ReasonParentRenamed, Old: "sales_dev", New: "sales"},
						"schema_name":  {Action: deployplan.UpdateWithID, Reason: deployplan.ReasonParentRenamed, Old: "orders", New: "orders_v2"},
					},
				},
			},
			want: `<bold>update</> <bold>catalogs.sales</>
  <yellow>~</> <faint>name:</> "sales<bold-red>_dev</>"<faint> → </>"sales" <gray>(changes ID)</>

<bold>update</> <bold>schemas.orders</>
  <yellow>~</> <faint>catalog_name:</> "sales<bold-red>_dev</>"<faint> → </>"sales" <gray>(parent renamed)</>
  <yellow>~</> <faint>name:</> "orders"<faint> → </>"orders<bold-green>_v2</>" <gray>(changes ID)</>
`,
		},
		{
			name: "entries that only change the state are left out",
			plan: map[string]*deployplan.PlanEntry{
				"resources.jobs.gone": {
					Action: deployplan.Delete,
					Gone:   true,
				},
				"resources.jobs.no_delete_call": {
					Action:    deployplan.Delete,
					StateOnly: true,
				},
				"resources.schemas.records_its_id": {
					Action:    deployplan.Update,
					StateOnly: true,
				},
			},
			want: "",
		},
		{
			name: "permissions and grants are resources of their own",
			plan: map[string]*deployplan.PlanEntry{
				"resources.jobs.etl": {
					Action: deployplan.Skip,
				},
				"resources.jobs.etl.permissions": {
					Action: deployplan.Update,
					Changes: deployplan.Changes{
						"[group_name='data-team']":           {Action: deployplan.Update, New: map[string]any{"group_name": "data-team", "level": "CAN_VIEW"}},
						"[user_name='a@example.test'].level": {Action: deployplan.Update, Old: "CAN_VIEW", New: "CAN_MANAGE"},
					},
				},
			},
			want: `<bold>update</> <bold>jobs.etl.permissions</>
  <green>+</> <faint>[group_name='data-team']:</>
      <green>+</> {group_name: "data-team", level: "CAN_VIEW"}
  <yellow>~</> <faint>[user_name='a@example.test'].level:</> "CAN_<bold-red>VIEW</>"<faint> → </>"CAN_<bold-green>MANAGE</>"
`,
		},
		{
			name: "a block that changed as a whole and a field inside it",
			plan: map[string]*deployplan.PlanEntry{
				"resources.jobs.a": {
					Action: deployplan.Update,
					Changes: deployplan.Changes{
						"schedule":             {Action: deployplan.Update, Old: map[string]any{"timezone_id": "UTC"}, New: map[string]any{"timezone_id": "Europe/Paris"}},
						"schedule.timezone_id": {Action: deployplan.Update, Old: "UTC", New: "Europe/Paris"},
					},
				},
			},
			want: `<bold>update</> <bold>jobs.a</>
  <yellow>~</> <faint>schedule:</> <gray>(remote: not set)</>
    <yellow>~</> <faint>timezone_id:</> "UTC"<faint> → </>"Europe/Paris"
`,
		},
		{
			name: "grants that changed as a whole list",
			plan: map[string]*deployplan.PlanEntry{
				"resources.schemas.s.grants": {
					Action: deployplan.Update,
					Changes: deployplan.Changes{
						"": {Action: deployplan.Update, Old: []any{"a"}, New: []any{"a"}, Remote: []any{}},
					},
				},
			},
			want: `<bold>update</> <bold>schemas.s.grants</>
  <yellow>~</> ["a"] <gray>(remote: </>[]<gray>)</>
`,
		},
		{
			name: "a reference from new_state replaces the placeholder",
			plan: map[string]*deployplan.PlanEntry{
				"resources.feature_specs.f.grants": {
					Action:   deployplan.UpdateWithID,
					NewState: &structvar.StructVarJSON{Refs: map[string]string{"full_name": "${resources.feature_specs.f.id}"}},
					Changes: deployplan.Changes{
						"full_name": {Action: deployplan.UpdateWithID, Old: "main.s.f", New: ""},
					},
				},
			},
			want: `<bold>update</> <bold>feature_specs.f.grants</>
  <yellow>~</> <faint>full_name:</> <gray>(changes ID)</>
      <red>-</> "main.s.f"
      <green>+</> "${resources.feature_specs.f.id}"
`,
		},
		{
			name: "a list that changed as a whole shows its changed elements below it",
			plan: map[string]*deployplan.PlanEntry{
				"resources.jobs.a": {
					Action: deployplan.Update,
					Changes: deployplan.Changes{
						"tasks": {
							Action: deployplan.Update,
							Old:    []any{map[string]any{"task_key": "a", "description": ""}},
							New:    []any{map[string]any{"task_key": "a", "description": "b"}},
						},
						"tasks[task_key='a'].description": {Action: deployplan.Update, Old: "", New: "b"},
					},
				},
			},
			want: `<bold>update</> <bold>jobs.a</>
  <yellow>~</> <faint>tasks:</> <gray>(remote: not set)</>
    <yellow>~</> <faint>[task_key='a'].description:</> ""<faint> → </>"b"
`,
		},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			lines, err := planLines(&deployplan.Plan{Plan: c.plan}, Fields)
			require.NoError(t, err)
			assert.Equal(t, c.want, markup(lines))
		})
	}
}

func TestPlanLinesError(t *testing.T) {
	plan := &deployplan.Plan{Plan: map[string]*deployplan.PlanEntry{
		"resources.jobs.a": {
			Action:  deployplan.Update,
			Changes: deployplan.Changes{"tasks[task_key='t'].x": {Action: deployplan.Update, New: make(chan int)}},
		},
	}}

	_, err := planLines(plan, Fields)

	assert.ErrorContains(t, err, "resources.jobs.a: tasks[task_key='t'].x: ")
}

func examplePlan() *deployplan.Plan {
	return &deployplan.Plan{Plan: map[string]*deployplan.PlanEntry{
		"resources.jobs.new": {
			Action: deployplan.Create,
		},
		"resources.jobs.etl": {
			Action: deployplan.Update,
			Changes: deployplan.Changes{
				"description": {Action: deployplan.Update, Old: "Nightly ETL", New: "Hourly ETL", Remote: "Daily ETL"},
				"tags.team":   {Action: deployplan.Update, New: "data"},
			},
		},
		"resources.pipelines.events": {
			Action: deployplan.Recreate,
			Changes: deployplan.Changes{
				"storage": {Action: deployplan.Recreate, Old: "dbfs:/a/events", New: "dbfs:/b/events"},
			},
		},
		"resources.volumes.landing": {
			Action: deployplan.UpdateWithID,
			Changes: deployplan.Changes{
				"name": {Action: deployplan.UpdateWithID, Old: "raw", New: "landing"},
			},
		},
		"resources.schemas.old": {
			Action: deployplan.Delete,
		},
	}}
}

const examplePlanText = `update jobs.etl
  ~ description: "Nightly ETL" → "Hourly ETL" (remote: "Daily ETL")
  + tags.team: "data"

create jobs.new

recreate pipelines.events
  ~ storage: "dbfs:/a/events" → "dbfs:/b/events" (forces recreate)

delete schemas.old

update volumes.landing
  ~ name: "raw" → "landing" (changes ID)
`

// Without colors the plan is the same text: nothing is told by color alone.
func TestRenderWithoutColor(t *testing.T) {
	ctx, _ := cmdio.SetupTest(t.Context(), cmdio.TestOptions{})
	var out bytes.Buffer

	shown, err := Render(ctx, &out, examplePlan(), Options{Detail: Fields})

	require.NoError(t, err)
	assert.True(t, shown)
	assert.Equal(t, examplePlanText, out.String())
}

// ansiToTags writes the colors of a terminal output as the tags of markup, so
// that the two can be compared.
func ansiToTags(t *testing.T, output string) string {
	names := map[string]string{"1": "bold", "2": "faint", "31": "red", "32": "green", "33": "yellow", "90": "gray"}
	styled := regexp.MustCompile(`((?:\x1b\[[1-9][0-9]*m)+)([^\x1b]*)(?:\x1b\[0m)+`)
	tagged := styled.ReplaceAllStringFunc(output, func(match string) string {
		groups := styled.FindStringSubmatch(match)
		var style []string
		for _, code := range regexp.MustCompile(`[0-9]+`).FindAllString(groups[1], -1) {
			require.Contains(t, names, code)
			style = append(style, names[code])
		}
		return "<" + strings.Join(style, "-") + ">" + groups[2] + "</>"
	})
	require.NotContains(t, tagged, "\x1b")
	return tagged
}

// On a terminal, every span comes out in the color of its style.
func TestRenderWithColor(t *testing.T) {
	ctx, _ := cmdio.SetupTest(t.Context(), cmdio.TestOptions{PromptSupported: true})
	require.NotEqual(t, "x", cmdio.Red(ctx, "x"))
	lines, err := planLines(examplePlan(), Fields)
	require.NoError(t, err)
	var out bytes.Buffer

	shown, err := Render(ctx, &out, examplePlan(), Options{Detail: Fields})

	require.NoError(t, err)
	assert.True(t, shown)
	assert.Equal(t, markup(lines), ansiToTags(t, out.String()))
	assert.Contains(t, out.String(), cmdio.Bold(ctx, cmdio.Red(ctx, "recreate")))
}

func TestRenderNothing(t *testing.T) {
	ctx, _ := cmdio.SetupTest(t.Context(), cmdio.TestOptions{})
	var out bytes.Buffer

	shown, err := Render(ctx, &out, &deployplan.Plan{Plan: map[string]*deployplan.PlanEntry{
		"resources.jobs.a": {Action: deployplan.Skip},
	}}, Options{Detail: Fields})

	require.NoError(t, err)
	assert.False(t, shown)
	assert.Empty(t, out.String())
}

// Every style has a color of its own, so that a style added later cannot fall
// back to plain text unnoticed.
func TestPaintStyles(t *testing.T) {
	ctx, _ := cmdio.SetupTest(t.Context(), cmdio.TestOptions{PromptSupported: true})
	seen := map[string]style{}
	for s := range styleNames {
		painted := paint(ctx, span{"x", s})
		assert.NotEqual(t, "x", painted, styleNames[s])
		assert.NotContains(t, seen, painted, styleNames[s])
		seen[painted] = s
	}
	assert.Equal(t, "x", paint(ctx, span{"x", styleNone}))
	assert.Len(t, styleNames, int(styleBoldRed))
}

// With -q, the plan shows one line per resource, as before the fields were
// shown: entries that only change the state are left out.
func TestRenderResources(t *testing.T) {
	ctx, _ := cmdio.SetupTest(t.Context(), cmdio.TestOptions{})
	plan := examplePlan()
	plan.Plan["resources.schemas.rekeyed"] = &deployplan.PlanEntry{
		Action:    deployplan.UpdateWithID,
		StateOnly: true,
		Changes: deployplan.Changes{
			"catalog_name": {Action: deployplan.UpdateWithID, Reason: deployplan.ReasonParentRenamed, Old: "a", New: "b"},
		},
	}
	var out bytes.Buffer

	shown, err := Render(ctx, &out, plan, Options{Detail: Resources})

	require.NoError(t, err)
	assert.True(t, shown)
	assert.Equal(t, `update jobs.etl
create jobs.new
recreate pipelines.events
delete schemas.old
update volumes.landing
`, out.String())
}

// With -v, the plan also shows the changes it skips and the reason for each
// action, including resources that do not change.
func TestPlanLinesSkippedFields(t *testing.T) {
	plan := &deployplan.Plan{Plan: map[string]*deployplan.PlanEntry{
		"resources.jobs.etl": {
			Action: deployplan.Update,
			Changes: deployplan.Changes{
				"description":         {Action: deployplan.Update, Old: "a", New: "b"},
				"email_notifications": {Action: deployplan.Skip, Reason: "empty", Remote: map[string]any{}},
				"timeout_seconds":     {Action: deployplan.Skip, Reason: "backend_default", Remote: 0},
				"name":                {Action: deployplan.Skip, Reason: deployplan.ReasonRemoteAlreadySet, Old: "old", New: "new", Remote: "new"},
			},
		},
		"resources.jobs.same": {
			Action: deployplan.Skip,
			Changes: deployplan.Changes{
				"tags": {Action: deployplan.Skip, Reason: "empty", Remote: map[string]any{}},
			},
		},
		"resources.jobs.untouched": {
			Action: deployplan.Skip,
		},
		"resources.pipelines.events": {
			Action: deployplan.Recreate,
			Changes: deployplan.Changes{
				"storage": {Action: deployplan.Recreate, Reason: "immutable", Old: "dbfs:/a/events", New: "dbfs:/b/events"},
			},
		},
		"resources.volumes.v": {
			Action: deployplan.UpdateWithID,
			Changes: deployplan.Changes{
				"catalog_name": {Action: deployplan.UpdateWithID, Reason: deployplan.ReasonParentRenamed, Old: "dev", New: "prod"},
			},
		},
		"resources.volumes.w": {
			Action:    deployplan.UpdateWithID,
			StateOnly: true,
			Changes: deployplan.Changes{
				"catalog_name": {Action: deployplan.UpdateWithID, Reason: deployplan.ReasonParentRenamed, Old: "dev", New: "prod"},
			},
		},
	}}

	lines, err := planLines(plan, SkippedFields)

	require.NoError(t, err)
	assert.Equal(t, `<bold>update</> <bold>jobs.etl</>
  <yellow>~</> <faint>description:</> "a"<faint> → </>"b"
<faint>    email_notifications:</> <gray>(remote: </><faint>{}</><gray>, skipped: empty)</>
<faint>    name:</> <faint>"old" → "new"</> <gray>(skipped: remote_already_set)</>
<faint>    timeout_seconds:</> <gray>(remote: </><faint>0</><gray>, skipped: backend_default)</>

<faint>skip</> <bold>jobs.same</>
<faint>    tags:</> <gray>(remote: </><faint>{}</><gray>, skipped: empty)</>

<bold-red>recreate</> <bold>pipelines.events</>
  <bold-red>~</> <faint>storage:</> "dbfs:/<bold-red>a</>/events"<faint> → </>"dbfs:/<bold-green>b</>/events" <gray>(reason: immutable, forces recreate)</>

<bold>update</> <bold>volumes.v</>
  <yellow>~</> <faint>catalog_name:</> "dev"<faint> → </>"prod" <gray>(parent renamed)</>

<faint>update volumes.w</> <gray>(state only)</>
  <yellow>~</> <faint>catalog_name:</> "dev"<faint> → </>"prod" <gray>(parent renamed)</>
`, markup(lines))

	// Without -v, none of it is shown.
	lines, err = planLines(plan, Fields)
	require.NoError(t, err)
	assert.NotContains(t, markup(lines), "skip")
	assert.NotContains(t, markup(lines), "reason")
}

// When the config and the workspace both changed a long value since the last
// deploy, the old, the new and the remote value are cut at the same places:
// the old value shows what the config changes, the remote one what deploy
// overwrites in the workspace.
func TestFieldLinesConfigAndRemoteChanged(t *testing.T) {
	base := "Loads raw order events from the landing volume, deduplicates them by order_id, joins them with the customer dimension and writes the result to the sales.orders table every night at 02:00 UTC."
	hourly := strings.Replace(base, "every night at 02:00 UTC", "every hour", 1)
	cases := []struct {
		name   string
		old    any
		new    any
		remote any
		want   string
	}{
		{
			name:   "edits in different places",
			old:    base,
			new:    hourly,
			remote: strings.Replace(base, "order_id", "customer_id", 1),
			want: `  <yellow>~</> <faint>f:</>
      <red>-</> "<gray>…</> deduplicates them by order_id, joins them with <gray>…</> table every <bold-red>night at 02:00 UTC</>."
      <green>+</> "<gray>…</> deduplicates them by order_id, joins them with <gray>…</> table every <bold-green>hour</>."
      <gray>@</> "<gray>…</> deduplicates them by <bold-red>custom</>er_id, joins them with <gray>…</> table every <bold-red>night at 02:00 UTC</>."
`,
		},
		{
			name:   "edits in the same place",
			old:    base,
			new:    hourly,
			remote: strings.Replace(base, "every night at 02:00 UTC", "every day", 1),
			want: `  <yellow>~</> <faint>f:</>
      <red>-</> "<gray>…</> table every <bold-red>night at 02:00 UTC</>."
      <green>+</> "<gray>…</> table every <bold-green>hour</>."
      <gray>@</> "<gray>…</> table every <bold-red>day</>."
`,
		},
		{
			name:   "a remote value unlike the config is shown whole",
			old:    base,
			new:    strings.Replace(base, "every night", "every day", 1),
			remote: "Managed in the workspace, do not edit.",
			want: `  <yellow>~</> <faint>f:</>
      <red>-</> "<gray>…</> table every <bold-red>night</> at 02:00 UTC."
      <green>+</> "<gray>…</> table every <bold-green>day</> at 02:00 UTC."
      <gray>@</> "Managed in the workspace, do not edit."
`,
		},
		{
			name:   "short values are shown whole",
			old:    "Nightly ETL",
			new:    "Hourly ETL",
			remote: "Daily ETL",
			want: `  <yellow>~</> <faint>f:</> "<bold-red>Night</>ly ETL"<faint> → </>"<bold-green>Hour</>ly ETL" <gray>(remote: </>"<bold-red>Dai</>ly ETL"<gray>)</>
`,
		},
		{
			name:   "objects are cut like strings",
			old:    map[string]any{"description": base, "env": "prod"},
			new:    map[string]any{"description": hourly, "env": "prod"},
			remote: map[string]any{"description": base, "env": "staging"},
			want: `  <yellow>~</> <faint>f:</>
      <red>-</> <gray>…</> table every <bold-red>night at 02:00 UTC</>.", env: "prod"}
      <green>+</> <gray>…</> table every <bold-green>hour</>.", env: "prod"}
      <gray>@</> <gray>…</> table every <bold-red>night at 02:00 UTC</>.", env: "<bold-red>staging</>"}
`,
		},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			change := &deployplan.ChangeDesc{Action: deployplan.Update, Old: c.old, New: c.new, Remote: c.remote}
			lines, err := fieldLines("  ", "f", change, fieldOptions{})
			require.NoError(t, err)
			assert.Equal(t, c.want, markup(lines))
		})
	}
}

func TestIsHidden(t *testing.T) {
	for _, name := range []string{
		"openai_api_key_plaintext",
		"config.served_entities[0].external_model.openai_config.openai_api_key_plaintext",
		"token_plaintext",
		"plaintext",
		"api_key.plaintext",
		"providers[0].client_secret.plaintext",
		"password",
		"docker_image.basic_auth.password",
		"log_analytics_primary_key",
		"cluster_log_conf.log_analytics_info.log_analytics_primary_key",
	} {
		assert.True(t, isHidden(name), name)
	}
	for _, name := range []string{
		"openai_api_key",
		"token",
		"secret",
		"primary_key",
		"plaintext_suffix",
		"description",
		"api_key_name",
	} {
		assert.False(t, isHidden(name), name)
	}
}

// Every field of the bundle schema whose description says it holds a
// credential in plain text, or that is a password, is hidden. A field added
// to the schema later fails this test until isHidden covers it.
func TestHiddenFieldsCoverSchema(t *testing.T) {
	data, err := os.ReadFile("../../schema/jsonschema.json")
	require.NoError(t, err)
	var schema any
	require.NoError(t, json.Unmarshal(data, &schema))

	credential := regexp.MustCompile(`(?i)plaintext|password|primary key for the azure log analytics`)
	reference := regexp.MustCompile(`(?i)secret key reference|reference your|name of|header name`)
	found := 0
	var walk func(v any)
	walk = func(v any) {
		switch v := v.(type) {
		case map[string]any:
			if props, ok := v["properties"].(map[string]any); ok {
				for name, prop := range props {
					p, _ := prop.(map[string]any)
					description, _ := p["description"].(string)
					first := firstSentence(description)
					// A block that holds a credential prints it under its own
					// key, which writeFlow hides; only string fields hold one.
					holds := credential.MatchString(name) || credential.MatchString(first)
					if holds && isString(p) && !reference.MatchString(first) {
						found++
						assert.True(t, isHidden(name), "%s: %s", name, firstSentence(description))
					}
				}
			}
			for _, child := range v {
				walk(child)
			}
		case []any:
			for _, child := range v {
				walk(child)
			}
		}
	}
	walk(schema)
	assert.Positive(t, found)
}

// isString reports whether a property of the bundle schema is a string.
func isString(prop map[string]any) bool {
	return prop["$ref"] == "#/$defs/string"
}

func firstSentence(s string) string {
	if before, _, ok := strings.Cut(s, "."); ok {
		return before
	}
	return s
}

// Lists and objects are compared entry by entry. These cases pin how a change
// reads, in particular for items that share text, like these addresses.
func TestFieldLinesLists(t *testing.T) {
	team := func(names ...string) []any {
		items := make([]any, len(names))
		for i, name := range names {
			items[i] = "team-" + name + "@example.com"
		}
		return items
	}
	twelve := []string{"finance", "sales", "marketing", "support", "platform", "security", "legal", "data", "ops", "research", "design", "infra"}
	with := func(names []string, edit func([]string) []string) []string {
		return edit(slices.Clone(names))
	}

	cases := []struct {
		name   string
		change deployplan.ChangeDesc
		want   string
	}{
		{
			name: "an item inserted in the middle of items that share text",
			change: deployplan.ChangeDesc{
				Action: deployplan.Update,
				Old:    team("platform", "security", "legal"),
				New:    team("platform", "security", "compliance", "legal"),
			},
			want: "  <yellow>~</> <faint>f:</>\n      <red>-</> [\"team-platform@example.com\", \"team-security@example.com\", \"team-legal@example.com\"]\n      <green>+</> [\"team-platform@example.com\", \"team-security@example.com\", <bold-green>\"team-compliance@example.com\"</>, \"team-legal@example.com\"]\n",
		},
		{
			name: "an item removed in the middle",
			change: deployplan.ChangeDesc{
				Action: deployplan.Update,
				Old:    team("platform", "security", "compliance", "legal"),
				New:    team("platform", "security", "legal"),
			},
			want: "  <yellow>~</> <faint>f:</>\n      <red>-</> [\"team-platform@example.com\", \"team-security@example.com\", <bold-red>\"team-compliance@example.com\"</>, \"team-legal@example.com\"]\n      <green>+</> [\"team-platform@example.com\", \"team-security@example.com\", \"team-legal@example.com\"]\n",
		},
		{
			name: "an item appended",
			change: deployplan.ChangeDesc{
				Action: deployplan.Update,
				Old:    team("platform", "security"),
				New:    team("platform", "security", "legal"),
			},
			want: "  <yellow>~</> <faint>f:</>\n      <red>-</> [\"team-platform@example.com\", \"team-security@example.com\"]\n      <green>+</> [\"team-platform@example.com\", \"team-security@example.com\", <bold-green>\"team-legal@example.com\"</>]\n",
		},
		{
			name: "an item prepended",
			change: deployplan.ChangeDesc{
				Action: deployplan.Update,
				Old:    team("security", "legal"),
				New:    team("platform", "security", "legal"),
			},
			want: "  <yellow>~</> <faint>f:</>\n      <red>-</> [\"team-security@example.com\", \"team-legal@example.com\"]\n      <green>+</> [<bold-green>\"team-platform@example.com\"</>, \"team-security@example.com\", \"team-legal@example.com\"]\n",
		},
		{
			name: "an item replaced by a similar one",
			change: deployplan.ChangeDesc{
				Action: deployplan.Update,
				Old:    team("platform", "security", "legal"),
				New:    team("platform", "secops", "legal"),
			},
			want: "  <yellow>~</> <faint>f:</>\n      <red>-</> [\"team-platform@example.com\", \"team-sec<bold-red>urity</>@example.com\", \"team-legal@example.com\"]\n      <green>+</> [\"team-platform@example.com\", \"team-sec<bold-green>ops</>@example.com\", \"team-legal@example.com\"]\n",
		},
		{
			name: "an item replaced by an unrelated one",
			change: deployplan.ChangeDesc{
				Action: deployplan.Update,
				Old:    []any{"sql", "files.files", "dashboards"},
				New:    []any{"sql", "iam.access-control:read", "dashboards"},
			},
			want: "  <yellow>~</> <faint>f:</>\n      <red>-</> [\"sql\", <bold-red>\"files.files\"</>, \"dashboards\"]\n      <green>+</> [\"sql\", <bold-green>\"iam.access-control:read\"</>, \"dashboards\"]\n",
		},
		{
			name: "two items swapped",
			change: deployplan.ChangeDesc{
				Action: deployplan.Update,
				Old:    team("platform", "security", "legal"),
				New:    team("platform", "legal", "security"),
			},
			want: "  <yellow>~</> <faint>f:</>\n      <red>-</> [\"team-platform@example.com\", \"team-security@example.com\", <bold-red>\"team-legal@example.com\"</>]\n      <green>+</> [\"team-platform@example.com\", <bold-green>\"team-legal@example.com\"</>, \"team-security@example.com\"]\n",
		},
		{
			name: "a duplicate item added",
			change: deployplan.ChangeDesc{
				Action: deployplan.Update,
				Old:    team("platform", "security"),
				New:    team("platform", "security", "security"),
			},
			want: "  <yellow>~</> <faint>f:</>\n      <red>-</> [\"team-platform@example.com\", \"team-security@example.com\"]\n      <green>+</> [\"team-platform@example.com\", \"team-security@example.com\", <bold-green>\"team-security@example.com\"</>]\n",
		},
		{
			name: "numbers",
			change: deployplan.ChangeDesc{
				Action: deployplan.Update,
				Old:    []any{1, 2, 3},
				New:    []any{1, 2, 4},
			},
			want: "  <yellow>~</> <faint>f:</> [1, 2, <bold-red>3</>]<faint> → </>[1, 2, <bold-green>4</>]\n",
		},
		{
			name: "items with a comma inside",
			change: deployplan.ChangeDesc{
				Action: deployplan.Update,
				Old:    []any{"a, b", "c"},
				New:    []any{"a", "b, c"},
			},
			want: "  <yellow>~</> <faint>f:</> [\"a, b\", \"c\"]<faint> → </>[\"a\", \"b, c\"]\n",
		},
		{
			name: "from empty to one item",
			change: deployplan.ChangeDesc{
				Action: deployplan.Update,
				Old:    []any{},
				New:    team("security"),
			},
			want: "  <yellow>~</> <faint>f:</> []<faint> → </>[\"team-security@example.com\"]\n",
		},
		{
			name: "from one item to empty",
			change: deployplan.ChangeDesc{
				Action: deployplan.Update,
				Old:    team("security"),
				New:    []any{},
			},
			want: "  <yellow>~</> <faint>f:</> [\"team-security@example.com\"]<faint> → </>[]\n",
		},
		{
			name: "a long list changed at the start",
			change: deployplan.ChangeDesc{
				Action: deployplan.Update,
				Old:    team(twelve...),
				New:    team(with(twelve, func(n []string) []string { n[0] = "accounting"; return n })...),
			},
			want: "  <yellow>~</> <faint>f:</>\n      <red>-</> [\"team-<bold-red>finance</>@example.com\", \"team-sales@example.com\", <gray>…</>]\n      <green>+</> [\"team-<bold-green>accounting</>@example.com\", \"team-sales@example.com\", <gray>…</>]\n",
		},
		{
			name: "a long list changed at the end",
			change: deployplan.ChangeDesc{
				Action: deployplan.Update,
				Old:    team(twelve...),
				New:    team(append(slices.Clone(twelve), "oncall")...),
			},
			want: "  <yellow>~</> <faint>f:</>\n      <red>-</> [<gray>…</>, \"team-infra@example.com\"]\n      <green>+</> [<gray>…</>, \"team-infra@example.com\", <bold-green>\"team-oncall@example.com\"</>]\n",
		},
		{
			name: "a long list with two changes far apart",
			change: deployplan.ChangeDesc{
				Action: deployplan.Update,
				Old:    team(twelve...),
				New:    team(with(twelve, func(n []string) []string { n[1] = "presales"; n[10] = "ux"; return n })...),
			},
			want: "  <yellow>~</> <faint>f:</>\n      <red>-</> [\"team-finance@example.com\", \"team-sales@example.com\", \"team-marketing@example.com\", <gray>…</>, \"team-research@example.com\", \"team-<bold-red>design</>@example.com\", \"team-infra@example.com\"]\n      <green>+</> [\"team-finance@example.com\", \"team-<bold-green>pre</>sales@example.com\", \"team-marketing@example.com\", <gray>…</>, \"team-research@example.com\", \"team-<bold-green>ux</>@example.com\", \"team-infra@example.com\"]\n",
		},
		{
			name: "a list of objects with a field changed in one item",
			change: deployplan.ChangeDesc{
				Action: deployplan.Update,
				Old:    []any{map[string]any{"task_key": "ingest", "timeout_seconds": 600}, map[string]any{"task_key": "report", "timeout_seconds": 600}},
				New:    []any{map[string]any{"task_key": "ingest", "timeout_seconds": 600}, map[string]any{"task_key": "report", "timeout_seconds": 3600}},
			},
			want: "  <yellow>~</> <faint>f:</>\n      <red>-</> [{task_key: \"ingest\", timeout_seconds: 600}, {task_key: \"report\", timeout_seconds: <bold-red>600</>}]\n      <green>+</> [{task_key: \"ingest\", timeout_seconds: 600}, {task_key: \"report\", timeout_seconds: <bold-green>3600</>}]\n",
		},
		{
			name: "an object with a key added",
			change: deployplan.ChangeDesc{
				Action: deployplan.Update,
				Old:    map[string]any{"a": 1},
				New:    map[string]any{"a": 1, "b": 2},
			},
			want: "  <yellow>~</> <faint>f:</> {a: 1}<faint> → </>{a: 1, <bold-green>b: 2</>}\n",
		},
		{
			name: "an object with a string value edited",
			change: deployplan.ChangeDesc{
				Action: deployplan.Update,
				Old:    map[string]any{"notebook_path": "/Workspace/Shared/etl", "source": "WORKSPACE"},
				New:    map[string]any{"notebook_path": "/Workspace/Shared/etl_v2", "source": "WORKSPACE"},
			},
			want: "  <yellow>~</> <faint>f:</>\n      <red>-</> {notebook_path: \"/Workspace/Shared/etl\", source: \"WORKSPACE\"}\n      <green>+</> {notebook_path: \"/Workspace/Shared/etl<bold-green>_v2</>\", source: \"WORKSPACE\"}\n",
		},
		{
			name: "a long object is cut around the key that changed",
			change: deployplan.ChangeDesc{
				Action: deployplan.Update,
				Old:    map[string]any{"a": "alpha", "b": "bravo", "c": "charlie", "d": "delta", "e": "echo", "f": "foxtrot", "g": "golf", "h": "hotel"},
				New:    map[string]any{"a": "alpha", "b": "bravo", "c": "charlie", "d": "DELTA", "e": "echo", "f": "foxtrot", "g": "golf", "h": "hotel"},
			},
			want: "  <yellow>~</> <faint>f:</>\n      <red>-</> {<gray>…</>, c: \"charlie\", d: <bold-red>\"delta\"</>, e: \"echo\", <gray>…</>}\n      <green>+</> {<gray>…</>, c: \"charlie\", d: <bold-green>\"DELTA\"</>, e: \"echo\", <gray>…</>}\n",
		},
		{
			name: "the workspace has one more item than the config",
			change: deployplan.ChangeDesc{
				Action: deployplan.Update,
				Old:    team(twelve...),
				New:    team(twelve...),
				Remote: team(append(slices.Clone(twelve[:6]), append([]string{"oncall"}, twelve[6:]...)...)...),
			},
			want: "  <yellow>~</> <faint>f:</>\n      = [<gray>…</>, \"team-security@example.com\", \"team-legal@example.com\", <gray>…</>]\n      <gray>@</> [<gray>…</>, \"team-security@example.com\", <bold-red>\"team-oncall@example.com\"</>, \"team-legal@example.com\", <gray>…</>]\n",
		},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			lines, err := fieldLines("  ", "f", &c.change, fieldOptions{})
			require.NoError(t, err)
			assert.Equal(t, c.want, markup(lines))
		})
	}
}
