package plantext

import (
	"bytes"
	"strings"
	"testing"

	"github.com/databricks/cli/bundle/deployplan"
	"github.com/databricks/cli/libs/cmdio"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

var styleNames = map[style]string{
	styleFaint:      "faint",
	styleDim:        "dim",
	styleBold:       "bold",
	styleGreen:      "green",
	styleYellow:     "yellow",
	styleRed:        "red",
	styleBoldGreen:  "bold-green",
	styleBoldYellow: "bold-yellow",
	styleBoldRed:    "bold-red",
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
		change         deployplan.ChangeDesc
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
			want: "<faint>  f:</> <red>1</><faint> → </><green>4</>\n",
		},
		{
			name: "numbers are not compared digit by digit",
			change: deployplan.ChangeDesc{
				Action: deployplan.Update,
				Old:    1000,
				New:    10000,
			},
			want: "<faint>  f:</> <red>1000</><faint> → </><green>10000</>\n",
		},
		{
			name: "boolean",
			change: deployplan.ChangeDesc{
				Action: deployplan.Update,
				Old:    true,
				New:    false,
			},
			want: "<faint>  f:</> <red>true</><faint> → </><green>false</>\n",
		},
		{
			name: "string with text added",
			change: deployplan.ChangeDesc{
				Action: deployplan.Update,
				Old:    "dbfs:/storage",
				New:    "dbfs:/storage_v2",
			},
			want: "<faint>  f:</> \"dbfs:/storage\"<faint> → </>\"dbfs:/storage<bold-green>_v2</>\"\n",
		},
		{
			name: "string with text removed and added",
			change: deployplan.ChangeDesc{
				Action: deployplan.Update,
				Old:    "Nightly ETL for sales data",
				New:    "Hourly ETL for sales and returns data",
			},
			want: "<faint>  f:</> \"<bold-red>Night</>ly ETL for sales data\"<faint> → </>\"<bold-green>Hour</>ly ETL for sales <bold-green>and returns </>data\"\n",
		},
		{
			name: "unrelated strings are colored whole, quotes included",
			change: deployplan.ChangeDesc{
				Action: deployplan.Update,
				Old:    "LEGACY",
				New:    "ENHANCED",
			},
			want: "<faint>  f:</> <red>\"LEGACY\"</><faint> → </><green>\"ENHANCED\"</>\n",
		},
		{
			name: "empty string to a value",
			change: deployplan.ChangeDesc{
				Action: deployplan.Update,
				Old:    "",
				New:    "prod",
			},
			want: "<faint>  f:</> <red>\"\"</><faint> → </><green>\"prod\"</>\n",
		},
		{
			name: "string to number",
			change: deployplan.ChangeDesc{
				Action: deployplan.Update,
				Old:    "10",
				New:    10,
			},
			want: "<faint>  f:</> <red>\"10\"</><faint> → </><green>10</>\n",
		},
		{
			name: "a differing part is escaped like the string",
			change: deployplan.ChangeDesc{
				Action: deployplan.Update,
				Old:    "SELECT *\nFROM a",
				New:    "SELECT *\nFROM \"b\"",
			},
			want: "<faint>  f:</> \"SELECT *\\nFROM <bold-red>a</>\"<faint> → </>\"SELECT *\\nFROM <bold-green>\\\"b\\\"</>\"\n",
		},
		{
			name: "characters outside ASCII",
			change: deployplan.ChangeDesc{
				Action: deployplan.Update,
				Old:    "données brutes",
				New:    "données nettes",
			},
			want: "<faint>  f:</> \"données <bold-red>bru</>tes\"<faint> → </>\"données <bold-green>net</>tes\"\n",
		},
		{
			name: "objects are compared as printed",
			change: deployplan.ChangeDesc{
				Action: deployplan.Update,
				Old:    map[string]any{"package": "requests", "repo": "https://pypi.org/simple"},
				New:    map[string]any{"package": "requests", "repo": "https://example.test/simple"},
			},
			want: "<faint>  f:</>\n      {package: \"requests\", repo: \"https://<bold-red>pypi.org</>/simple\"}\n    <faint>→ </>{package: \"requests\", repo: \"https://<bold-green>example.test</>/simple\"}\n",
		},
		{
			name: "list to object",
			change: deployplan.ChangeDesc{
				Action: deployplan.Update,
				Old:    []any{"a"},
				New:    map[string]any{"a": 1},
			},
			want: "<faint>  f:</> <red>[\"a\"]</><faint> → </><green>{a: 1}</>\n",
		},
		{
			name: "added",
			change: deployplan.ChangeDesc{
				Action: deployplan.Update,
				New:    "data",
			},
			want: "<faint>  f:</> <green>\"data\"</> <dim>(added)</>\n",
		},
		{
			name: "added, already set in the remote",
			change: deployplan.ChangeDesc{
				Action: deployplan.Update,
				New:    false,
				Remote: false,
			},
			want: "<faint>  f:</> <green>false</> <dim>(added, remote: false)</>\n",
		},
		{
			name: "added object",
			change: deployplan.ChangeDesc{
				Action: deployplan.Update,
				New:    map[string]any{"level": "CAN_VIEW", "group_name": "data-team"},
			},
			want: "<faint>  f:</> <green>{group_name: \"data-team\", level: \"CAN_VIEW\"}</> <dim>(added)</>\n",
		},
		{
			name: "removed",
			change: deployplan.ChangeDesc{
				Action: deployplan.Update,
				Old:    "200",
				Remote: "200",
			},
			want: "<faint>  f:</> <red>\"200\"</> <dim>(removed)</>\n",
		},
		{
			name: "removed, changed in the remote",
			change: deployplan.ChangeDesc{
				Action: deployplan.Update,
				Old:    "200",
				Remote: "400",
			},
			want: "<faint>  f:</> <red>\"200\"</> <dim>(removed, remote: \"400\")</>\n",
		},
		{
			name: "removed, an input-only field has no remote value",
			change: deployplan.ChangeDesc{
				Action: deployplan.Update,
				Old:    "200",
			},
			want: "<faint>  f:</> <red>\"200\"</> <dim>(removed)</>\n",
		},
		{
			name: "set only in the remote",
			change: deployplan.ChangeDesc{
				Action: deployplan.Update,
				Remote: "new_value",
			},
			want: "<faint>  f:</> <dim>(remote: \"new_value\")</>\n",
		},
		{
			name: "config unchanged, remote changed",
			change: deployplan.ChangeDesc{
				Action: deployplan.Update,
				Old:    3600,
				New:    3600,
				Remote: 0,
			},
			want: "<faint>  f:</> 3600<faint> → </>3600 <dim>(remote: 0)</>\n",
		},
		{
			name: "config unchanged, removed in the remote",
			change: deployplan.ChangeDesc{
				Action: deployplan.Update,
				Old:    "UTC",
				New:    "UTC",
			},
			want: "<faint>  f:</> \"UTC\"<faint> → </>\"UTC\" <dim>(remote: not set)</>\n",
		},
		{
			name: "config changed and remote changed",
			change: deployplan.ChangeDesc{
				Action: deployplan.Update,
				Old:    "SPOT",
				New:    "SPOT_WITH_FALLBACK",
				Remote: "ON_DEMAND",
			},
			want: "<faint>  f:</> \"SPOT\"<faint> → </>\"SPOT<bold-green>_WITH_FALLBACK</>\" <dim>(remote: \"ON_DEMAND\")</>\n",
		},
		{
			name: "config changed, an input-only field has no remote value",
			change: deployplan.ChangeDesc{
				Action: deployplan.Update,
				Old:    2,
				New:    3,
			},
			want: "<faint>  f:</> <red>2</><faint> → </><green>3</>\n",
		},
		{
			name: "config changed, remote already has the new value",
			change: deployplan.ChangeDesc{
				Action: deployplan.Update,
				Old:    2,
				New:    3,
				Remote: 3,
			},
			want: "<faint>  f:</> <red>2</><faint> → </><green>3</> <dim>(remote: 3)</>\n",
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
			want: "<bold-red>  f:</> \"dbfs:/pipelines/events\"<faint> → </>\"dbfs:/pipelines/events<bold-green>_v2</>\"    <bold-red>forces recreate</>\n",
		},
		{
			name: "forces recreate, with a note",
			change: deployplan.ChangeDesc{
				Action: deployplan.Recreate,
				Old:    "MANAGED",
				New:    "MANAGED",
				Remote: "EXTERNAL",
			},
			want: "<bold-red>  f:</> \"MANAGED\"<faint> → </>\"MANAGED\" <dim>(remote: \"EXTERNAL\")</>    <bold-red>forces recreate</>\n",
		},
		{
			name: "changes the ID",
			change: deployplan.ChangeDesc{
				Action: deployplan.UpdateWithID,
				Reason: "id_changes",
				Old:    "raw_files",
				New:    "landing_files",
			},
			want: "<bold-yellow>  f:</> \"<bold-red>raw</>_files\"<faint> → </>\"<bold-green>landing</>_files\"    <bold-yellow>changes ID</>\n",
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
			want: "<faint>  f:</> \"sales<bold-red>_dev</>\"<faint> → </>\"sales\" <dim>(parent renamed)</>\n",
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
			want: "<faint>  f:</> \"sales<bold-red>_dev</>\"<faint> → </>\"sales\" <dim>(parent renamed, remote: \"other\")</>\n",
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
			want: "<faint>  f:</> <red>3</><faint> → </><green>4</>\n",
		},
		{
			name: "a line over the width puts the values below the name",
			change: deployplan.ChangeDesc{
				Action: deployplan.Update,
				Old:    "./notebook.py",
				New:    "/Workspace/Users/someone@example.test/.bundle/task-source/default/files/notebook",
			},
			want: "<faint>  f:</>\n      \"<bold-red>.</>/notebook<bold-red>.py</>\"\n    <faint>→ </>\"<bold-green>/Workspace/Users/someone@example.test/.bundle/task-source/default/files</>/notebook\"\n",
		},
		{
			name: "long text keeps what is around each difference",
			change: deployplan.ChangeDesc{
				Action: deployplan.Update,
				Old:    longOld,
				New:    longNew,
			},
			want: "<faint>  f:</>\n      \"<dim>…</> deduplicates them by <bold-red>order</>_id, joins them with <dim>…</> table every <bold-red>night at 02:00 UTC</>. Owned by the data <dim>…</>\"\n    <faint>→ </>\"<dim>…</> deduplicates them by <bold-green>event</>_id, joins them with <dim>…</> table every <bold-green>hour</>. Owned by the data <dim>…</>\"\n",
		},
		{
			name: "long text changed only in the remote keeps what is around the difference",
			change: deployplan.ChangeDesc{
				Action: deployplan.Update,
				Old:    longNew,
				New:    longNew,
				Remote: longOld,
			},
			want: "<faint>  f:</>\n      \"<dim>…</> deduplicates them by event_id, joins them with <dim>…</> table every hour. Owned by the data <dim>…</>\"\n    <faint>→ </>\"<dim>…</> deduplicates them by event_id, joins them with <dim>…</> table every hour. Owned by the data <dim>…</>\"\n      <dim>(remote: \"… deduplicates them by order_id, joins them with … table every night at 02:00 UTC. Owned by the data …\")</>\n",
		},
		{
			name: "a long value shown whole is cut",
			change: deployplan.ChangeDesc{
				Action: deployplan.Update,
				New:    strings.Repeat("0123456789", 20),
			},
			want: "<faint>  f:</> <green>\"" + strings.Repeat("0123456789", 15) + "0123456…\"</> <dim>(added)</>\n",
		},
		{
			name: "a long differing part is cut",
			change: deployplan.ChangeDesc{
				Action: deployplan.Update,
				Old:    strings.Repeat("The quick brown fox jumps over the lazy dog. ", 5) + strings.Repeat("a", 200) + ". The end.",
				New:    strings.Repeat("The quick brown fox jumps over the lazy dog. ", 5) + strings.Repeat("b", 200) + ". The end.",
			},
			want: "<faint>  f:</>\n      \"<dim>…</> over the lazy dog. <bold-red>" + strings.Repeat("a", 159) + "…</>. The end.\"\n    <faint>→ </>\"<dim>…</> over the lazy dog. <bold-green>" + strings.Repeat("b", 159) + "…</>. The end.\"\n",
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
			want: "<faint>  f:</>\n      \"SELECT <bold-red>a FROM t WHERE " + strings.Repeat("x = 1 AND ", 14) + "x = …</> AND x = 1 AND x = 1 <dim>…</>\"\n    <faint>→ </>\"SELECT <bold-green>b FROM t WHERE " + strings.Repeat("x = 1 AND ", 14) + "x = …</> AND x = 1 AND x = 1 <dim>…</>\"\n",
		},
		{
			name: "a block that changed as a whole shows only its notes",
			change: deployplan.ChangeDesc{
				Action: deployplan.Update,
				Old:    map[string]any{"timezone_id": "UTC"},
				New:    map[string]any{"timezone_id": "America/New_York"},
			},
			hasFieldsBelow: true,
			want:           "<faint>  f:</> <dim>(remote: not set)</>\n",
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
			want:           "<faint>  f:</>\n",
		},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			lines, err := fieldLines("  ", "f", &c.change, c.hasFieldsBelow)
			require.NoError(t, err)
			assert.Equal(t, c.want, markup(lines))
		})
	}
}

