package engine

import (
	"cmp"
	"fmt"
	"maps"
	"slices"
	"strings"

	"github.com/databricks/cli/bundle/config"
	"github.com/databricks/cli/bundle/config/resources"
	"github.com/databricks/cli/bundle/spec/rt"
	"github.com/databricks/cli/libs/diag"
	"github.com/databricks/cli/libs/iamutil"
	"github.com/databricks/databricks-sdk-go/service/jobs"
	"github.com/databricks/databricks-sdk-go/service/pipelines"
	"github.com/databricks/databricks-sdk-go/service/sql"
)

// The permission chain, written by hand: the rules build lists of objects, which the generator does
// not compile. The spec stays the definition (permission_result and the functions it calls); the
// generator checks the rules each step claims, and the corpus compares the result with the old
// pipeline and with the reference interpreter.

const (
	levelIsOwner   = "IS_OWNER"
	levelCanManage = "CAN_MANAGE"
	levelCanView   = "CAN_VIEW"
	levelCanRun    = "CAN_RUN"
)

// permLevels is perm_levels of the spec: the level of each resource type for the top-level levels
// CAN_MANAGE, CAN_VIEW and CAN_RUN, in that order. "" is a level the type does not have. A type
// that is not listed gets no top-level permissions.
var permLevels = map[string][3]string{
	"jobs":                    {"CAN_MANAGE", "CAN_VIEW", "CAN_MANAGE_RUN"},
	"pipelines":               {"CAN_MANAGE", "CAN_VIEW", "CAN_RUN"},
	"experiments":             {"CAN_MANAGE", "CAN_READ", ""},
	"models":                  {"CAN_MANAGE", "CAN_READ", ""},
	"model_serving_endpoints": {"CAN_MANAGE", "CAN_VIEW", "CAN_QUERY"},
	"dashboards":              {"CAN_MANAGE", "CAN_READ", ""},
	"genie_spaces":            {"CAN_MANAGE", "CAN_READ", ""},
	"genie_agents":            {"CAN_MANAGE", "CAN_READ", ""},
	"apps":                    {"CAN_MANAGE", "CAN_USE", ""},
	"secret_scopes":           {"MANAGE", "READ", ""},
	"alerts":                  {"CAN_MANAGE", "CAN_READ", "CAN_RUN"},
	"sql_warehouses":          {"CAN_MANAGE", "CAN_VIEW", "CAN_MONITOR"},
	"database_instances":      {"CAN_MANAGE", "CAN_USE", ""},
	"postgres_projects":       {"CAN_MANAGE", "CAN_USE", ""},
	"vector_search_endpoints": {"CAN_MANAGE", "CAN_USE", ""},
	"clusters":                {"CAN_MANAGE", "CAN_ATTACH_TO", "CAN_RESTART"},
	"instance_pools":          {"CAN_MANAGE", "CAN_ATTACH_TO", ""},
}

// bundleLevel is the index of a top-level level in a permLevels row, or -1.
func bundleLevel(level string) int {
	switch level {
	case levelCanManage:
		return 0
	case levelCanView:
		return 1
	case levelCanRun:
		return 2
	}
	return -1
}

// permEntry is a permission entry of any resource type: the entry types differ by the type of the
// level only. src is the index of the entry in the list of the resource, or -1 for an entry a rule
// made: an entry that leaves the rules as it entered them keeps its meta.
type permEntry struct {
	level, user, sp, group string
	src                    int
}

// sameEntry reports whether two entries have the same level and principals.
func sameEntry(a, b *permEntry) bool {
	return a.level == b.level && a.user == b.user && a.sp == b.sp && a.group == b.group
}

// principal is principal_key of the spec: the first of user, service principal and group that is
// filled, with the number of its field (0 when the entry has none).
func (e *permEntry) principal() (field int, name string) {
	switch {
	case e.user != "":
		return fPermission_UserName, e.user
	case e.sp != "":
		return fPermission_ServicePrincipalName, e.sp
	case e.group != "":
		return fPermission_GroupName, e.group
	}
	return 0, ""
}

// entryUser is entry_user of the spec: the user name, else the service principal name.
func (e *permEntry) entryUser() string {
	if e.user != "" {
		return e.user
	}
	return e.sp
}

// madeEntry is an entry a rule makes for the user or service principal name, as principal_of picks
// the field.
func madeEntry(level, name string) permEntry {
	if iamutil.IsServicePrincipalName(name) {
		return permEntry{level: level, sp: name, src: -1}
	}
	return permEntry{level: level, user: name, src: -1}
}

// madeMeta is the meta of an entry a rule made or changed: the level and the filled principals are
// set, without a location, as a value a rule writes has none.
func (e *permEntry) madeMeta() PermissionMeta {
	m := PermissionMeta{Self: metaSet}
	m.F[fPermission_Level].setPres(Set)
	m.F[fPermission_UserName].setPres(presence(e.user))
	m.F[fPermission_ServicePrincipalName].setPres(presence(e.sp))
	m.F[fPermission_GroupName].setPres(presence(e.group))
	return m
}

// permChain is the state of the permission rules of one run: the values every resource reads, and
// the lists the entries of a resource are built in, reused from one resource to the next.
type permChain struct {
	// me is the deploying user; "" when unknown, and then no owner entry is made.
	me string
	// bundle are the top-level permissions.
	bundle []permEntry
	// legacyUser and legacySP are the run_as identity when it owns every pipeline (legacy_owner).
	legacy               bool
	legacyUser, legacySP string
	in, out              []permEntry
}

