package engine

import (
	"os"
	"path/filepath"
	"slices"
	"testing"

	"github.com/databricks/cli/bundle/config"
	"github.com/databricks/cli/bundle/spec/rt"
	"github.com/databricks/cli/libs/diag"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// loadText loads a bundle whose root file is text, to the end of the initialize slice.
func loadText(t *testing.T, text string) (*config.Root, *Meta, Diagnostics) {
	dir := t.TempDir()
	require.NoError(t, os.WriteFile(filepath.Join(dir, "databricks.yml"), []byte(text), 0o644))
	return LoadAt(t.Context(), dir, StageInit, Inputs{Target: "default", User: testUser})
}

// refDiags are the summaries of the diagnostics of the reference kernel with a severity.
func refDiags(ds Diagnostics, sev diag.Severity) []string {
	var out []string
	for _, d := range ds {
		if d.Severity == sev && isRefRule(d.Rule.Line) {
			out = append(out, d.Summary)
		}
	}
	return out
}

func isRefRule(line int) bool {
	return line == refRuleCycle || line == refRuleRounds || line == refRuleUnknown
}

const refBundleHead = "bundle:\n  name: refs\nworkspace:\n  host: https://acme.test\n"

func TestRefsStringChain(t *testing.T) {
	cfg, _, ds := loadText(t, refBundleHead+`
variables:
  a:
    default: ${var.b}-${bundle.name}
  b:
    default: v
  n:
    default: 7
resources:
  jobs:
    j:
      name: ${var.a} $${var.a} ${var.n} [${bundle.git.origin_url}]
      description: ${resources.jobs.j.id} ${foo.bar}
      tags:
        k: ${variables.b.value}
`)
	assert.Empty(t, refDiags(ds, diag.Error))
	j := cfg.Resources.Jobs["j"]
	// an escaped reference stays; an unset known field is its zero value (X7)
	assert.Equal(t, "v-refs $${var.a} 7 []", j.Name)
	// a deploy-time reference and a root that is not resolved stay as written
	assert.Equal(t, "${resources.jobs.j.id} ${foo.bar}", j.Description)
	assert.Equal(t, "v", j.Tags["k"])
	assert.Equal(t, "v-refs", cfg.Variables["a"].Value)
}

func TestRefsWholeValueScalars(t *testing.T) {
	cfg, _, ds := loadText(t, refBundleHead+`
variables:
  n:
    default: 3
  on:
    default: true
  text:
    default: "5"
  ratio:
    default: 0.5
resources:
  jobs:
    j:
      max_concurrent_runs: ${var.n}
      timeout_seconds: ${var.text}
      tasks:
        - task_key: t
          disable_auto_optimization: ${var.on}
          new_cluster:
            num_workers: ${var.n}
            autoscale:
              min_workers: ${resources.jobs.j.id}
            azure_attributes:
              spot_bid_max_price: ${var.ratio}
`)
	assert.Empty(t, refDiags(ds, diag.Error))
	j := cfg.Resources.Jobs["j"]
	assert.Equal(t, 3, j.MaxConcurrentRuns)
	// a string that parses fits an int field, as in a file
	assert.Equal(t, 5, j.TimeoutSeconds)
	require.Len(t, j.Tasks, 1)
	assert.True(t, j.Tasks[0].DisableAutoOptimization)
	assert.Equal(t, 3, j.Tasks[0].NewCluster.NumWorkers)
	assert.InDelta(t, 0.5, j.Tasks[0].NewCluster.AzureAttributes.SpotBidMaxPrice, 0)
	// a deploy-time reference in an int field stays pending
	assert.Equal(t, 0, j.Tasks[0].NewCluster.Autoscale.MinWorkers)
}

func TestRefsWholeValueContainers(t *testing.T) {
	cfg, meta, ds := loadText(t, refBundleHead+`
variables:
  node:
    default: n1
  cluster:
    type: complex
    default:
      node_type_id: ${var.node}
      num_workers: 2
      spark_conf:
        a: b
  libs:
    type: complex
    default:
      - jar: /a.jar
      - whl: /b.whl
  conf:
    type: complex
    default:
      x: "1"
resources:
  jobs:
    j:
      tags: ${var.conf}
      tasks:
        - task_key: t ${var.cluster.node_type_id} ${var.libs[1].whl}
          new_cluster: ${var.cluster}
          libraries: ${var.libs}
`)
	assert.Empty(t, refDiags(ds, diag.Error))
	j := cfg.Resources.Jobs["j"]
	assert.Equal(t, map[string]string{"x": "1"}, j.Tags)
	require.Len(t, j.Tasks, 1)
	task := j.Tasks[0]
	assert.Equal(t, "t n1 /b.whl", task.TaskKey)
	require.NotNil(t, task.NewCluster)
	// the reference inside the variable's value resolves in the next round, at its new place
	assert.Equal(t, "n1", task.NewCluster.NodeTypeId)
	assert.Equal(t, 2, task.NewCluster.NumWorkers)
	assert.Equal(t, map[string]string{"a": "b"}, task.NewCluster.SparkConf)
	require.Len(t, task.Libraries, 2)
	assert.Equal(t, "/a.jar", task.Libraries[0].Jar)
	assert.Equal(t, "/b.whl", task.Libraries[1].Whl)
	// the variable's own value is resolved too, and not shared with the copy in the job
	assert.Equal(t, "n1", cfg.Variables["cluster"].Value.(map[string]any)["node_type_id"])
	// the substituted object is located at the reference
	tm := meta.Root.ResourcesMeta.JobsMeta["j"].TasksMeta[0]
	assert.Equal(t, tm.F[fTask_NewCluster].Pos(meta), tm.NewClusterMeta.Self.Pos(meta))
	assert.NotZero(t, tm.NewClusterMeta.Self.Pos(meta).Line)
}

func TestRefsValueOfWrongKind(t *testing.T) {
	cfg, _, ds := loadText(t, refBundleHead+`
variables:
  word:
    default: abc
resources:
  jobs:
    j:
      timeout_seconds: ${var.word}
`)
	assert.Equal(t, 0, cfg.Resources.Jobs["j"].TimeoutSeconds)
	var got []string
	for _, d := range ds {
		if d.Rule.Line == refRuleNormalize {
			got = append(got, d.Summary+" at "+d.Paths[0].String())
		}
	}
	// Go's normalizer says the same at the same path, after the substitution (X8)
	assert.Equal(t, []string{`cannot parse "abc" as an integer at resources.jobs.j.timeout_seconds`}, got)
}

func TestRefsErrors(t *testing.T) {
	cases := []struct {
		name    string
		text    string
		summary string
		detail  string
	}{
		{
			name:    "typo of a variable",
			text:    "variables:\n  host:\n    default: h\nresources:\n  jobs:\n    j:\n      name: ${var.hst}\n",
			summary: "reference does not exist: ${var.hst}",
			detail:  "did you mean:\n  ${var.host}",
		},
		{
			name:    "typo near two variables",
			text:    "variables:\n  host:\n    default: h\n  hosts:\n    default: h\nresources:\n  jobs:\n    j:\n      name: ${var.hst}\n",
			summary: "reference does not exist: ${var.hst}",
			detail:  "did you mean one of:\n  ${var.host}\n  ${var.hosts}",
		},
		{
			name:    "typo of a workspace field",
			text:    "resources:\n  jobs:\n    j:\n      name: ${workspace.stot_path}\n",
			summary: "reference does not exist: ${workspace.stot_path}",
			detail:  "did you mean one of:\n  ${workspace.root_path}\n  ${workspace.state_path}",
		},
		{
			name:    "typo inside a complex variable",
			text:    "variables:\n  cluster:\n    type: complex\n    default:\n      spark_version: v\nresources:\n  jobs:\n    j:\n      name: ${var.cluster.spark_versio}\n",
			summary: "reference does not exist: ${var.cluster.spark_versio}",
			detail:  "did you mean:\n  ${var.cluster.spark_version}",
		},
		{
			name:    "no near name",
			text:    "resources:\n  jobs:\n    j:\n      name: ${var.nothing}\n",
			summary: "reference does not exist: ${var.nothing}",
		},
		{
			name:    "a key below a string",
			text:    "variables:\n  catalog:\n    default: c\nresources:\n  jobs:\n    j:\n      name: ${var.catalog.name}\n",
			summary: `expected a map to index "variables.catalog.value.name", found string`,
		},
		{
			name:    "cycle",
			text:    "variables:\n  a:\n    default: ${var.b}\n  b:\n    default: ${var.a}\n",
			summary: "cycle detected in field resolution: variables.a.default -> var.b -> var.a -> var.b",
		},
		{
			name:    "a field that refers to itself",
			text:    "resources:\n  jobs:\n    j:\n      name: x\nvariables:\n  a:\n    default: ${variables.a.default}\n",
			summary: "cycle detected in field resolution: variables.a.default -> variables.a.default",
		},
		{
			name:    "a map inside a string",
			text:    "variables:\n  m:\n    type: complex\n    default:\n      k: v\nresources:\n  jobs:\n    j:\n      name: x ${var.m}\n",
			summary: "cannot interpolate non-primitive value of type map into string",
		},
		{
			// Go resolves the fields outside resources first, so their error is the one reported
			name:    "outside resources first",
			text:    "variables:\n  z:\n    default: ${var.nope}\nresources:\n  jobs:\n    j:\n      name: ${var.other}\n",
			summary: "reference does not exist: ${var.nope}",
		},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			_, _, ds := loadText(t, refBundleHead+c.text)
			var got []Diagnostic
			for _, d := range ds {
				if d.Severity == diag.Error && isRefRule(d.Rule.Line) {
					got = append(got, d)
				}
			}
			require.Len(t, got, 1)
			assert.Equal(t, c.summary, got[0].Summary)
			assert.Equal(t, c.detail, got[0].Detail)
			// Go's error has no location and no path
			assert.Empty(t, got[0].Locations)
			assert.Empty(t, got[0].Paths)
		})
	}
}

