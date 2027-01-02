import os
from dataclasses import replace

from databricks.bundles.core import dashboard_mutator
from databricks.bundles.dashboards import Dashboard


@dashboard_mutator
def edit_dashboard(dashboard: Dashboard) -> Dashboard:
    # MUTATOR_EDIT picks what the mutator changes, so one bundle covers every case.
    edit = os.environ["MUTATOR_EDIT"]
    if edit == "string":
        return replace(dashboard, serialized_dashboard='{"edited": true}')
    if edit == "list":
        return replace(dashboard, serialized_dashboard=[1])
    if edit == "switch":
        return replace(dashboard, file_path="other.lvdash.json", serialized_dashboard=None)
    if edit == "parent_path":
        return replace(dashboard, parent_path="shared/dashboards")
    if edit == "switch_keep_content":
        return replace(dashboard, file_path="other.lvdash.json")
    raise ValueError(edit)