// result is permission_result of the spec for a resource of type typ whose top-level levels are
// levels: l is its permissions list, empty when it has none. The result is written over c.out; ok
// is whether the resource has a list after the rules.
func (c *permChain) result(typ string, levels *[3]string, l []permEntry) (out []permEntry, ok bool) {
	out = c.out[:0]
	defer func() { c.out = out }()

	// legacy_owner: the run_as identity owns each pipeline, in place of its own entries
	if c.legacy && typ == "pipelines" {
		for i := range l {
			e := &l[i]
			if (c.legacySP != "" && e.sp == c.legacySP) || (c.legacyUser != "" && e.user == c.legacyUser) {
				continue
			}
			out = append(out, *e)
		}
		out = append(out, permEntry{level: levelIsOwner, user: c.legacyUser, sp: c.legacySP, src: -1})
	} else {
		out = append(out, l...)
	}

	// with_bundle: a top-level entry is added unless the resource names its principal at any level.
	// The test reads the entries of the resource only, not the top-level ones added before.
	own := len(out)
	for i := range c.bundle {
		p := &c.bundle[i]
		idx := bundleLevel(p.level)
		if idx < 0 || levels[idx] == "" || overlaps(p, out[:own]) {
			continue
		}
		out = append(out, permEntry{level: levels[idx], user: p.user, sp: p.sp, group: p.group, src: -1})
	}
	// An empty list is no list, written or not (Go writePermissions), so the owner rule does not see it.
	if len(out) == 0 {
		return out, false
	}
	// Secret scopes get their owner and one entry per principal at plan time (Go SecretScopeFixups
	// runs in the plan phase), not here.
	if typ == "secret_scopes" || c.me == "" {
		return out, true
	}

	out = c.ownerFix(typ, out)
	return maxLevelPerPrincipal(out), true
}

// overlaps is Go isPermissionOverlap: the list names one of the principals of p.
func overlaps(p *permEntry, list []permEntry) bool {
	for i := range list {
		e := &list[i]
		if (e.group != "" && e.group == p.group) || (e.user != "" && e.user == p.user) || (e.sp != "" && e.sp == p.sp) {
			return true
		}
	}
	return false
}

// ownerFix is owner_fix of the spec: the deploying user owns the resource, or manages it when the
// type has no owner level or another principal is the owner.
func (c *permChain) ownerFix(typ string, l []permEntry) []permEntry {
	meOwner, anyOwner, manage := false, false, -1
	for i := range l {
		e := &l[i]
		mine := e.entryUser() == c.me
		switch e.level {
		case levelIsOwner:
			anyOwner = true
			meOwner = meOwner || mine
		case levelCanManage:
			if mine {
				manage = i
			}
		}
	}
	if meOwner {
		return l
	}
	ownerType := typ == "jobs" || typ == "pipelines" || typ == "sql_warehouses"
	switch {
	case ownerType && !anyOwner && manage >= 0:
		l[manage].level = levelIsOwner
	case ownerType && !anyOwner:
		l = append(l, madeEntry(levelIsOwner, c.me))
	case manage < 0:
		l = append(l, madeEntry(levelCanManage, c.me))
	}
	return l
}

// maxLevelPerPrincipal is max_level_per_principal of the spec, in place: one entry per principal,
// in the order of first appearance, with its highest level and that principal only. An entry
// without a level or a principal is dropped. The levels compare as Go does (resources.CompareLevels).
func maxLevelPerPrincipal(l []permEntry) []permEntry {
	w := 0
	for i := range l {
		field, name := l[i].principal()
		if l[i].level == "" || field == 0 {
			continue
		}
		// only the principal that names the entry is kept (Go createPermissionFromPrincipal)
		one := permEntry{level: l[i].level, src: l[i].src}
		switch field {
		case fPermission_UserName:
			one.user = name
		case fPermission_ServicePrincipalName:
			one.sp = name
		default:
			one.group = name
		}
		k := 0
		for ; k < w; k++ {
			if f, n := l[k].principal(); f == field && n == name {
				break
			}
		}
		switch {
		case k == w:
			l[w] = one
			w++
		case resources.CompareLevels(l[k].level, one.level) < 0:
			l[k] = one
		}
	}
	return l[:w]
}

// permissionOf are the permission entry types of the resources: resources.PermissionT of a level
// type under its own name, and the entry of a secret scope, which has the same fields.
type permissionOf[L ~string] interface {
	~struct {
		Level                L      `json:"level"`
		UserName             string `json:"user_name,omitempty"`
		ServicePrincipalName string `json:"service_principal_name,omitempty"`
		GroupName            string `json:"group_name,omitempty"`
	}
}

// permissionMetaOf are the metas of the permission entry types: they have the same fields in the
// same order, so each converts to PermissionMeta.
type permissionMetaOf interface {
	~struct {
		Self FieldMeta
		F    [4]FieldMeta
	}
}