func TestRefsIndexPastTheEndStays(t *testing.T) {
	cfg, _, ds := loadText(t, refBundleHead+`
variables:
  c:
    type: complex
    default:
      l: [a]
resources:
  jobs:
    j:
      name: ${var.c.l[0]}
      description: ${var.c.l[5]}
`)
	assert.Empty(t, refDiags(ds, diag.Error))
	assert.Equal(t, "a", cfg.Resources.Jobs["j"].Name)
	assert.Equal(t, "${var.c.l[5]}", cfg.Resources.Jobs["j"].Description)
}

func TestRefsTooDeep(t *testing.T) {
	_, _, ds := loadText(t, refBundleHead+`
variables:
  a:
    default:
      hello: ${var.b}
  b:
    default:
      hello: ${var.a}
`)
	assert.Empty(t, refDiags(ds, diag.Error))
	assert.Equal(t, []string{"Variables references are too deep, stopping resolution after 11 rounds. Unresolved variables may remain."}, refDiags(ds, diag.Warning))
}

func TestRefsNoneSeen(t *testing.T) {
	_, meta, _ := loadText(t, refBundleHead+"resources:\n  jobs:\n    j:\n      name: plain $ {x}\n")
	assert.False(t, meta.RefSeen)
	_, meta, _ = loadText(t, refBundleHead+"resources:\n  jobs:\n    j:\n      name: ${bundle.name}\n")
	assert.True(t, meta.RefSeen)
	_, meta, _ = loadText(t, refBundleHead+"variables:\n  m:\n    default:\n      k: ${bundle.name}\n")
	assert.True(t, meta.RefSeen)
}

