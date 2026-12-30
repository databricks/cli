from dataclasses import replace

from databricks.bundles.core import postgres_catalog_mutator
from databricks.bundles.postgres_catalogs import PostgresCatalog


@postgres_catalog_mutator
def update_postgres_catalog(resource: PostgresCatalog) -> PostgresCatalog:
    assert isinstance(resource.catalog_id, str)

    return replace(resource, catalog_id=f"{resource.catalog_id}_updated")
