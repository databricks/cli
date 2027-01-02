package resourcemutator

import (
	"cmp"
	"context"
	"path"
	"slices"
	"strings"

	"github.com/databricks/cli/bundle"
	"github.com/databricks/cli/bundle/config"
	"github.com/databricks/cli/bundle/config/mutator"
	"github.com/databricks/cli/libs/diag"
	"github.com/databricks/cli/libs/structs/structpath"
	"github.com/databricks/cli/libs/textutil"
	"github.com/databricks/databricks-sdk-go/service/catalog"
	"github.com/databricks/databricks-sdk-go/service/dataquality"
	"github.com/databricks/databricks-sdk-go/service/jobs"
	"github.com/databricks/databricks-sdk-go/service/ml"
	"github.com/databricks/databricks-sdk-go/service/sql"
	"github.com/databricks/databricks-sdk-go/service/zeroops"
)

type applyPresets struct{}

// Apply all presets, e.g. the prefix presets that
// adds a prefix to all names of all resources.
func ApplyPresets() bundle.Mutator {
	return &applyPresets{}
}

type Tag struct {
	Key   string
	Value string
}

func (m *applyPresets) Name() string {
	return "ApplyPresets"
}

func (m *applyPresets) Apply(ctx context.Context, b *bundle.Bundle) diag.Diagnostics {
	var diags diag.Diagnostics

	if d := validatePauseStatus(b); d != nil {
		diags = diags.Extend(d)
	}

	r := b.Config.Resources
	t := b.Config.Presets
	prefix := t.NamePrefix

	b.Telemetry.PresetsNamePrefixIsSet = new(prefix != "")

	tags := toTagArray(t.Tags)

	// Jobs presets: Prefix, Tags, JobsMaxConcurrentRuns, TriggerPauseStatus
	for _, j := range r.Jobs {
		// Here and for other resources we follow the same approach for nil checks:
		// If resource itself is nil, ignore it (It is currently allowed, but should have generic check with location-enriched diagnostics that disallows nils anywhere).
		// If embedded pointer is nil, initialize it with empty struct. The fact that we embed pointer struct is implementation detail.
		// It will remain nil if there are no fields in it that are provided by users, but that maybe ok, users could be relying on presets or defaults.
		if j == nil {
			continue
		}
		j.Name = addPrefix(b, prefix, j.Name)
		if len(tags) > 0 {
			if j.Tags == nil {
				// Note: only create this map if tags is not empty, to avoid inserting "tags: {}" entry in the config
				j.Tags = make(map[string]string, len(tags))
			}
			for _, tag := range tags {
				if j.Tags[tag.Key] == "" {
					j.Tags[tag.Key] = tag.Value
				}
			}
		}
		if j.MaxConcurrentRuns == 0 {
			j.MaxConcurrentRuns = t.JobsMaxConcurrentRuns
		}
		if t.TriggerPauseStatus != "" {
			paused := jobs.PauseStatusPaused
			if t.TriggerPauseStatus == config.Unpaused {
				paused = jobs.PauseStatusUnpaused
			}

			if j.Schedule != nil && j.Schedule.PauseStatus == "" {
				j.Schedule.PauseStatus = paused
			}
			if j.Continuous != nil && j.Continuous.PauseStatus == "" {
				j.Continuous.PauseStatus = paused
			}
			if j.Trigger != nil && j.Trigger.PauseStatus == "" {
				j.Trigger.PauseStatus = paused
			}
			for i := range j.Triggers {
				if j.Triggers[i].PauseStatus == "" {
					j.Triggers[i].PauseStatus = paused
				}
			}
		}
	}

	// Pipelines presets: Prefix, PipelinesDevelopment
	for _, p := range r.Pipelines {
		if p == nil {
			continue
		}
		p.Name = addPrefix(b, prefix, p.Name)
		if config.IsExplicitlyEnabled(t.PipelinesDevelopment) {
			//nolint:staticcheck // SA1019: pipeline development is deprecated in the SDK but remains a supported bundle config field
			p.Development = true
		}
		if t.TriggerPauseStatus == config.Paused {
			//nolint:staticcheck // SA1019: pipeline continuous is deprecated in the SDK but remains a supported bundle config field
			p.Continuous = false
		}

		if len(tags) > 0 {
			if p.Tags == nil {
				// Note: only create this map if tags is not empty, to avoid inserting "tags: {}" entry in the config
				p.Tags = make(map[string]string, len(tags))
			}
			for _, tag := range tags {
				if p.Tags[tag.Key] == "" {
					p.Tags[tag.Key] = tag.Value
				}
			}
		}
	}

	// Models presets: Prefix, Tags
	for _, m := range r.Models {
		if m == nil {
			continue
		}
		m.Name = addPrefix(b, prefix, m.Name)
		for _, t := range tags {
			exists := slices.ContainsFunc(m.Tags, func(modelTag ml.ModelTag) bool {
				return modelTag.Key == t.Key
			})
			if !exists {
				// Only add this tag if the resource didn't include any tag that overrides its value.
				m.Tags = append(m.Tags, ml.ModelTag{Key: t.Key, Value: t.Value})
			}
		}
	}

	// Experiments presets: Prefix, Tags
	for _, e := range r.Experiments {
		if e == nil {
			continue
		}
		if !refersToPrefixedName(b, e.Name) {
			filepath := e.Name
			dir := path.Dir(filepath)
			base := path.Base(filepath)
			if dir == "." {
				e.Name = prefix + base
			} else {
				e.Name = dir + "/" + prefix + base
			}
		}
		for _, t := range tags {
			exists := false
			for _, experimentTag := range e.Tags {
				if experimentTag.Key == t.Key {
					exists = true
					break
				}
			}
			if !exists {
				e.Tags = append(e.Tags, ml.ExperimentTag{Key: t.Key, Value: t.Value})
			}
		}
	}

	// Model serving endpoint presets: Prefix
	for _, e := range r.ModelServingEndpoints {
		if e == nil {
			continue
		}
		e.Name = addPrefix(b, normalizePrefix(prefix), e.Name)

		// As of 2024-06, model serving endpoints don't yet support tags
	}

	// Registered models presets: Prefix
	for _, m := range r.RegisteredModels {
		if m == nil {
			continue
		}
		m.Name = addPrefix(b, normalizePrefix(prefix), m.Name)

		// As of 2024-06, registered models don't yet support tags
	}

	// Quality monitors presets: Schedule
	if t.TriggerPauseStatus == config.Paused {
		for _, q := range r.QualityMonitors {
			if q == nil {
				continue
			}
			// Remove all schedules from monitors, since they don't support pausing/unpausing.
			// Quality monitors might support the "pause" property in the future, so at the
			// CLI level we do respect that property if it is set to "unpaused."
			if q.Schedule != nil && q.Schedule.PauseStatus != catalog.MonitorCronSchedulePauseStatusUnpaused {
				q.Schedule = nil
			}
		}
		// Same as quality monitors: the schedule's pause_status is read-only, so a
		// paused preset can only drop the schedule.
		for _, m := range r.DataQualityMonitors {
			if m == nil || m.DataProfilingConfig == nil {
				continue
			}
			s := m.DataProfilingConfig.Schedule
			if s != nil && s.PauseStatus != dataquality.CronSchedulePauseStatusCronSchedulePauseStatusUnpaused {
				m.DataProfilingConfig.Schedule = nil
			}
		}
	}

	// Schemas: Prefix
	for _, s := range r.Schemas {
		if skipNamePrefixForSchema(b) {
			break
		}

		if s == nil {
			continue
		}
		s.Name = addPrefix(b, normalizePrefix(prefix), s.Name)
		// HTTP API for schemas doesn't yet support tags. It's only supported in
		// the Databricks UI and via the SQL API.
	}

	// Clusters: Prefix, Tags
	for _, c := range r.Clusters {
		if c == nil {
			continue
		}
		c.ClusterName = addPrefix(b, prefix, c.ClusterName)
		if len(tags) > 0 {
			if c.CustomTags == nil {
				c.CustomTags = make(map[string]string, len(tags))
			}
			for _, tag := range tags {
				normalizedKey := b.Tagging.NormalizeKey(tag.Key)
				normalizedValue := b.Tagging.NormalizeValue(tag.Value)
				if _, ok := c.CustomTags[normalizedKey]; !ok {
					c.CustomTags[normalizedKey] = normalizedValue
				}
			}
		}
	}

	// Instance Pools: Prefix, Tags
	for _, pool := range r.InstancePools {
		if pool == nil {
			continue
		}
		pool.InstancePoolName = addPrefix(b, prefix, pool.InstancePoolName)
		if len(tags) > 0 {
			if pool.CustomTags == nil {
				pool.CustomTags = make(map[string]string, len(tags))
			}
			for _, tag := range tags {
				k := b.Tagging.NormalizeKey(tag.Key)
				v := b.Tagging.NormalizeValue(tag.Value)
				if _, ok := pool.CustomTags[k]; !ok {
					pool.CustomTags[k] = v
				}
			}
		}
	}

	// Dashboards: Prefix
	for _, dashboard := range r.Dashboards {
		if dashboard == nil {
			continue
		}
		dashboard.DisplayName = addPrefix(b, prefix, dashboard.DisplayName)
	}

	// Genie Spaces: Prefix
	for _, genieSpace := range r.GenieSpaces {
		if genieSpace == nil {
			continue
		}
		genieSpace.Title = addPrefix(b, prefix, genieSpace.Title)
	}

	// Genie Agents: Prefix
	for _, genieAgent := range r.GenieAgents {
		if genieAgent == nil {
			continue
		}
		genieAgent.DisplayName = addPrefix(b, prefix, genieAgent.DisplayName)
	}

	// ZeroOps Agents: Prefix, TriggerPauseStatus
	// Keep zero_ops_agent_id stable so a prefix change doesn't recreate the agent.
	for _, agent := range r.ZeroOpsAgents {
		if agent == nil {
			continue
		}
		agent.DisplayName = addPrefix(b, prefix, agent.DisplayName)
		if t.TriggerPauseStatus != "" && agent.PauseStatus == "" {
			agent.PauseStatus = zeroops.ZeroOpsAgentPauseStatusPaused
			if t.TriggerPauseStatus == config.Unpaused {
				agent.PauseStatus = zeroops.ZeroOpsAgentPauseStatusUnpaused
			}
		}
	}

	// Apps: No presets

	// Alerts: Prefix, TriggerPauseStatus
	for _, a := range r.Alerts {
		if a == nil {
			continue
		}
		a.DisplayName = addPrefix(b, prefix, a.DisplayName)
		mutator.ApplyAlertTriggerPauseStatus(&a.AlertV2, t.TriggerPauseStatus)
	}

	// SQL Warehouses: Prefix, Tags
	for _, w := range r.SqlWarehouses {
		if w == nil {
			continue
		}
		w.Name = addPrefix(b, prefix, w.Name)
		if len(tags) > 0 {
			if w.Tags == nil {
				w.Tags = &sql.EndpointTags{}
			}
			for _, tag := range tags {
				normalizedKey := b.Tagging.NormalizeKey(tag.Key)
				normalizedValue := b.Tagging.NormalizeValue(tag.Value)

				// Check if the tag already exists
				exists := false
				for _, t := range w.Tags.CustomTags {
					if t.Key == normalizedKey {
						exists = true
						break
					}
				}

				if !exists {
					w.Tags.CustomTags = append(w.Tags.CustomTags, sql.EndpointTagPair{
						Key:   normalizedKey,
						Value: normalizedValue,
					})
				}
			}
		}
	}

	// Cluster Policies: Prefix. The policy name is a user-facing display name
	// (unique, 1-100 chars), not the API id (policy_id), so prefixing it in dev
	// mode avoids collisions between developers without changing identity.
	for _, cp := range r.ClusterPolicies {
		if cp == nil {
			continue
		}
		cp.Name = addPrefix(b, prefix, cp.Name)
	}

	// Vector Search Endpoints: no prefix. The endpoint name is the primary key
	// (it's what GET/UPDATE/DELETE address by), so prefixing it would change
	// the resource's identity rather than just its display name.

	// Vector Search Indexes: no prefix. The 3-part UC name (catalog.schema.index)
	// is the API primary key (CreateIndex addresses by name and DoCreate returns
	// it as the deployment id), so prefixing would change the resource's
	// identity rather than just its display name.

	return diags
}

