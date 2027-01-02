from dataclasses import replace

from databricks.bundles.core import postgres_database_mutator
from databricks.bundles.postgres_databases import PostgresDatabase


@postgres_database_mutator
def update_postgres_database(resource: PostgresDatabase) -> PostgresDatabase:
    assert isinstance(resource.database_id, str)

    return replace(resource, database_id=f"{resource.database_id}-updated")