func TestFieldLinesWidth(t *testing.T) {
	change := &deployplan.ChangeDesc{Action: deployplan.Update, Old: 1, New: 2}
	// "name: 1 → 2" is the name and 7 more characters.
	fits := strings.Repeat("n", maxLineWidth-7)

	lines, err := fieldLines("", fits, change, false)
	require.NoError(t, err)
	require.Len(t, lines, 1)
	assert.Equal(t, maxLineWidth, lines[0].width())

	lines, err = fieldLines("", fits+"n", change, false)
	require.NoError(t, err)
	assert.Len(t, lines, 3)
}

func TestFieldLinesError(t *testing.T) {
	_, err := fieldLines("", "f", &deployplan.ChangeDesc{Action: deployplan.Update, New: make(chan int)}, false)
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
			want: `<green>create</> <bold>jobs.new</>
<red>delete</> <bold>schemas.old</>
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
			want: `<green>create</> <bold>jobs.a</>

<yellow>update</> <bold>jobs.b</>
<faint>  name:</> <red>1</><faint> → </><green>2</>

<yellow>update</> <bold>jobs.c</>
<faint>  name:</> <red>1</><faint> → </><green>2</>

<red>delete</> <bold>jobs.d</>
<green>create</> <bold>jobs.e</>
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
			want: "<yellow>update</> <bold>jobs.a</>\n",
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
			want: `<yellow>update</> <bold>jobs.etl</>
<faint>  max_concurrent_runs:</> <red>1</><faint> → </><green>4</>
<faint>  tags:</>
<faint>    owner:</> <red>"alice"</> <dim>(removed)</>
<faint>    team:</> <green>"data"</> <dim>(added)</>
<faint>  tasks[task_key='ingest']:</>
<faint>    for_each_task:</>
<faint>      concurrency:</> <red>2</><faint> → </><green>10</>
<faint>      task.new_cluster:</>
<faint>        autoscale.max_workers:</> <red>4</><faint> → </><green>8</>
<faint>        spark_conf['spark.executor.memory']:</> <red>"4g"</><faint> → </><green>"8g"</>
<faint>    timeout_seconds:</> 3600<faint> → </>3600 <dim>(remote: 0)</>
<faint>  tasks[task_key='transform'].libraries[0].whl:</>
      "dist/etl-0.<bold-red>1</>.0-py3-none-any.whl"
    <faint>→ </>"dist/etl-0.<bold-green>2</>.0-py3-none-any.whl"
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
<faint>  clusters[label='default'].autoscale.max_workers:</> <red>4</><faint> → </><green>8</>
<bold-red>  storage:</> "dbfs:/<bold-red>a</>/events"<faint> → </>"dbfs:/<bold-green>b</>/events"    <bold-red>forces recreate</>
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
			want: `<yellow>resize</> <bold>clusters.c</>
<faint>  autoscale:</>
<faint>    max_workers:</> <red>5</><faint> → </><green>6</>
<faint>    min_workers:</> <red>3</><faint> → </><green>4</>
`,
		},
		{
			name: "rename: the renamed resource, one that follows it with its own change, and one that only follows it",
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
			want: `<yellow>update</> <bold>catalogs.sales</>
<bold-yellow>  name:</> "sales<bold-red>_dev</>"<faint> → </>"sales"    <bold-yellow>changes ID</>

<yellow>update</> <bold>schemas.orders</>
<faint>  catalog_name:</> "sales<bold-red>_dev</>"<faint> → </>"sales" <dim>(parent renamed)</>
<bold-yellow>  name:</> "orders"<faint> → </>"orders<bold-green>_v2</>"    <bold-yellow>changes ID</>

<faint>update volumes.landing</> <dim>(state only)</>
<faint>  catalog_name:</> "sales<bold-red>_dev</>"<faint> → </>"sales" <dim>(parent renamed)</>
<faint>  schema_name:</> "orders"<faint> → </>"orders<bold-green>_v2</>" <dim>(parent renamed)</>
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
			want: `<yellow>update</> <bold>jobs.etl.permissions</>
<faint>  [group_name='data-team']:</> <green>{group_name: "data-team", level: "CAN_VIEW"}</> <dim>(added)</>
<faint>  [user_name='a@example.test'].level:</> "CAN_<bold-red>VIEW</>"<faint> → </>"CAN_<bold-green>MANAGE</>"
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
			want: `<yellow>update</> <bold>jobs.a</>
<faint>  schedule:</> <dim>(remote: not set)</>
<faint>    timezone_id:</> <red>"UTC"</><faint> → </><green>"Europe/Paris"</>
`,
		},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			lines, err := planLines(&deployplan.Plan{Plan: c.plan})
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

	_, err := planLines(plan)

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
  description: "Nightly ETL" → "Hourly ETL" (remote: "Daily ETL")
  tags.team: "data" (added)

create jobs.new

recreate pipelines.events
  storage: "dbfs:/a/events" → "dbfs:/b/events"    forces recreate

delete schemas.old

update volumes.landing
  name: "raw" → "landing"    changes ID
`

// Without colors the plan is the same text: nothing is told by color alone.
func TestRenderWithoutColor(t *testing.T) {
	ctx, _ := cmdio.SetupTest(t.Context(), cmdio.TestOptions{})
	var out bytes.Buffer

	shown, err := Render(ctx, &out, examplePlan())

	require.NoError(t, err)
	assert.True(t, shown)
	assert.Equal(t, examplePlanText, out.String())
}

func TestRenderWithColor(t *testing.T) {
	ctx, _ := cmdio.SetupTest(t.Context(), cmdio.TestOptions{PromptSupported: true})
	require.NotEqual(t, "x", cmdio.Red(ctx, "x"))
	var out bytes.Buffer

	shown, err := Render(ctx, &out, examplePlan())

	require.NoError(t, err)
	assert.True(t, shown)
	want := cmdio.Yellow(ctx, "update") + " " + cmdio.Bold(ctx, "jobs.etl") + "\n" +
		cmdio.Faint(ctx, "  description:") + ` "` + cmdio.Bold(ctx, cmdio.Red(ctx, "Night")) + `ly ETL"` + cmdio.Faint(ctx, " → ") +
		`"` + cmdio.Bold(ctx, cmdio.Green(ctx, "Hour")) + `ly ETL" ` + cmdio.HiBlack(ctx, `(remote: "Daily ETL")`) + "\n" +
		cmdio.Faint(ctx, "  tags.team:") + " " + cmdio.Green(ctx, `"data"`) + " " + cmdio.HiBlack(ctx, "(added)") + "\n" +
		"\n" +
		cmdio.Green(ctx, "create") + " " + cmdio.Bold(ctx, "jobs.new") + "\n" +
		"\n" +
		cmdio.Bold(ctx, cmdio.Red(ctx, "recreate")) + " " + cmdio.Bold(ctx, "pipelines.events") + "\n" +
		cmdio.Bold(ctx, cmdio.Red(ctx, "  storage:")) + ` "dbfs:/` + cmdio.Bold(ctx, cmdio.Red(ctx, "a")) + `/events"` + cmdio.Faint(ctx, " → ") +
		`"dbfs:/` + cmdio.Bold(ctx, cmdio.Green(ctx, "b")) + `/events"    ` + cmdio.Bold(ctx, cmdio.Red(ctx, "forces recreate")) + "\n" +
		"\n" +
		cmdio.Red(ctx, "delete") + " " + cmdio.Bold(ctx, "schemas.old") + "\n" +
		"\n" +
		cmdio.Yellow(ctx, "update") + " " + cmdio.Bold(ctx, "volumes.landing") + "\n" +
		cmdio.Bold(ctx, cmdio.Yellow(ctx, "  name:")) + " " + cmdio.Red(ctx, `"raw"`) + cmdio.Faint(ctx, " → ") + cmdio.Green(ctx, `"landing"`) +
		"    " + cmdio.Bold(ctx, cmdio.Yellow(ctx, "changes ID")) + "\n"
	assert.Equal(t, want, out.String())
}

func TestRenderNothing(t *testing.T) {
	ctx, _ := cmdio.SetupTest(t.Context(), cmdio.TestOptions{})
	var out bytes.Buffer

	shown, err := Render(ctx, &out, &deployplan.Plan{Plan: map[string]*deployplan.PlanEntry{
		"resources.jobs.a": {Action: deployplan.Skip},
	}})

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
