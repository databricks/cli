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
                MaterializedFeature(  # REMOVE_FEATA
                    feature_name="${resources.features.feata.full_name}",  # REMOVE_FEATA
                    offline_store_config=OfflineStoreConfig(  # REMOVE_FEATA
                        catalog_name="main",  # REMOVE_FEATA
                        schema_name="myschema",  # REMOVE_FEATA
                        table_name_prefix="external_offline",  # REMOVE_FEATA
                    ),  # REMOVE_FEATA
                    external_trigger=ExternalTrigger(),  # REMOVE_FEATA
                ),  # REMOVE_FEATA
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
