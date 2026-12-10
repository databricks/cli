import os

from databricks.bundles.core import Resources
from databricks.bundles.materialization_sets import (
    ExternalTrigger,
    MaterializationSet,
    MaterializedFeature,
    OfflineStoreConfig,
)

WITH_TRIGGER = os.getenv("WITH_TRIGGER") == "true"


def load_resources() -> Resources:
    resources = Resources()

    resources.add_materialization_set(
        "external_trigger",
        MaterializationSet(
            materialized_features=[
                MaterializedFeature(
                    feature_name="main.default.external_trigger_feature",
                    offline_store_config=OfflineStoreConfig(
                        catalog_name="main",
                        schema_name="default",
                        table_name_prefix="external_trigger_off",
                    ),
                    external_trigger=ExternalTrigger() if WITH_TRIGGER else None,
                ),
            ],
        ),
    )

    return resources