// applyPermissions runs the permission rules of one resource: list and metas are its permissions
// field and the metas of its entries, fm the meta of the field. The field is written only when the
// rules change it.
func applyPermissions[P permissionOf[L], L ~string, M permissionMetaOf](
	s *state, c *permChain, typ, key string, levels *[3]string, list *[]P, metas *[]M, fm *FieldMeta,
) {
	in := c.in[:0]
	for i := range *list {
		p := resources.PermissionT[L]((*list)[i])
		in = append(in, permEntry{level: s.text(string(p.Level)), user: s.text(p.UserName), sp: s.text(p.ServicePrincipalName), group: s.text(p.GroupName), src: i})
	}
	c.in = in
	set := fm.Pres() == Set
	if set && typ != "secret_scopes" && fm.Pos(s.meta).Line > 0 {
		s.checkEntries(typ, key, in, fm.Pos(s.meta))
	}
	out, ok := c.result(typ, levels, in)
	if !ok {
		*list, *metas = nil, nil
		return
	}
	if set && len(out) == len(*list) {
		same := true
		for i := range out {
			p := resources.PermissionT[L]((*list)[i])
			same = same && out[i].level == string(p.Level) && out[i].user == p.UserName && out[i].sp == p.ServicePrincipalName && out[i].group == p.GroupName
		}
		if same {
			return
		}
	}
	nl, nm := make([]P, len(out)), make([]M, len(out))
	for i := range out {
		e := &out[i]
		nl[i] = P(resources.PermissionT[L]{Level: L(e.level), UserName: e.user, ServicePrincipalName: e.sp, GroupName: e.group})
		// An entry the rules did not change keeps the meta of the entry as written, with its location.
		if e.src >= 0 && e.src < len(*metas) && sameEntry(e, &in[e.src]) {
			nm[i] = (*metas)[e.src]
		} else {
			nm[i] = M(e.madeMeta())
		}
	}
	*list, *metas = nl, nm
	fm.setPres(Set)
}

// checkEntries are the two warnings on the entries a file wrote: an entry without a level or a
// principal, and an entry with several principals. Both entries are changed by the rules, which Go
// does without a word.
func (s *state) checkEntries(typ, key string, l []permEntry, pos Pos) {
	noLevel, several := false, false
	for i := range l {
		e := &l[i]
		field, _ := e.principal()
		noLevel = noLevel || e.level == "" || field == 0
		n := 0
		for _, name := range [...]string{e.user, e.sp, e.group} {
			if name != "" {
				n++
			}
		}
		several = several || n > 1
	}
	if noLevel {
		s.report(stepRule("resources.*.*.permissions#check#1"), diag.Warning,
			"entry without level or principal is dropped (Go fix_permissions.go)", pos, "resources", typ, key, "permissions")
	}
	if several {
		s.report(stepRule("resources.*.*.permissions#check#2"), diag.Warning,
			"several principals: only the first of user, service principal, group is kept (Go readPrincipal)", pos, "resources", typ, key, "permissions")
	}
}

// text is a string of the config with its references resolved, as a rule reads it.
func (s *state) text(v string) string {
	if !strings.Contains(v, "${") {
		return v
	}
	return s.resolveText(rt.Some(v)).V
}

// legacyRunAs is legacy_run_as of the spec: experimental.use_legacy_run_as is true.
func (s *state) legacyRunAs() bool {
	x := s.cfg.Experimental
	return x != nil && x.UseLegacyRunAs != nil && *x.UseLegacyRunAs
}

// runAsWritten reports whether a file wrote a run_as section. A run_as written with no value (a
// null) is no section: Go does not validate it (the golden output of run_as/empty_run_as).
func (s *state) runAsWritten() bool {
	return s.root.F[fRoot_RunAs].Pres() == Set
}

// userName is the name of the deploying user, "" when unknown.
func (s *state) userName() string {
	if s.in.User == nil {
		return ""
	}
	return s.in.User.UserName
}

// hasResources is has_resources of the spec: the bundle has a resource of some type.
func (s *state) hasResources() bool {
	return slices.ContainsFunc(s.cfg.Resources.AllResources(), func(g config.ResourceGroup) bool { return len(g.Resources) > 0 })
}

// stepRule is the rule a step reports with, by its id. An id that the generator does not know is a
// claim that was renamed in the spec and not in the step: it must not report as no rule.
func stepRule(id string) Rule {
	r, ok := stepRules[id]
	if !ok {
		panic("step reports with a rule it does not claim: " + id)
	}
	return r
}

// stepRunAsJobs gives the top-level run_as to the jobs that have none. It is a step of its own
// because the check of workspace.root_path reads the run_as of the jobs, before the references of
// the resources are resolved, while the checks of stepRunAs read resolved resources. It does not
// wait for those checks: when one fails the load fails, and its config is not a result.
//
//spec:claims jobs.*.run_as#default#1
//spec:reads run_as experimental bundle workspace.current_user variables
//spec:writes resources.jobs.*.run_as
func (s *state) stepRunAsJobs() {
	runAs := s.cfg.RunAs
	if !s.runAsWritten() || runAs == nil {
		return
	}
	user, sp, group := s.text(runAs.UserName), s.text(runAs.ServicePrincipalName), s.text(runAs.GroupName)
	n := 0
	for _, name := range [...]string{user, sp, group} {
		if name != "" {
			n++
		}
	}
	legacy := s.legacyRunAs() && (s.root.RunAsMeta == nil || s.root.RunAsMeta.F[fJobRunAs_GroupName].Pres() == Absent)
	if n != 1 && !legacy {
		return
	}
	s.runAsForJobs(&jobs.JobRunAs{UserName: user, ServicePrincipalName: sp, GroupName: group}, s.cfg.Resources.Jobs, s.root.ResourcesMeta)
}

