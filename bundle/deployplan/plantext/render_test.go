package plantext

import (
	"bytes"
	"encoding/json"
	"os"
	"regexp"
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
			want: "  <yellow>~</> <faint>f:</> \"<bold-red>Night</>ly ETL for sales data\"<faint> → </>\"<bold-green>Hour</>ly ETL for sales <bold-green>and returns </>data\"\n",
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
			name: "objects are compared as printed",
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
			want: "  <yellow>~</> <faint>f:</> false <gray>(remote: </>false<gray>)</>\n",
		},
		{
			name: "added object",
			change: deployplan.ChangeDesc{
				Action: deployplan.Update,
				New:    map[string]any{"level": "CAN_VIEW", "group_name": "data-team"},
			},
			want: "  <green>+</> <faint>f:</> {group_name: \"data-team\", level: \"CAN_VIEW\"}\n",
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
			want: "  <yellow>~</> <faint>f:</>\n      = 3600\n      <gray>@</> 0\n",
		},
		{
			name: "config unchanged, removed in the remote",
			change: deployplan.ChangeDesc{
				Action: deployplan.Update,
				Old:    "UTC",
				New:    "UTC",
			},
			want: "  <green>+</> <faint>f:</>\n      = \"UTC\"\n      <gray>@</> <gray>not set</>\n",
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
			want: "  <yellow>~</> <faint>f:</> 2<faint> → </>3 <gray>(remote: </>3<gray>)</>\n",
		},
		{
			name: "a list unchanged in the config, with an item added in the workspace",
			change: deployplan.ChangeDesc{
				Action: deployplan.Update,
				Old:    []any{"sql", "files.files"},
				New:    []any{"sql", "files.files"},
				Remote: []any{"sql", "files.files", "jobs"},
			},
			want: "  <yellow>~</> <faint>f:</>\n      = [\"sql\", \"files.files\"]\n      <gray>@</> [\"sql\", \"files.files\"<bold-red>, \"jobs\"</>]\n",
		},
		{
			name: "a long list is cut around the item that differs",
			change: deployplan.ChangeDesc{
				Action: deployplan.Update,
				Old:    []any{"team-finance", "team-sales", "team-marketing", "team-support", "team-platform", "team-security", "team-legal", "team-data", "team-ops", "team-research"},
				New:    []any{"team-finance", "team-sales", "team-marketing", "team-support", "team-platform", "team-compliance", "team-legal", "team-data", "team-ops", "team-research"},
				Remote: []any{"team-finance", "team-sales", "team-marketing", "team-support", "team-platform", "team-security", "team-legal", "team-data", "team-ops", "team-research", "team-oncall"},
			},
			want: "  <yellow>~</> <faint>f:</>\n      <red>-</> <gray>…</> \"team-platform\", \"team-<bold-red>security</>\", \"team-legal\", <gray>…</> \"team-research\"]\n      <green>+</> <gray>…</> \"team-platform\", \"team-<bold-green>compliance</>\", \"team-legal\", <gray>…</> \"team-research\"]\n      <gray>@</> <gray>…</> \"team-platform\", \"team-<bold-red>security</>\", \"team-legal\", <gray>…</> \"team-research\"<bold-red>, \"team-oncall\"</>]\n",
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
			want: "  <bold-red>~</> <faint>f:</> <gray>(forces recreate)</>\n      = \"MANAGED\"\n      <gray>@</> \"EXTERNAL\"\n",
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
			name: "a line over the width puts the values below the name",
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
			want: "  <yellow>~</> <faint>f:</> \"main.fspec.myspec\"<faint> → </>\"${resources.feature_specs.my_feature_spec.id}\" <gray>(changes ID)</>\n",
		},
		{
			name: "a reference inside a string",
			change: deployplan.ChangeDesc{
				Action: deployplan.Update,
				Old:    "refers to main.referent",
				New:    "refers to ${resources.schemas.referent.id}",
			},
			ref:  "refers to ${resources.schemas.referent.id}",
			want: "  <yellow>~</> <faint>f:</> \"refers to main.referent\"<faint> → </>\"refers to ${resources.schemas.referent.id}\"\n",
		},
		{
			name: "a remote digest of the content is not a remote change",
			change: deployplan.ChangeDesc{
				Action: deployplan.Update,
				Old:    `{"pages":[{"displayName":"Page 1"}]}`,
				New:    `{"pages":[{"displayName":"Page One"}]}`,
				Remote: "sha256:" + strings.Repeat("0123456789abcdef", 4),
			},
			want: "  <yellow>~</> <faint>f:</> \"{\\\"pages\\\":[{\\\"displayName\\\":\\\"Page <bold-red>1</>\\\"}]}\"<faint> → </>\"{\\\"pages\\\":[{\\\"displayName\\\":\\\"Page <bold-green>One</>\\\"}]}\"\n",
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
			want: "  <red>-</> [{principal: \"a\", privileges: [\"SELECT\"]}]\n  <green>+</> [{principal: \"a\", privileges: [\"SELECT\"<bold-green>, \"MODIFY\"</>]}]\n  <gray>@</> []\n",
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
			lines, err := fieldLines("  ", name, &c.change, fieldOptions{ref: c.ref, hasFieldsBelow: c.hasFieldsBelow, width: DefaultWidth})
			require.NoError(t, err)
			assert.Equal(t, c.want, markup(lines))
		})
	}
}

