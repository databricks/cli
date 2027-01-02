from dataclasses import replace

from databricks.bundles.core import postgres_role_mutator
from databricks.bundles.postgres_roles import PostgresRole


@postgres_role_mutator
def update_postgres_role(resource: PostgresRole) -> PostgresRole:
    assert isinstance(resource.role_id, str)

    return replace(resource, role_id=f"{resource.role_id}-updated")