// reportDetail is report with the detail of the diagnostic.
func (s *state) reportDetail(rule Rule, sev diag.Severity, summary, detail string, pos Pos, parts ...any) {
	s.report(rule, sev, summary, pos, parts...)
	s.diags[len(s.diags)-1].Detail = detail
}

// sortDiagsFrom orders the diagnostics a step added, from index n, by their path: a step walks the
// resources of a map in no order.
func (s *state) sortDiagsFrom(n int) {
	if len(s.diags)-n < 2 {
		return
	}
	slices.SortStableFunc(s.diags[n:], func(a, b Diagnostic) int {
		return cmp.Compare(diagPathText(a), diagPathText(b))
	})
}

func diagPathText(d Diagnostic) string {
	if len(d.Paths) == 0 || d.Paths[0] == nil {
		return ""
	}
	return d.Paths[0].String()
}

// stepSelectPermissions merges the permissions and the run_as of the selected target into the root:
// the target's permissions are added after the root's, and its run_as replaces the root's (Go
// MergeTargetOverrides).
//
//spec:phase select
//spec:claims bundle, workspace, artifacts, resources, sync, permissions, presets#input#1 @ permissions
//spec:claims run_as#input#1
//spec:reads targets bundle.target
//spec:writes permissions run_as
func (s *state) stepSelectPermissions() {
	t, tm := s.cfg.Targets[s.cfg.Bundle.Target], s.root.TargetsMeta[s.cfg.Bundle.Target]
	if t == nil || tm == nil {
		return
	}
	if tm.F[fTarget_Permissions].Pres() == Set {
		s.cfg.Permissions = append(s.cfg.Permissions, t.Permissions...)
		s.root.PermissionsMeta = append(s.root.PermissionsMeta, tm.PermissionsMeta...)
		if s.root.F[fRoot_Permissions].Pres() != Set {
			s.root.F[fRoot_Permissions] = tm.F[fTarget_Permissions]
		}
	}
	if tm.F[fTarget_RunAs].Pres() != Absent {
		s.cfg.RunAs, s.root.RunAsMeta = t.RunAs, tm.RunAsMeta
		s.root.F[fRoot_RunAs] = tm.F[fTarget_RunAs]
	}
}

// stepRunAs checks the top-level run_as and makes it the run_as of the pipelines and alerts that
// have none (Go SetRunAs; the jobs get it in stepRunAsJobs). With the legacy switch the pipelines
// get an owner entry instead, which stepPermissions adds.
//
//spec:claims run_as#check#1
//spec:claims run_as#check#2
//spec:claims run_as#check#3
//spec:claims run_as#check#4
//spec:claims run_as#check#5
//spec:claims run_as#check#6
//spec:claims run_as#check#7
//spec:claims run_as#check#11
//spec:claims experimental.use_legacy_run_as#check#1
//spec:claims pipelines.*.run_as#default#1
//spec:claims alerts.*.run_as#default#1
//spec:reads run_as experimental resources.dashboards.*.embed_credentials bundle workspace.current_user variables
//spec:writes resources.pipelines.*.run_as resources.alerts.*.run_as
func (s *state) stepRunAs() {
	if !s.runAsWritten() {
		return
	}
	runAs := s.cfg.RunAs
	if runAs != nil {
		runAs.UserName, runAs.ServicePrincipalName, runAs.GroupName = s.text(runAs.UserName), s.text(runAs.ServicePrincipalName), s.text(runAs.GroupName)
	}
	pos := s.root.F[fRoot_RunAs].Pos(s.meta)
	res, rm := &s.cfg.Resources, s.root.ResourcesMeta
	// A bundle without resources has no run_as to validate: Go's SetRunAs does not run for it
	// (resourcemutator.applyNormalizeMutators returns on an empty set of resources).
	if !s.hasResources() {
		return
	}

	if s.legacyRunAs() {
		if m := s.root.RunAsMeta; m != nil && m.F[fJobRunAs_GroupName].Pres() != Absent {
			s.report(stepRule("run_as#check#11"), diag.Error,
				"run_as.group_name is not supported with experimental.use_legacy_run_as; disable experimental.use_legacy_run_as to use a group identity", pos, "run_as")
			return
		}
		var at Pos
		if m := s.root.ExperimentalMeta; m != nil {
			at = m.F[fExperimental_UseLegacyRunAs].Pos(s.meta)
		}
		s.report(stepRule("experimental.use_legacy_run_as#check#1"), diag.Warning,
			"You are using the legacy mode of run_as. The support for this mode is experimental and might be removed in a future release of the CLI. In order to run the pipelines in your DABs project as the run_as user this mode changes the owners of the pipelines to the run_as identity, which requires the user deploying the bundle to be a workspace admin, and also a Metastore admin if the pipeline target is in UC.",
			at, "experimental", "use_legacy_run_as")
		return
	}

	n := 0
	if runAs != nil {
		for _, name := range [...]string{runAs.UserName, runAs.ServicePrincipalName, runAs.GroupName} {
			if name != "" {
				n++
			}
		}
	}
	if n != 1 {
		s.report(stepRule("run_as#check#1"), diag.Error,
			"run_as section must specify exactly one non-empty identity: user_name, service_principal_name, or group_name", pos, "run_as")
		return
	}
	if !s.runAsIsMe(runAs) && !s.runAsSupported(runAs) {
		return
	}

	if rm == nil {
		return
	}
	for k, p := range res.Pipelines {
		if m := rm.PipelinesMeta[k]; p != nil && m != nil && p.RunAs == nil {
			p.RunAs = &pipelines.RunAs{GroupName: runAs.GroupName, ServicePrincipalName: runAs.ServicePrincipalName, UserName: runAs.UserName}
			m.RunAsMeta = &RunAsMeta{Self: metaSet}
			m.RunAsMeta.F[fRunAs_GroupName].setPres(presence(runAs.GroupName))
			m.RunAsMeta.F[fRunAs_ServicePrincipalName].setPres(presence(runAs.ServicePrincipalName))
			m.RunAsMeta.F[fRunAs_UserName].setPres(presence(runAs.UserName))
			m.F[fPipeline_RunAs] = metaSet
		}
	}
	for k, a := range res.Alerts {
		if m := rm.AlertsMeta[k]; a != nil && m != nil && a.RunAs == nil {
			a.RunAs = &sql.AlertV2RunAs{ServicePrincipalName: runAs.ServicePrincipalName, UserName: runAs.UserName}
			m.RunAsMeta = &AlertV2RunAsMeta{Self: metaSet}
			m.RunAsMeta.F[fAlertV2RunAs_ServicePrincipalName].setPres(presence(runAs.ServicePrincipalName))
			m.RunAsMeta.F[fAlertV2RunAs_UserName].setPres(presence(runAs.UserName))
			m.F[fAlert_RunAs] = metaSet
		}
	}
}

