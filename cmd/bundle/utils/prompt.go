package utils

import (
	"cmp"
	"context"
	"fmt"
	"slices"

	"github.com/databricks/cli/bundle"
	"github.com/databricks/cli/bundle/resources"
	"github.com/databricks/cli/libs/cmdio"
)

// PromptResource asks the user to pick one of the bundle's resources that pass
// the filters, plus any extra items, and returns the key of the selected item.
//
// Items are a list rather than a map keyed by title, because titles are built
// from resource names, which need not be unique: two jobs with the same name
// (or with no name) must both stay selectable.
func PromptResource(ctx context.Context, b *bundle.Bundle, label string, extra []cmdio.Tuple, filters ...resources.Filter) (string, error) {
	var items []cmdio.Tuple
	for k, ref := range resources.Completions(b, filters...) {
		title := fmt.Sprintf("%s: %s", ref.Description.SingularTitle, ref.Resource.GetName())
		items = append(items, cmdio.Tuple{Name: title, Id: k})
	}
	items = append(items, extra...)
	slices.SortFunc(items, func(a, b cmdio.Tuple) int {
		return cmp.Or(cmp.Compare(a.Name, b.Name), cmp.Compare(a.Id, b.Id))
	})
	return cmdio.SelectOrdered(ctx, items, label)
}