// A reference names a value that a node later in the order makes: the lookup runs that node first.
func TestRefsOrderOnDemand(t *testing.T) {
	cfg, _, ds := loadText(t, refBundleHead+`
variables:
  p:
    default: ${workspace.state_path}/x
workspace:
  file_path: ${var.p}/files
`)
	assert.Empty(t, refDiags(ds, diag.Error))
	assert.Equal(t, "/Workspace/Users/steve@example.com/.bundle/refs/default/state", cfg.Workspace.StatePath)
	assert.Equal(t, "/Workspace/Users/steve@example.com/.bundle/refs/default/state/x/files", cfg.Workspace.FilePath)
}

// The rules after the rounds read resolved values: the mode comes from a variable, and the
// development defaults follow from it.
func TestRefsOrderLateRulesReadResolved(t *testing.T) {
	cfg, _, ds := loadText(t, refBundleHead+`
variables:
  m:
    default: development
  n:
    default: job
targets:
  default:
    mode: ${var.m}
resources:
  jobs:
    j:
      name: ${var.n}
`)
	assert.Empty(t, refDiags(ds, diag.Error))
	assert.Equal(t, config.Development, cfg.Bundle.Mode)
	assert.Equal(t, "[dev steve] job", cfg.Resources.Jobs["j"].Name)
}

