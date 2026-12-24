package direct

import (
	"fmt"
	"maps"
	"slices"
	"strings"

	"github.com/databricks/cli/bundle/config"
	"github.com/databricks/cli/bundle/deployplan"
	"github.com/databricks/cli/libs/diag"
	"github.com/databricks/cli/libs/structs/structaccess"
	"github.com/databricks/cli/libs/structs/structpath"
)

// Earlier CLI versions formatted a number written unquoted in a string field (`name: 007`
// was "7"); this version keeps it as written (see config.LegacyNumberText). For a deployed
// resource, a change whose saved value is what earlier versions would produce for the new
// value comes only from that. On a field that is the resource's identity it fails the plan,
// since applying it would recreate or rename the resource; on job_run trigger values it is
// skipped, since the run would otherwise fire again only because of the upgrade.
//
// The comparison is on the values, not on paths in the configuration, so a name a mutator
// rewrote (the development-mode prefix), a field PrepareState renamed, or a value taken from
// another resource is covered as well.

var jobRunValueTriggersPath = structpath.MustParsePath("lifecycle.triggers_state.on_value_change")

// checkLegacyNumberChanges classifies the changes of a deployed resource that come only from
// keeping unquoted numbers as written. savedState and newState are the compacted saved and
// desired states the changes were computed from.
func checkLegacyNumberChanges(resourceKey string, texts []config.LegacyNumberText, savedState, newState any, changes deployplan.Changes) diag.Diagnostics {
	if len(texts) == 0 {
		return nil
	}

	skipLegacyTriggerChanges(texts, savedState, newState, changes)

	var diags diag.Diagnostics
	for _, field := range slices.Sorted(maps.Keys(changes)) {
		ch := changes[field]
		if isTriggerValueField(field) {
			// Decided for the whole map above: a map that really changed fires the run.
			continue
		}
		var verb string
		switch {
		case ch.Action == deployplan.Recreate:
			verb = "recreate"
		case ch.ChangesID:
			verb = "rename"
		default:
			// Any other update changes the value as the configuration asks.
			continue
		}
		oldText, ok1 := ch.Old.(string)
		newText, ok2 := ch.New.(string)
		if !ok1 || !ok2 || oldText == newText || !slices.Contains(config.LegacyCandidates(newText, texts), oldText) {
			continue
		}
		diags = append(diags, legacyNumberDiag(resourceKey, field, verb, oldText, newText, texts))
	}
	return diags
}

// skipLegacyTriggerChanges skips the changes to on_value_change when the saved map is what
// earlier versions would store for the new one: every trigger maps to a saved key and value
// that differ at most by the legacy text of the numbers in them. Any other change to the map
// keeps its action, so a real edit fires the run.
func skipLegacyTriggerChanges(texts []config.LegacyNumberText, savedState, newState any, changes deployplan.Changes) {
	var triggerFields []string
	for field := range changes {
		if isTriggerValueField(field) {
			triggerFields = append(triggerFields, field)
		}
	}
	if len(triggerFields) == 0 {
		return
	}

	saved, _ := structaccess.Get(savedState, jobRunValueTriggersPath)
	current, _ := structaccess.Get(newState, jobRunValueTriggersPath)
	savedMap, ok1 := saved.(map[string]string)
	currentMap, ok2 := current.(map[string]string)
	if !ok1 || !ok2 || !legacyEqualMaps(savedMap, currentMap, texts) {
		return
	}
	for _, field := range triggerFields {
		changes[field].Action = deployplan.Skip
		changes[field].Reason = deployplan.ReasonLegacyNumberText
	}
}

func isTriggerValueField(field string) bool {
	path, err := structpath.ParsePath(field)
	return err == nil && path.HasPrefix(jobRunValueTriggersPath)
}

// legacyEqualMaps reports whether saved is what earlier versions would store for current.
func legacyEqualMaps(saved, current map[string]string, texts []config.LegacyNumberText) bool {
	if len(saved) != len(current) {
		return false
	}
	used := make(map[string]bool, len(saved))
	for key, value := range current {
		matched := false
		for _, savedKey := range append([]string{key}, config.LegacyCandidates(key, texts)...) {
			savedValue, ok := saved[savedKey]
			if !ok || used[savedKey] {
				continue
			}
			if savedValue == value || slices.Contains(config.LegacyCandidates(value, texts), savedValue) {
				used[savedKey] = true
				matched = true
				break
			}
		}
		if !matched {
			return false
		}
	}
	return true
}

func legacyNumberDiag(resourceKey, field, verb, oldText, newText string, texts []config.LegacyNumberText) diag.Diagnostic {
	causes := config.LegacyNumberCauses(newText, oldText, texts)

	detail := fmt.Sprintf("Earlier CLI versions deployed %s as %q. This version keeps unquoted numbers as written, which makes it %q and would %s the resource.\n", field, oldText, newText, verb)
	var locations []diag.Location
	var quoted []string
	var detailSb131 strings.Builder
	for _, c := range causes {
		hint := config.LegacyNumberHint(c, oldText)
		fmt.Fprintf(&detailSb131, "\n  %s: %s, which earlier versions read as %s", c.Path, c.Text, hint)
		quoted = append(quoted, hint)
		if c.Location.File != "" {
			locations = append(locations, c.Location)
		}
	}
	detail += detailSb131.String()
	if len(causes) > 0 {
		detail += "\n"
	}
	detail += fmt.Sprintf("\nTo keep the deployed resource, quote the number as earlier versions read it: %s. To %s it, quote the number as written.",
		strings.Join(quoted, ", "), verb)

	return diag.Diagnostic{
		Severity:  diag.Error,
		Summary:   fmt.Sprintf("%s: an unquoted number would %s the deployed resource", resourceKey, verb),
		Detail:    detail,
		Locations: locations,
	}
}