func TestFieldLinesWidth(t *testing.T) {
	change := &deployplan.ChangeDesc{Action: deployplan.Update, Old: 1, New: 2}
	// "~ name: 1 → 2" is the name and 9 more characters.
	fits := strings.Repeat("n", DefaultWidth-9)

	lines, err := fieldLines("", fits, change, fieldOptions{width: DefaultWidth})
	require.NoError(t, err)
	require.Len(t, lines, 1)
	assert.Equal(t, DefaultWidth, lines[0].width())

	lines, err = fieldLines("", fits+"n", change, fieldOptions{width: DefaultWidth})
	require.NoError(t, err)
	assert.Len(t, lines, 3)
}

func TestFieldLinesError(t *testing.T) {
	_, err := fieldLines("", "f", &deployplan.ChangeDesc{Action: deployplan.Update, New: make(chan int)}, fieldOptions{width: DefaultWidth})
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
    <yellow>~</> <faint>timeout_seconds:</>
        = 3600
        <gray>@</> 0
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
  <green>+</> <faint>[group_name='data-team']:</> {group_name: "data-team", level: "CAN_VIEW"}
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
  = ["a"]
  <gray>@</> []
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
  <yellow>~</> <faint>full_name:</> "main.s.f"<faint> → </>"${resources.feature_specs.f.id}" <gray>(changes ID)</>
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
			lines, err := planLines(&deployplan.Plan{Plan: c.plan}, Fields, DefaultWidth)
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

	_, err := planLines(plan, Fields, DefaultWidth)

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
	lines, err := planLines(examplePlan(), Fields, DefaultWidth)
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

// On a terminal, the plan is laid out for its width.
func TestRenderWidth(t *testing.T) {
	ctx, _ := cmdio.SetupTest(t.Context(), cmdio.TestOptions{})
	plan := &deployplan.Plan{Plan: map[string]*deployplan.PlanEntry{
		"resources.jobs.a": {
			Action: deployplan.Update,
			Changes: deployplan.Changes{
				"description": {Action: deployplan.Update, Old: strings.Repeat("a", 40), New: strings.Repeat("b", 40)},
			},
		},
	}}
	one := "update jobs.a\n  ~ description: \"" + strings.Repeat("a", 40) + "\" → \"" + strings.Repeat("b", 40) + "\"\n"
	stacked := "update jobs.a\n  ~ description:\n      - \"" + strings.Repeat("a", 40) + "\"\n      + \"" + strings.Repeat("b", 40) + "\"\n"

	cases := []struct {
		width int
		want  string
	}{
		// The line is 104 characters wide.
		{width: 0, want: stacked},
		{width: 120, want: one},
		{width: 104, want: one},
		{width: 103, want: stacked},
	}
	for _, c := range cases {
		var out bytes.Buffer
		_, err := Render(ctx, &out, plan, Options{Detail: Fields, Width: c.width})
		require.NoError(t, err)
		assert.Equal(t, c.want, out.String(), "width %d", c.width)
	}
}

// Wide characters take two terminal cells, so a line of CJK text is laid out
// by its cells, not its characters.
func TestRenderWidthWideCharacters(t *testing.T) {
	ctx, _ := cmdio.SetupTest(t.Context(), cmdio.TestOptions{})
	was, now := strings.Repeat("日", 20), strings.Repeat("月", 20)
	plan := &deployplan.Plan{Plan: map[string]*deployplan.PlanEntry{
		"resources.jobs.a": {
			Action: deployplan.Update,
			Changes: deployplan.Changes{
				"description": {Action: deployplan.Update, Old: was, New: now},
			},
		},
	}}
	one := "update jobs.a\n  ~ description: \"" + was + "\" → \"" + now + "\"\n"
	stacked := "update jobs.a\n  ~ description:\n      - \"" + was + "\"\n      + \"" + now + "\"\n"

	cases := []struct {
		width int
		want  string
	}{
		// The line has 64 characters and takes 104 cells.
		{width: 80, want: stacked},
		{width: 103, want: stacked},
		{width: 104, want: one},
	}
	for _, c := range cases {
		var out bytes.Buffer
		_, err := Render(ctx, &out, plan, Options{Detail: Fields, Width: c.width})
		require.NoError(t, err)
		assert.Equal(t, c.want, out.String(), "width %d", c.width)
	}
}

// A terminal narrower than MinWidth is laid out as one of MinWidth: a field
// that fits in MinWidth columns stays on one line, however narrow the terminal.
func TestRenderMinWidth(t *testing.T) {
	ctx, _ := cmdio.SetupTest(t.Context(), cmdio.TestOptions{})
	plan := &deployplan.Plan{Plan: map[string]*deployplan.PlanEntry{
		"resources.jobs.a": {
			Action: deployplan.Update,
			Changes: deployplan.Changes{
				"description": {Action: deployplan.Update, Old: strings.Repeat("a", 18), New: strings.Repeat("b", 18)},
			},
		},
	}}
	one := "update jobs.a\n  ~ description: \"" + strings.Repeat("a", 18) + "\" → \"" + strings.Repeat("b", 18) + "\"\n"
	require.Len(t, []rune(strings.Split(one, "\n")[1]), MinWidth)

	for _, width := range []int{1, 10, 57, MinWidth} {
		var out bytes.Buffer
		_, err := Render(ctx, &out, plan, Options{Detail: Fields, Width: width})
		require.NoError(t, err)
		assert.Equal(t, one, out.String(), "width %d", width)
	}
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

	lines, err := planLines(plan, SkippedFields, DefaultWidth)

	require.NoError(t, err)
	assert.Equal(t, `<bold>update</> <bold>jobs.etl</>
  <yellow>~</> <faint>description:</> "a"<faint> → </>"b"
<faint>    email_notifications:</> <gray>(remote: </><faint>{}</><gray>, skipped: empty)</>
<faint>    name:</> <faint>"old" → "new"</> <gray>(remote: </><faint>"new"</><gray>, skipped: remote_already_set)</>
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
	lines, err = planLines(plan, Fields, DefaultWidth)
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
			want: `  <yellow>~</> <faint>f:</> "<gray>…</> table every <bold-red>night at 02:00 UTC</>."<faint> → </>"<gray>…</> table every <bold-green>hour</>." <gray>(remote: </>"<gray>…</> table every <bold-red>day</>."<gray>)</>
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
			lines, err := fieldLines("  ", "f", change, fieldOptions{width: DefaultWidth})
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
