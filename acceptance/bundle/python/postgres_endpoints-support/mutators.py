from dataclasses import replace

from databricks.bundles.core import postgres_endpoint_mutator
from databricks.bundles.postgres_endpoints import PostgresEndpoint


@postgres_endpoint_mutator
def update_postgres_endpoint(resource: PostgresEndpoint) -> PostgresEndpoint:
    assert isinstance(resource.endpoint_id, str)

    return replace(resource, endpoint_id=f"{resource.endpoint_id}-updated")
