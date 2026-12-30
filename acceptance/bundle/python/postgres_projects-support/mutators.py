from dataclasses import replace

from databricks.bundles.core import postgres_project_mutator
from databricks.bundles.postgres_projects import PostgresProject


@postgres_project_mutator
def update_postgres_project(resource: PostgresProject) -> PostgresProject:
    assert isinstance(resource.project_id, str)

    return replace(resource, project_id=f"{resource.project_id}-updated")