// presence is Set for a filled string: a rule-made object has the fields its values fill.
func presence(v string) Presence {
	if v == "" {
		return Absent
	}
	return Set
}

// runAsIsMe is is_me of the spec: the run_as identity is the deploying user, not a group.
func (s *state) runAsIsMe(runAs *jobs.JobRunAs) bool {
	identity := runAs.ServicePrincipalName
	if identity == "" {
		identity = runAs.UserName
	}
	return runAs.GroupName == "" && identity == s.userName()
}

// runAsForJobs gives the top-level run_as to the jobs that have none.
func (s *state) runAsForJobs(runAs *jobs.JobRunAs, all map[string]*resources.Job, rm *ResourcesMeta) {
	if runAs == nil || rm == nil {
		return
	}
	for k, j := range all {
		if m := rm.JobsMeta[k]; j != nil && m != nil && j.RunAs == nil {
			j.RunAs = &jobs.JobRunAs{GroupName: runAs.GroupName, ServicePrincipalName: runAs.ServicePrincipalName, UserName: runAs.UserName}
			m.RunAsMeta = &JobRunAsMeta{Self: metaSet}
			m.RunAsMeta.F[fJobRunAs_GroupName].setPres(presence(runAs.GroupName))
			m.RunAsMeta.F[fJobRunAs_ServicePrincipalName].setPres(presence(runAs.ServicePrincipalName))
			m.RunAsMeta.F[fJobRunAs_UserName].setPres(presence(runAs.UserName))
			m.F[fJob_RunAs] = metaSet
		}
	}
}

// runAsSupported reports the resources that cannot run as an identity other than the deploying
// user (Go validateRunAs), and whether there are none.
func (s *state) runAsSupported(runAs *jobs.JobRunAs) bool {
	res := &s.cfg.Resources
	identity := runAs.ServicePrincipalName
	if identity == "" {
		identity = runAs.UserName
	}
	if runAs.GroupName != "" {
		identity = fmt.Sprintf("group %q", runAs.GroupName)
		for _, a := range res.Alerts {
			if a.RunAs == nil {
				// Go's error has no location
				s.reportAt(stepRule("run_as#check#2"), diag.Error,
					"alerts do not support run_as.group_name; set run_as.user_name or run_as.service_principal_name on each alert", nil, "run_as")
				return false
			}
		}
	}
	// The errors are in the order of the resource types (Go Resources.AllResources), each at the
	// place of the resources it is about: the section of the type, or the dashboard.
	n := len(s.diags)
	unsupported := [...]struct {
		typ, rule string
		count     int
	}{
		{"model_serving_endpoints", "run_as#check#3", len(res.ModelServingEndpoints)},
		{"quality_monitors", "run_as#check#4", len(res.QualityMonitors)},
		{"data_quality_monitors", "run_as#check#5", len(res.DataQualityMonitors)},
		{"dashboards", "run_as#check#7", len(res.Dashboards)},
		{"apps", "run_as#check#6", len(res.Apps)},
	}
	for _, u := range unsupported {
		switch {
		case u.typ == "dashboards":
			for _, k := range slices.Sorted(maps.Keys(res.Dashboards)) {
				if res.Dashboards[k].EmbedCredentials {
					s.reportAt(stepRule(u.rule), diag.Error, s.runAsNotSupported("dashboards with embed_credentials set to true", identity), []any{"resources", "dashboards", k}, "run_as")
				}
			}
		case u.count > 0:
			s.reportAt(stepRule(u.rule), diag.Error, s.runAsNotSupported(u.typ, identity), []any{"resources", u.typ}, "run_as")
		}
	}
	return len(s.diags) == n
}

