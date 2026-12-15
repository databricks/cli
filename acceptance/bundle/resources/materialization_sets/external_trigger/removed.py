from databricks.bundles.core import Resources


def load_resources() -> Resources:
    resources = Resources()
    resources.add_materialization_set(
        "set1",
        {
            "materialized_features": [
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
