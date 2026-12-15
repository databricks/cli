package paths

import (
	"testing"

	"github.com/databricks/cli/bundle/config"
	"github.com/databricks/cli/bundle/config/resources"
	"github.com/databricks/cli/libs/dyn"
	"github.com/stretchr/testify/assert"
)

func TestVisitViewPaths(t *testing.T) {
	root := config.Root{
		Resources: config.Resources{
			Views: map[string]*resources.View{
				"view0": {
					FilePath: "orders.sql",
				},
			},
			MetricViews: map[string]*resources.MetricView{
				"metric_view0": {
					FilePath: "orders.metricview.yaml",
				},
			},
		},
	}

	actual := collectVisitedPaths(t, root, VisitViewPaths)
	expected := []dyn.Path{
		dyn.MustPathFromString("resources.views.view0.file_path"),
		dyn.MustPathFromString("resources.metric_views.metric_view0.file_path"),
	}

	assert.ElementsMatch(t, expected, actual)
}