func (s *state) runAsNotSupported(what, identity string) string {
	return fmt.Sprintf("%s do not support a setting a run_as user that is different from the owner.\n"+
		"Current identity: %s. Run as identity: %s.\n"+
		"See https://docs.databricks.com/dev-tools/bundles/run-as.html to learn more about the run_as property.", what, s.userName(), identity)
}

// stepPermissions applies the top-level permissions to the resources and fixes the owner of each
// one (Go ApplyBundlePermissions and FixPermissions; the legacy owner of SetRunAs). It also checks
// the top-level entries.
//
//spec:claims permissions[*].level#check#1
//spec:claims permissions#check#2
//spec:claims permissions#check#3
//spec:claims resources.*.*.permissions#xform#1
//spec:claims resources.*.*.permissions#check#1
//spec:claims resources.*.*.permissions#check#2
//spec:reads permissions run_as experimental bundle workspace variables
//spec:writes resources.*.*.permissions
func (s *state) stepPermissions() {
	c := &s.perm
	c.me = s.userName()
	c.bundle = c.bundle[:0]
	valid := true
	for i := range s.cfg.Permissions {
		p := &s.cfg.Permissions[i]
		e := permEntry{level: s.text(string(p.Level)), user: s.text(p.UserName), sp: s.text(p.ServicePrincipalName), group: s.text(p.GroupName), src: -1}
		if bundleLevel(e.level) < 0 {
			valid = false
			s.report(stepRule("permissions[*].level#check#1"), diag.Error,
				"invalid permission level: "+e.level+", allowed values: [CAN_MANAGE, CAN_VIEW, CAN_RUN]", s.root.F[fRoot_Permissions].Pos(s.meta), "permissions", i, "level")
		}
		c.bundle = append(c.bundle, e)
	}
	// Go stops at an invalid level, before any resource gets an entry.
	if !valid {
		return
	}
	c.legacy, c.legacyUser, c.legacySP = false, "", ""
	if runAs := s.cfg.RunAs; runAs != nil && s.legacyRunAs() && s.runAsWritten() {
		user, sp := s.text(runAs.UserName), s.text(runAs.ServicePrincipalName)
		noGroup := s.root.RunAsMeta == nil || s.root.RunAsMeta.F[fJobRunAs_GroupName].Pres() == Absent
		if noGroup && user != c.me && sp != c.me {
			c.legacy, c.legacyUser, c.legacySP = true, user, sp
		}
	}

	n := len(s.diags)
	res, rm := &s.cfg.Resources, s.root.ResourcesMeta
	dropsRun := false
	if rm != nil {
		dropsRun = s.resourcePermissions(c, res, rm)
	}
	s.sortDiagsFrom(n)

	pos := s.root.F[fRoot_Permissions].Pos(s.meta)
	hasRun := slices.ContainsFunc(c.bundle, func(e permEntry) bool { return e.level == levelCanRun })
	if hasRun && dropsRun {
		s.report(stepRule("permissions#check#2"), diag.Warning,
			"CAN_RUN has no level for some resource types here; those entries are dropped (Go apply_bundle_permissions.go)", pos, "permissions")
	}
	if len(c.bundle) > 0 && len(res.ClusterPolicies) > 0 {
		s.report(stepRule("permissions#check#3"), diag.Warning,
			"top-level permissions do not reach cluster_policies (Go: ignored)", pos, "permissions")
	}
}