func validatePauseStatus(b *bundle.Bundle) diag.Diagnostics {
	p := b.Config.Presets.TriggerPauseStatus
	if p == "" || p == config.Paused || p == config.Unpaused {
		return nil
	}
	return diag.Diagnostics{{
		Summary:   "Invalid value for trigger_pause_status, should be PAUSED or UNPAUSED",
		Severity:  diag.Error,
		Locations: []diag.Location{b.Config.GetLocation("presets.trigger_pause_status")},
	}}
}

// toTagArray converts a map of tags to an array of tags.
// We sort tags so ensure stable ordering.
func toTagArray(tags map[string]string) []Tag {
	var tagArray []Tag
	if tags == nil {
		return tagArray
	}
	for key, value := range tags {
		tagArray = append(tagArray, Tag{Key: key, Value: value})
	}
	slices.SortFunc(tagArray, func(a, b Tag) int {
		return cmp.Compare(a.Key, b.Key)
	})
	return tagArray
}

// prefixedNameFields maps a resource type to the name field that ApplyPresets prefixes. Keep it in
// sync with the loops in Apply: TestPrefixedNameFieldsMatchApply checks every resource type.
var prefixedNameFields = map[string]string{
	"jobs":                    "name",
	"pipelines":               "name",
	"models":                  "name",
	"experiments":             "name",
	"model_serving_endpoints": "name",
	"registered_models":       "name",
	"schemas":                 "name",
	"clusters":                "cluster_name",
	"instance_pools":          "instance_pool_name",
	"dashboards":              "display_name",
	"genie_spaces":            "title",
	"genie_agents":            "display_name",
	"zero_ops_agents":         "display_name",
	"alerts":                  "display_name",
	"sql_warehouses":          "name",
	"cluster_policies":        "name",
}

