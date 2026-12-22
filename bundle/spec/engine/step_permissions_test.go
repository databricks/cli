package engine

import (
	"fmt"
	"math/rand/v2"
	"testing"

	"github.com/databricks/cli/bundle"
	"github.com/databricks/cli/bundle/config"
	"github.com/databricks/cli/bundle/config/mutator/resourcemutator"
	"github.com/databricks/cli/bundle/config/resources"
	"github.com/databricks/cli/libs/diag"
	"github.com/databricks/databricks-sdk-go/service/iam"
	"github.com/databricks/databricks-sdk-go/service/jobs"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

const (
	permUser = "steve@example.com"
	permSP   = "6a6ffa73-af58-4f47-94cd-bed9ffcc1234"
)

// plain is an entry without its meta, for comparison.
func plain(l []permEntry) []permEntry {
	out := make([]permEntry, 0, len(l))
	for _, e := range l {
		out = append(out, permEntry{level: e.level, user: e.user, sp: e.sp, group: e.group, src: 0})
	}
	return out
}

func chainResult(c *permChain, typ string, l []permEntry) []permEntry {
	levels := permLevels[typ]
	out, ok := c.result(typ, &levels, append([]permEntry{}, l...))
	if !ok {
		return []permEntry{}
	}
	return plain(out)
}

func TestPermissionResultSpecExamples(t *testing.T) {
	// the example lines of permission_result, owner_fix and max_level_per_principal in the spec
	c := &permChain{me: "me", bundle: []permEntry{{level: "CAN_MANAGE", group: "g"}}}
	assert.Equal(t,
		[]permEntry{{level: "CAN_VIEW", group: "g"}, {level: "IS_OWNER", user: "me"}},
		chainResult(c, "jobs", []permEntry{{level: "CAN_VIEW", group: "g"}}))

	c = &permChain{me: "a"}
	assert.Equal(t, []permEntry{{level: "IS_OWNER", user: "a"}},
		chainResult(c, "jobs", []permEntry{{level: "CAN_MANAGE", user: "a"}}))
	assert.Equal(t, []permEntry{{level: "CAN_VIEW", user: "a"}, {level: "CAN_MANAGE", user: "a"}},
		plain(c.ownerFix("experiments", []permEntry{{level: "CAN_VIEW", user: "a"}})))

	assert.Equal(t, []permEntry{{level: "CAN_MANAGE", user: "a"}, {level: "CAN_RUN", group: "g"}},
		plain(maxLevelPerPrincipal([]permEntry{{level: "CAN_VIEW", user: "a"}, {level: "CAN_MANAGE", user: "a"}, {level: "CAN_RUN", group: "g"}})))
	assert.Equal(t, []permEntry{{level: "CAN_RUN", user: "a"}},
		plain(maxLevelPerPrincipal([]permEntry{{level: "CAN_RUN", user: "a", group: "g"}})))
}

func TestPermissionResultNoListStaysAbsent(t *testing.T) {
	c := &permChain{me: permUser}
	for _, typ := range []string{"jobs", "experiments", "secret_scopes"} {
		levels := permLevels[typ]
		_, ok := c.result(typ, &levels, nil)
		assert.False(t, ok, typ)
	}
	// a top-level level the type does not have adds nothing
	c.bundle = []permEntry{{level: "CAN_RUN", user: "a"}}
	levels := permLevels["experiments"]
	_, ok := c.result("experiments", &levels, nil)
	assert.False(t, ok)
}

func TestApplyPermissionsKeepsTheMetaOfUnchangedEntries(t *testing.T) {
	written := JobPermissionMeta{Self: placed(nil, Pos{File: 1, Line: 7, Col: 3}, Set)}
	written.F[fJobPermission_Level] = placed(nil, Pos{File: 1, Line: 7, Col: 5}, Set)
	list := []resources.JobPermission{
		{Level: "CAN_VIEW", GroupName: "g"},
		{Level: "CAN_MANAGE", UserName: permUser},
	}
	metas := []JobPermissionMeta{written, written}
	fm := metaSet
	s := &state{}
	levels := permLevels["jobs"]
	applyPermissions(s, &permChain{me: permUser}, "jobs", "j", &levels, &list, &metas, &fm)

	assert.Equal(t, []resources.JobPermission{{Level: "CAN_VIEW", GroupName: "g"}, {Level: "IS_OWNER", UserName: permUser}}, list)
	require.Len(t, metas, 2)
	assert.Equal(t, written, metas[0], "an entry the rules leave alone keeps its location")
	made := JobPermissionMeta{Self: metaSet}
	made.F[fJobPermission_Level].setPres(Set)
	made.F[fJobPermission_UserName].setPres(Set)
	assert.Equal(t, made, metas[1], "an entry a rule changed has no location")
	assert.Empty(t, s.diags)
}

func TestApplyPermissionsWarnsAboutEntriesTheRulesChange(t *testing.T) {
	list := []resources.JobPermission{
		{Level: "CAN_VIEW"},
		{Level: "CAN_VIEW", UserName: "a@example.com", GroupName: "g"},
	}
	metas := make([]JobPermissionMeta, 2)
	fm := placed(nil, Pos{File: 1, Line: 3, Col: 7}, Set)
	s := &state{meta: &Meta{Files: []string{"", "databricks.yml"}}}
	levels := permLevels["jobs"]
	applyPermissions(s, &permChain{me: permUser}, "jobs", "j", &levels, &list, &metas, &fm)

	assert.Equal(t, []resources.JobPermission{{Level: "CAN_VIEW", UserName: "a@example.com"}, {Level: "IS_OWNER", UserName: permUser}}, list)
	require.Len(t, s.diags, 2)
	assert.Equal(t, stepRules["resources.*.*.permissions#check#1"], s.diags[0].Rule)
	assert.Equal(t, stepRules["resources.*.*.permissions#check#2"], s.diags[1].Rule)
	assert.Equal(t, "resources.jobs.j.permissions", s.diags[0].Paths[0].String())
}

// Go skips a top-level level a resource type does not have and a type without top-level permissions
// (apply_bundle_permissions.go:116-118, 195-200), without a diagnostic.
func TestTopLevelPermissionsThatReachNoResourceGiveNoWarning(t *testing.T) {
	cfg, _, ds := loadText(t, refBundleHead+`permissions:
  - level: CAN_RUN
    group_name: g
resources:
  experiments:
    e:
      name: /Workspace/Users/x/e
  cluster_policies:
    p:
      name: p
`)
	assert.Empty(t, summaries(ds, diag.Warning))
	assert.Empty(t, summaries(ds, diag.Error))
	assert.Empty(t, cfg.Resources.Experiments["e"].Permissions)
	assert.Empty(t, cfg.Resources.ClusterPolicies["p"].Permissions)
}

func TestPermissionResultLegacyOwner(t *testing.T) {
	c := &permChain{me: permUser, legacy: true, legacyUser: "runner@example.com"}
	got := chainResult(c, "pipelines", []permEntry{
		{level: "CAN_VIEW", user: "runner@example.com"},
		{level: "CAN_RUN", group: "g"},
	})
	assert.Equal(t, []permEntry{
		{level: "CAN_RUN", group: "g"},
		{level: "IS_OWNER", user: "runner@example.com"},
		{level: "CAN_MANAGE", user: permUser},
	}, got)
	// only pipelines get the legacy owner
	assert.Equal(t, []permEntry{{level: "CAN_RUN", group: "g"}, {level: "IS_OWNER", user: permUser}},
		chainResult(c, "jobs", []permEntry{{level: "CAN_RUN", group: "g"}}))
}

// permList is the entries as the permissions field of a resource type.
func permList[P permissionOf[L], L ~string](l []permEntry) []P {
	out := make([]P, 0, len(l))
	for _, e := range l {
		out = append(out, P(resources.PermissionT[L]{Level: L(e.level), UserName: e.user, ServicePrincipalName: e.sp, GroupName: e.group}))
	}
	return out
}

func entriesOf[P permissionOf[L], L ~string](l []P) []permEntry {
	out := make([]permEntry, 0, len(l))
	for _, x := range l {
		p := resources.PermissionT[L](x)
		out = append(out, permEntry{level: string(p.Level), user: p.UserName, sp: p.ServicePrincipalName, group: p.GroupName})
	}
	return out
}

// goResult runs the mutators of the old pipeline on one resource of type typ.
func goResult(t *testing.T, typ, me string, top, l []permEntry, set bool) []permEntry {
	b := &bundle.Bundle{Config: config.Root{
		Permissions: permList[resources.Permission](top),
		Workspace:   config.Workspace{CurrentUser: &config.User{User: &iam.User{UserName: me}}},
	}}
	res := &b.Config.Resources
	switch typ {
	case "jobs":
		r := &resources.Job{}
		if set {
			r.Permissions = permList[resources.JobPermission](l)
		}
		res.Jobs = map[string]*resources.Job{"r": r}
	case "pipelines":
		r := &resources.Pipeline{}
		if set {
			r.Permissions = permList[resources.PipelinePermission](l)
		}
		res.Pipelines = map[string]*resources.Pipeline{"r": r}
	case "experiments":
		r := &resources.MlflowExperiment{}
		if set {
			r.Permissions = permList[resources.MlflowExperimentPermission](l)
		}
		res.Experiments = map[string]*resources.MlflowExperiment{"r": r}
	case "secret_scopes":
		r := &resources.SecretScope{}
		if set {
			r.Permissions = permList[resources.SecretScopePermission](l)
		}
		res.SecretScopes = map[string]*resources.SecretScope{"r": r}
	}
	diags := bundle.ApplySeq(t.Context(), b, resourcemutator.ApplyBundlePermissions(), resourcemutator.FixPermissions())
	require.NoError(t, diags.Error())
	switch typ {
	case "jobs":
		return entriesOf(res.Jobs["r"].Permissions)
	case "pipelines":
		return entriesOf(res.Pipelines["r"].Permissions)
	case "experiments":
		return entriesOf(res.Experiments["r"].Permissions)
	}
	return entriesOf(res.SecretScopes["r"].Permissions)
}

// TestPermissionResultMatchesGoMutators compares the step with ApplyBundlePermissions and
// FixPermissions of the old pipeline on generated lists: entries without a level or a principal,
// with several principals, with unknown levels and with the deploying user in every role.
//
// The unknown levels are compared here only, not with the interpreter: the step ranks them as Go
// does (resources.CompareLevels: the score of the longest known prefix, then the text), and the
// spec's level_rank gives every unknown level the rank 0 and keeps the first.
func TestPermissionResultMatchesGoMutators(t *testing.T) {
	rng := rand.New(rand.NewPCG(1, 2))
	pick := func(xs ...string) string { return xs[rng.IntN(len(xs))] }
	for i := range 400 {
		me := pick(permUser, permSP)
		typ := pick("jobs", "pipelines", "experiments", "secret_scopes")
		entry := func(levels ...string) permEntry {
			return permEntry{
				level: pick(levels...),
				user:  pick("", "", me, "a@example.com"),
				sp:    pick("", "", "", me, "sp-1"),
				group: pick("", "", "g", "users"),
			}
		}
		var top, l []permEntry
		for range rng.IntN(4) {
			top = append(top, entry("CAN_MANAGE", "CAN_VIEW", "CAN_RUN"))
		}
		levels := []string{"", "CAN_VIEW", "CAN_RUN", "CAN_MANAGE", "CAN_MANAGE_RUN", "IS_OWNER", "UNKNOWN_A", "UNKNOWN_B", "CAN_MANAGE_X"}
		if typ == "secret_scopes" {
			levels = []string{"READ", "WRITE", "MANAGE"}
		}
		for range rng.IntN(5) {
			l = append(l, entry(levels...))
		}
		set := rng.IntN(4) > 0
		if !set {
			l = nil
		}
		name := fmt.Sprintf("%d %s me=%s top=%v l=%v set=%v", i, typ, me, top, l, set)
		c := &permChain{me: me, bundle: top}
		assert.Equal(t, goResult(t, typ, me, top, l, set), chainResult(c, typ, l), name)
	}
}

func TestStepRunAsDefaults(t *testing.T) {
	runAs := &jobs.JobRunAs{UserName: "runner@example.com"}
	s := &state{
		cfg:  &config.Root{RunAs: runAs},
		root: &RootMeta{ResourcesMeta: &ResourcesMeta{}},
		in:   Inputs{User: &iam.User{UserName: permUser}},
	}
	s.root.F[fRoot_RunAs].setPres(Set)
	own := &jobs.JobRunAs{ServicePrincipalName: "sp-1"}
	s.cfg.Resources.Jobs = map[string]*resources.Job{"a": {}, "b": {JobSettings: jobs.JobSettings{RunAs: own}}}
	s.root.ResourcesMeta.JobsMeta = map[string]*JobMeta{"a": {}, "b": {}}
	s.cfg.Resources.Pipelines = map[string]*resources.Pipeline{"p": {}}
	s.root.ResourcesMeta.PipelinesMeta = map[string]*PipelineMeta{"p": {}}
	s.cfg.Resources.Alerts = map[string]*resources.Alert{"x": {}}
	s.root.ResourcesMeta.AlertsMeta = map[string]*AlertMeta{"x": {}}

	s.stepRunAsJobs()
	s.stepRunAs()
	require.Empty(t, s.diags)
	assert.Equal(t, "runner@example.com", s.cfg.Resources.Jobs["a"].RunAs.UserName)
	assert.NotSame(t, runAs, s.cfg.Resources.Jobs["a"].RunAs, "each job gets its own copy")
	assert.Same(t, own, s.cfg.Resources.Jobs["b"].RunAs, "a job with a run_as keeps it")
	assert.Equal(t, "runner@example.com", s.cfg.Resources.Pipelines["p"].RunAs.UserName)
	assert.Equal(t, "runner@example.com", s.cfg.Resources.Alerts["x"].RunAs.UserName)
	assert.Equal(t, Set, s.root.ResourcesMeta.JobsMeta["a"].F[fJob_RunAs].Pres())
	assert.Equal(t, Set, s.root.ResourcesMeta.JobsMeta["a"].RunAsMeta.F[fJobRunAs_UserName].Pres())
	assert.Equal(t, Absent, s.root.ResourcesMeta.JobsMeta["a"].RunAsMeta.F[fJobRunAs_GroupName].Pres())
}

func TestStepRunAsRejectsTwoIdentities(t *testing.T) {
	s := &state{
		cfg:  &config.Root{RunAs: &jobs.JobRunAs{UserName: "a@example.com", GroupName: "g"}},
		root: &RootMeta{ResourcesMeta: &ResourcesMeta{JobsMeta: map[string]*JobMeta{"a": {}}}},
		in:   Inputs{User: &iam.User{UserName: permUser}},
	}
	s.meta = &Meta{Root: s.root}
	s.root.F[fRoot_RunAs].setPres(Set)
	s.cfg.Resources.Jobs = map[string]*resources.Job{"a": {}}
	s.stepRunAsJobs()
	s.stepRunAs()
	require.Len(t, s.diags, 1)
	assert.Equal(t, "run_as section must specify exactly one non-empty identity: user_name, service_principal_name, or group_name", s.diags[0].Summary)
	assert.Equal(t, stepRules["run_as#check#1"], s.diags[0].Rule)
	assert.Nil(t, s.cfg.Resources.Jobs["a"].RunAs, "no default after an error")
}

func BenchmarkStepPermissions(b *testing.B) {
	s := &state{
		cfg:  &config.Root{Permissions: []resources.Permission{{Level: "CAN_VIEW", GroupName: "users"}, {Level: "CAN_MANAGE", GroupName: "admins"}}},
		root: &RootMeta{ResourcesMeta: &ResourcesMeta{JobsMeta: map[string]*JobMeta{}}},
		in:   Inputs{User: &iam.User{UserName: permUser}},
	}
	s.root.F[fRoot_Permissions].setPres(Set)
	s.cfg.Resources.Jobs = map[string]*resources.Job{}
	for i := range 1000 {
		k := fmt.Sprintf("job_%d", i)
		s.cfg.Resources.Jobs[k] = &resources.Job{}
		s.root.ResourcesMeta.JobsMeta[k] = &JobMeta{}
	}
	b.ReportAllocs()
	for b.Loop() {
		// the second and later runs find every list as the rules left it
		s.stepPermissions()
	}
}
