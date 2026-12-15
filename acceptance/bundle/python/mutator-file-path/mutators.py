from dataclasses import replace

from databricks.bundles.alerts import Alert
from databricks.bundles.core import alert_mutator, dashboard_mutator, genie_space_mutator
from databricks.bundles.dashboards import Dashboard
from databricks.bundles.genie_spaces import GenieSpace


@dashboard_mutator
def update_dashboard(dashboard: Dashboard) -> Dashboard:
    return replace(dashboard, display_name=f"{dashboard.display_name} (updated)")


@genie_space_mutator
def update_genie_space(genie_space: GenieSpace) -> GenieSpace:
    return replace(genie_space, description=f"{genie_space.description} (updated)")


@alert_mutator
def update_alert(alert: Alert) -> Alert:
    return replace(alert, display_name=f"{alert.display_name} (updated)")
