from dataclasses import replace

from databricks.bundles.core import metric_view_mutator
from databricks.bundles.metric_views import MetricView


@metric_view_mutator
def update_metric_view(metric_view: MetricView) -> MetricView:
    assert isinstance(metric_view.comment, str)

    return replace(metric_view, comment=f"{metric_view.comment} (updated)")
