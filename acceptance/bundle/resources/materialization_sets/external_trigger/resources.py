from databricks.bundles.core import Resources
from databricks.bundles.materialization_sets import (
    ExternalTrigger,
    MaterializedFeature,
    OfflineStoreConfig,
)


def load_resources() -> Resources:
    resources = Resources()
    resources.add_materialization_set(
        "set1",
        {
            "materialized_features": [
                MaterializedFeature(
                    feature_name="${resources.features.feata.full_name}",
                    offline_store_config=OfflineStoreConfig(
                        catalog_name="main",
                        schema_name="myschema",
                        table_name_prefix="external_offline",
                    ),
                    external_trigger=ExternalTrigger(),
                ),
                {
                    "feature_name": "${resources.features.featb.full_name}",
                    "offline_store_config": {
                        "catalog_name": "main",
                        "schema_name": "myschema",
                        "table_name_prefix": "external_offline",
                    },
                    "external_trigger": {},
                },
            ],
        },
    )
    return resources
