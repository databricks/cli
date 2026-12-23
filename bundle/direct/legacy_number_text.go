package direct

import (
	"fmt"
	"maps"
	"slices"
	"strconv"
	"strings"

	"github.com/databricks/cli/bundle/config"
	"github.com/databricks/cli/bundle/deployplan"
	"github.com/databricks/cli/bundle/direct/dresources"
	"github.com/databricks/cli/libs/diag"
	"github.com/databricks/cli/libs/dyn"
	"github.com/databricks/cli/libs/structs/structaccess"
	"github.com/databricks/cli/libs/structs/structdiff"
	"github.com/databricks/cli/libs/structs/structpath"
)

// Earlier CLI versions formatted a number written unquoted in a string field (`name: 007`
// was "7"); this version keeps it as written. For a deployed resource, the planner compares
// each change with the state those versions would deploy: a change that goes away there comes
// only from the new text. Such a change to the resource's identity fails the plan, since
// applying it would recreate or rename the resource; a change to job_run trigger values is
// skipped, since the run would otherwise fire again only because of the upgrade.

// legacyNumberState is the desired state of a resource as earlier CLI versions would deploy
// it, with the strings that differ from the current configuration.
type legacyNumberState struct {
	state any
	texts []config.LegacyNumberText
}

var jobRunValueTriggersPath = structpath.MustParsePath("lifecycle.triggers_state.on_value_change")

// recordLegacyState computes what earlier CLI versions would deploy for node, if it can
// differ from newState. legacyRoot is the configuration with legacy texts, or nil if no
// string differs.
func (b *DeploymentBundle) recordLegacyState(node string, adapter *dresources.Adapter, configRoot, legacyRoot *config.Root, newState any) error {
	texts, err := configRoot.LegacyNumberTexts(dyn.MustPathFromString(node))
	if err != nil {
		return err
	}
	triggers := b.LegacyJobRunValueTriggers[strings.TrimPrefix(node, "resources.job_runs.")]
	if !strings.HasPrefix(node, "resources.job_runs.") {
		triggers = nil
	}
	if len(texts) == 0 && triggers == nil {
		return nil
	}

	root := configRoot
	if len(texts) > 0 && legacyRoot != nil {
		root = legacyRoot
	}
	input, err := root.GetResourceConfig(node)
	if err != nil {
		return err
	}
	sv, err := adapter.PrepareInputConfig(input, node)
	if err != nil {
		return err
	}
	state, err := adapter.PrepareState(sv.Value)
	if err != nil {
		return err
	}
	if err := unescapeRefs(state); err != nil {
		return err
	}
	if triggers != nil {
		if err := structaccess.Set(state, jobRunValueTriggersPath, triggers); err != nil {
			return err
		}
	}

	same, err := structdiff.GetStructDiff(newState, state, adapter.KeyedSlices())
	if err != nil {
		return err
	}
	if len(same) == 0 {
		return nil
	}
	if b.legacyStates == nil {
		b.legacyStates = make(map[string]*legacyNumberState)
	}
	b.legacyStates[node] = &legacyNumberState{state: state, texts: texts}
	return nil
}

// checkLegacyNumberChanges finds the changes of a deployed resource that come only from
// keeping unquoted numbers as written: the saved state equals what earlier versions would
// deploy. It skips those to job_run trigger values and returns an error for those to the
// resource's identity.
func checkLegacyNumberChanges(resourceKey string, adapter *dresources.Adapter, legacy *legacyNumberState, changes deployplan.Changes) (diag.Diagnostics, error) {
	legacyState, err := dresources.CompactState(adapter.ResourceConfig(), legacy.state)
	if err != nil {
		return nil, err
	}

	var diags diag.Diagnostics
	for _, pathString := range slices.Sorted(maps.Keys(changes)) {
		ch := changes[pathString]
		if ch.Action == deployplan.Skip || structdiff.IsEqual(ch.Old, ch.New) {
			continue
		}
		path, err := structpath.ParsePath(pathString)
		if err != nil {
			return nil, err
		}
		// A key that earlier versions would not deploy reads as missing.
		legacyValue, _ := structaccess.Get(legacyState, path)
		if !structdiff.IsEqual(ch.Old, legacyValue) {
			continue
		}

		if path.HasPrefix(jobRunValueTriggersPath) {
			ch.Action = deployplan.Skip
			ch.Reason = deployplan.ReasonLegacyNumberText
			continue
		}

		var verb string
		switch {
		case ch.Action == deployplan.Recreate:
			verb = "recreate"
		case ch.ChangesID:
			verb = "rename"
		default:
			// Any other update changes the value the resource has, as the configuration asks.
			continue
		}
		diags = append(diags, legacyNumberDiag(resourceKey, pathString, verb, ch, legacy.texts))
	}
	return diags, nil
}

func legacyNumberDiag(resourceKey, field, verb string, ch *deployplan.ChangeDesc, texts []config.LegacyNumberText) diag.Diagnostic {
	newText, oldText := fmt.Sprint(ch.New), fmt.Sprint(ch.Old)
	var causes []config.LegacyNumberText
	for _, t := range texts {
		if strings.Contains(newText, t.Text) && strings.Contains(oldText, t.Legacy) {
			causes = append(causes, t)
		}
	}

	detail := fmt.Sprintf("Earlier CLI versions deployed %s as %q. This version keeps unquoted numbers as written, which makes it %q and would %s the resource.\n", field, oldText, newText, verb)
	var locations []diag.Location
	var keep, renew []string
	for _, c := range causes {
		detail += fmt.Sprintf("\n  %s: %s, which earlier versions read as %q", c.Path, c.Text, c.Legacy)
		keep = append(keep, strconv.Quote(c.Legacy))
		renew = append(renew, strconv.Quote(c.Text))
		if c.Location.File != "" {
			locations = append(locations, c.Location)
		}
	}
	if len(causes) > 0 {
		detail += "\n"
	} else {
		keep, renew = []string{strconv.Quote(oldText)}, []string{strconv.Quote(newText)}
	}
	detail += fmt.Sprintf("\nTo keep the deployed resource, quote the number as earlier versions read it: %s. To %s it, quote the number as written: %s.",
		strings.Join(keep, ", "), verb, strings.Join(renew, ", "))

	return diag.Diagnostic{
		Severity:  diag.Error,
		Summary:   fmt.Sprintf("%s: an unquoted number would %s the deployed resource", resourceKey, verb),
		Detail:    detail,
		Locations: locations,
	}
}