// normalizedPrefixTypes are the resource types whose names get normalizePrefix(prefix), which
// is empty for a prefix without letters or digits, such as "_".
var normalizedPrefixTypes = map[string]bool{
	"model_serving_endpoints": true,
	"registered_models":       true,
	"schemas":                 true,
}

// addPrefix returns name with prefix, except when name is a reference to a name that
// is prefixed too.
func addPrefix(b *bundle.Bundle, prefix, name string) string {
	if refersToPrefixedName(b, name) {
		return name
	}
	return prefix + name
}

// refersToPrefixedName reports whether name is a pure reference to a name that
// ApplyPresets prefixes too, e.g. "${resources.jobs.base.name}". The referenced
// value already has the prefix, so prefixing the reference would add it twice.
func refersToPrefixedName(b *bundle.Bundle, name string) bool {
	ref, ok := structpath.PureReferenceToPath(name)
	if !ok || ref.Len() != 4 {
		return false
	}
	p := ref.AsSlice()
	root, _ := p[0].DotString()
	resourceType, _ := p[1].DotString()
	key, _ := p[3].DotString()
	if root != "resources" {
		return false
	}
	if resourceType == "schemas" && skipNamePrefixForSchema(b) {
		return false
	}
	if normalizedPrefixTypes[resourceType] && normalizePrefix(b.Config.Presets.NamePrefix) == "" {
		return false
	}
	field, ok := prefixedNameFields[resourceType]
	return ok && key == field
}

func skipNamePrefixForSchema(b *bundle.Bundle) bool {
	return b.Config.Experimental != nil && config.IsExplicitlyEnabled(b.Config.Experimental.SkipNamePrefixForSchema)
}

// normalizePrefix prefixes strings like '[dev lennart] ' to 'dev_lennart_'.
// We leave unicode letters and numbers but remove all "special characters."
func normalizePrefix(prefix string) string {
	prefix = strings.ReplaceAll(prefix, "[", "")
	prefix = strings.Trim(prefix, " ")

	// If the prefix ends with a ']', we add an underscore to the end.
	// This makes sure that we get names like "dev_user_endpoint" instead of "dev_userendpoint"
	suffix := ""
	if strings.HasSuffix(prefix, "]") {
		suffix = "_"
	}

	return textutil.NormalizeString(prefix) + suffix
}
