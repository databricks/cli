from dataclasses import replace

from databricks.bundles.core import postgres_synced_table_mutator
from databricks.bundles.postgres_synced_tables import PostgresSyncedTable


@postgres_synced_table_mutator
def update_postgres_synced_table(resource: PostgresSyncedTable) -> PostgresSyncedTable:
    assert isinstance(resource.synced_table_id, str)

    return replace(resource, synced_table_id=f"{resource.synced_table_id}_updated")