// resourcePermissions runs the rules on every resource of every type that takes top-level
// permissions. It reports whether a type that has resources has no level for CAN_RUN.
func (s *state) resourcePermissions(c *permChain, res *config.Resources, rm *ResourcesMeta) (dropsRun bool) {
	lv := permLevels["jobs"]
	for k, r := range res.Jobs {
		if m := rm.JobsMeta[k]; r != nil && m != nil {
			applyPermissions(s, c, "jobs", k, &lv, &r.Permissions, &m.PermissionsMeta, &m.F[fJob_Permissions])
		}
	}
	lv = permLevels["pipelines"]
	for k, r := range res.Pipelines {
		if m := rm.PipelinesMeta[k]; r != nil && m != nil {
			applyPermissions(s, c, "pipelines", k, &lv, &r.Permissions, &m.PermissionsMeta, &m.F[fPipeline_Permissions])
		}
	}
	lv = permLevels["experiments"]
	dropsRun = dropsRun || len(res.Experiments) > 0
	for k, r := range res.Experiments {
		if m := rm.ExperimentsMeta[k]; r != nil && m != nil {
			applyPermissions(s, c, "experiments", k, &lv, &r.Permissions, &m.PermissionsMeta, &m.F[fMlflowExperiment_Permissions])
		}
	}
	lv = permLevels["models"]
	dropsRun = dropsRun || len(res.Models) > 0
	for k, r := range res.Models {
		if m := rm.ModelsMeta[k]; r != nil && m != nil {
			applyPermissions(s, c, "models", k, &lv, &r.Permissions, &m.PermissionsMeta, &m.F[fMlflowModel_Permissions])
		}
	}
	lv = permLevels["model_serving_endpoints"]
	for k, r := range res.ModelServingEndpoints {
		if m := rm.ModelServingEndpointsMeta[k]; r != nil && m != nil {
			applyPermissions(s, c, "model_serving_endpoints", k, &lv, &r.Permissions, &m.PermissionsMeta, &m.F[fModelServingEndpoint_Permissions])
		}
	}
	lv = permLevels["dashboards"]
	dropsRun = dropsRun || len(res.Dashboards) > 0
	for k, r := range res.Dashboards {
		if m := rm.DashboardsMeta[k]; r != nil && m != nil {
			applyPermissions(s, c, "dashboards", k, &lv, &r.Permissions, &m.PermissionsMeta, &m.F[fDashboard_Permissions])
		}
	}
	lv = permLevels["genie_spaces"]
	dropsRun = dropsRun || len(res.GenieSpaces) > 0
	for k, r := range res.GenieSpaces {
		if m := rm.GenieSpacesMeta[k]; r != nil && m != nil {
			applyPermissions(s, c, "genie_spaces", k, &lv, &r.Permissions, &m.PermissionsMeta, &m.F[fGenieSpace_Permissions])
		}
	}
	lv = permLevels["genie_agents"]
	dropsRun = dropsRun || len(res.GenieAgents) > 0
	for k, r := range res.GenieAgents {
		if m := rm.GenieAgentsMeta[k]; r != nil && m != nil {
			applyPermissions(s, c, "genie_agents", k, &lv, &r.Permissions, &m.PermissionsMeta, &m.F[fGenieAgent_Permissions])
		}
	}
	lv = permLevels["apps"]
	dropsRun = dropsRun || len(res.Apps) > 0
	for k, r := range res.Apps {
		if m := rm.AppsMeta[k]; r != nil && m != nil {
			applyPermissions(s, c, "apps", k, &lv, &r.Permissions, &m.PermissionsMeta, &m.F[fApp_Permissions])
		}
	}
	lv = permLevels["secret_scopes"]
	dropsRun = dropsRun || len(res.SecretScopes) > 0
	for k, r := range res.SecretScopes {
		if m := rm.SecretScopesMeta[k]; r != nil && m != nil {
			applyPermissions(s, c, "secret_scopes", k, &lv, &r.Permissions, &m.PermissionsMeta, &m.F[fSecretScope_Permissions])
		}
	}
	lv = permLevels["alerts"]
	for k, r := range res.Alerts {
		if m := rm.AlertsMeta[k]; r != nil && m != nil {
			applyPermissions(s, c, "alerts", k, &lv, &r.Permissions, &m.PermissionsMeta, &m.F[fAlert_Permissions])
		}
	}
	lv = permLevels["sql_warehouses"]
	for k, r := range res.SqlWarehouses {
		if m := rm.SqlWarehousesMeta[k]; r != nil && m != nil {
			applyPermissions(s, c, "sql_warehouses", k, &lv, &r.Permissions, &m.PermissionsMeta, &m.F[fSqlWarehouse_Permissions])
		}
	}
	lv = permLevels["database_instances"]
	dropsRun = dropsRun || len(res.DatabaseInstances) > 0
	for k, r := range res.DatabaseInstances {
		if m := rm.DatabaseInstancesMeta[k]; r != nil && m != nil {
			applyPermissions(s, c, "database_instances", k, &lv, &r.Permissions, &m.PermissionsMeta, &m.F[fDatabaseInstance_Permissions])
		}
	}
	lv = permLevels["postgres_projects"]
	dropsRun = dropsRun || len(res.PostgresProjects) > 0
	for k, r := range res.PostgresProjects {
		if m := rm.PostgresProjectsMeta[k]; r != nil && m != nil {
			applyPermissions(s, c, "postgres_projects", k, &lv, &r.Permissions, &m.PermissionsMeta, &m.F[fPostgresProject_Permissions])
		}
	}
	lv = permLevels["vector_search_endpoints"]
	dropsRun = dropsRun || len(res.VectorSearchEndpoints) > 0
	for k, r := range res.VectorSearchEndpoints {
		if m := rm.VectorSearchEndpointsMeta[k]; r != nil && m != nil {
			applyPermissions(s, c, "vector_search_endpoints", k, &lv, &r.Permissions, &m.PermissionsMeta, &m.F[fVectorSearchEndpoint_Permissions])
		}
	}
	lv = permLevels["clusters"]
	for k, r := range res.Clusters {
		if m := rm.ClustersMeta[k]; r != nil && m != nil {
			applyPermissions(s, c, "clusters", k, &lv, &r.Permissions, &m.PermissionsMeta, &m.F[fCluster_Permissions])
		}
	}
	lv = permLevels["instance_pools"]
	dropsRun = dropsRun || len(res.InstancePools) > 0
	for k, r := range res.InstancePools {
		if m := rm.InstancePoolsMeta[k]; r != nil && m != nil {
			applyPermissions(s, c, "instance_pools", k, &lv, &r.Permissions, &m.PermissionsMeta, &m.F[fInstancePool_Permissions])
		}
	}
	return dropsRun
}