// A rewrite of a value that references name runs on the text as written, as Go's mutators before
// its resolution do: a workspace path that starts with a reference gets no /Workspace prefix
// (prepend_workspace_prefix.go), and one that starts with a slash gets it.
func TestRefsOrderRewriteOnTextAsWritten(t *testing.T) {
	cfg, _, _ := loadText(t, refBundleHead+`
variables:
  root:
    default: /Users/${workspace.current_user.userName}
workspace:
  root_path: ${var.root}/a
  state_path: /Users/${workspace.current_user.userName}/state
`)
	assert.Equal(t, "/Users/steve@example.com/a", cfg.Workspace.RootPath)
	assert.Equal(t, "/Workspace/Users/steve@example.com/state", cfg.Workspace.StatePath)
}

// A whole-value reference to a map in a string position: Go's normalizer warns and drops the value.
func TestRefsContainerInStringPosition(t *testing.T) {
	cfg, meta, ds := loadText(t, refBundleHead+`
variables:
  bad:
    type: complex
    default:
      k: v
resources:
  jobs:
    j:
      description: ${var.bad}
      tags:
        keep: x
        gone: ${var.bad}
      email_notifications:
        on_failure:
          - ${var.bad}
          - ok@example.test
          - ${var.bad}
`)
	j := cfg.Resources.Jobs["j"]
	assert.Empty(t, j.Description)
	assert.Equal(t, map[string]string{"keep": "x"}, j.Tags)
	assert.Equal(t, []string{"ok@example.test"}, j.EmailNotifications.OnFailure)
	jm := meta.Root.ResourcesMeta.JobsMeta["j"]
	assert.Len(t, jm.TagsMeta, 1)
	var got []string
	for _, d := range ds {
		if d.Rule.Line == refRuleNormalize {
			got = append(got, d.Summary+" at "+d.Paths[0].String())
		}
	}
	slices.Sort(got)
	assert.Equal(t, []string{
		"expected string, found map at resources.jobs.j.description",
		"expected string, found map at resources.jobs.j.email_notifications.on_failure[0]",
		// the third element: an element is named by its index among the ones that are kept
		"expected string, found map at resources.jobs.j.email_notifications.on_failure[1]",
		"expected string, found map at resources.jobs.j.tags.gone",
	}, got)
}

func TestUserConfigIsTheTextAsWritten(t *testing.T) {
	cfg, meta, ds := loadText(t, `bundle:
  name: refs
  git:
    branch: ${var.b}
workspace:
  host: https://acme.test
variables:
  b:
    default: main
`)
	assert.Empty(t, refDiags(ds, diag.Error))
	require.Equal(t, "main", cfg.Bundle.Git.Branch)
	s := &state{cfg: cfg, meta: meta, root: meta.Root}
	// the field holds the resolved text; @userconfig is what the file wrote
	assert.Equal(t, "main", s.getBundleGitBranch().V)
	assert.Equal(t, "${var.b}", s.getUserBundleGitBranch().V)
}

// A let that names nothing of a rule is a method that keeps its value until a rule writes under a
// root it reads, or the state changes in a way the write counts do not place.
func TestLetValueIsKeptUntilAWrite(t *testing.T) {
	cfg, meta, _ := loadText(t, refBundleHead)
	s := &state{cfg: cfg, meta: meta, root: meta.Root}
	assert.False(t, s.let_dev().V)
	s.setInBundleMode(rt.Some("development"))
	assert.True(t, s.let_dev().V, "a rule's write of bundle.mode is counted")
	s.setWorkspaceRootPath(rt.Some("/x"))
	cfg.Bundle.Mode = config.Production
	assert.True(t, s.let_dev().V, "a write under another root does not touch it")
	s.epoch++
	assert.False(t, s.let_dev().V, "a step or a round of resolution drops every kept value")
}
