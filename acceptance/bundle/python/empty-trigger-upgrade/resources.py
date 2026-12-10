import os

from databricks.bundles.core import Resources
from databricks.bundles.materialization_sets import (
    ExternalTrigger,
    MaterializationSet,
    MaterializedFeature,
    OfflineStoreConfig,
    TableTrigger,
)

WITH_TRIGGERS = os.getenv("WITH_TRIGGERS") == "true"


def load_resources() -> Resources:
    resources = Resources()

    for trigger_field, trigger in [
        ("external_trigger", ExternalTrigger()),
        ("table_trigger", TableTrigger()),
    ]:
        resources.add_materialization_set(
            trigger_field,
            MaterializationSet(
                materialized_features=[
                    MaterializedFeature(
                        feature_name=f"main.default.{trigger_field}_feature",
                        offline_store_config=OfflineStoreConfig(
                            catalog_name="main",
                            schema_name="default",
                            table_name_prefix=f"{trigger_field}_off",
                        ),
                        **{trigger_field: trigger if WITH_TRIGGERS else None},
                    ),
                ],
            ),
        )

    return resources