// stepPermissionAdvice are the checks of the top-level permissions and run_as that read the final
// workspace paths (Go PermissionDiagnostics and ValidateSharedRootPermissions).
//
//spec:claims permissions#check#1
//spec:claims run_as#check#8
//spec:claims run_as#check#9
//spec:claims run_as#check#10
//spec:claims workspace.root_path#check#7
//spec:reads permissions run_as workspace.root_path workspace.file_path workspace.sync_mode bundle variables
func (s *state) stepPermissionAdvice() {
	// Go gives this advice late in the phase, which an error before it ends.
	if s.failed() {
		return
	}
	me := s.userName()
	perms := s.cfg.Permissions
	s.runAsAccess(me)

	if len(perms) > 0 && s.in.User != nil && !s.canManageBundle(me) {
		identityType := "user_name"
		if iamutil.IsServicePrincipalName(me) {
			identityType = "service_principal_name"
		}
		s.report(stepRule("permissions#check#1"), diag.Recommendation,
			fmt.Sprintf("permissions section should explicitly include the current deployment identity '%s' or one of its groups\n"+
				"If it is not included, CAN_MANAGE permissions are only applied if the present identity is used to deploy.\n\n"+
				"Consider using a adding a top-level permissions section such as the following:\n\n"+
				"  permissions:\n"+
				"    - %s: %s\n"+
				"      level: CAN_MANAGE\n\n"+
				"See https://docs.databricks.com/dev-tools/bundles/permissions.html to learn more about permission configuration.",
				me, identityType, me),
			s.root.F[fRoot_Permissions].Pos(s.meta), "permissions")
		s.diags[len(s.diags)-1].ID = diag.PermissionNotIncluded
	}

	root := s.cfg.Workspace.RootPath
	if strings.HasPrefix(root, "/Workspace/Shared/") {
		users := slices.ContainsFunc(perms, func(p resources.Permission) bool {
			return s.text(p.GroupName) == "users" && s.text(string(p.Level)) == levelCanManage
		})
		if !users {
			s.reportDetail(stepRule("workspace.root_path#check#7"), diag.Warning,
				fmt.Sprintf("the bundle root path %s is writable by all workspace users", root),
				"The bundle is configured to use /Workspace/Shared, which will give read/write access to all users. If this is intentional, add CAN_MANAGE for 'group_name: users' permission to your bundle configuration. If the deployment should be restricted, move it to a restricted folder such as /Workspace/Users/<username or principal name>. For more information, see https://docs.databricks.com/dev-tools/bundles/faqs#move-off-shared",
				Pos{}, "workspace", "root_path")
		}
	}
}

// canManageBundle reports whether a top-level entry gives CAN_MANAGE to the deploying user or to one
// of its groups.
func (s *state) canManageBundle(me string) bool {
	for i := range s.cfg.Permissions {
		p := &s.cfg.Permissions[i]
		if s.text(string(p.Level)) != levelCanManage {
			continue
		}
		if s.text(p.UserName) == me || s.text(p.ServicePrincipalName) == me {
			return true
		}
		group := s.text(p.GroupName)
		for _, g := range s.in.User.Groups {
			if g.Display == group {
				return true
			}
		}
	}
	return false
}

// runAsAccess warns when the run_as identity, other than the deploying user, may not read the
// deployed files: only the first warning that applies is given (Go runAsAccessDiagnostics).
func (s *state) runAsAccess(me string) {
	runAs := s.cfg.RunAs
	if runAs == nil {
		return
	}
	user, sp, group := s.text(runAs.UserName), s.text(runAs.ServicePrincipalName), s.text(runAs.GroupName)
	identityType, identity := "user_name", user
	if sp != "" {
		identityType, identity = "service_principal_name", sp
	} else if group != "" {
		identityType, identity = "group_name", group
	}
	if identityType != "group_name" && identity == me {
		return
	}
	pos := s.root.F[fRoot_RunAs].Pos(s.meta)
	if s.cfg.Workspace.SyncMode == "in-place" {
		s.reportDetail(stepRule("run_as#check#8"), diag.Warning,
			fmt.Sprintf("run_as identity %q may not be able to read source-linked files", identity),
			"Source-linked deployments read files from the source workspace folder. Grant the run_as identity CAN_READ access to that folder; top-level bundle permissions do not manage source-linked files.",
			pos, "run_as")
		return
	}
	if filePath := s.cfg.Workspace.FilePath; strings.HasPrefix(filePath, "/Workspace/Shared/") {
		s.reportDetail(stepRule("run_as#check#9"), diag.Warning,
			fmt.Sprintf("run_as identity %q may not be able to read files in /Workspace/Shared", identity),
			fmt.Sprintf("Check that the run_as identity has CAN_READ access to %s. Top-level bundle permissions do not manage files in /Workspace/Shared.", filePath),
			pos, "run_as")
		return
	}
	for i := range s.cfg.Permissions {
		p := &s.cfg.Permissions[i]
		if s.text(p.UserName) == user && s.text(p.GroupName) == group && s.text(p.ServicePrincipalName) == sp {
			return
		}
	}
	s.reportDetail(stepRule("run_as#check#10"), diag.Warning,
		fmt.Sprintf("run_as identity %q is not in bundle top-level permissions", identity),
		fmt.Sprintf("Add a top-level permission so this identity can access deployed files and resources:\n"+
			"  permissions:\n"+
			"    - %s: %s\n"+
			"      level: CAN_VIEW", identityType, identity),
		pos, "run_as")
}
