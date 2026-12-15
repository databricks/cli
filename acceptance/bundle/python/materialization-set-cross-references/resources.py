from databricks.bundles.core import Resources


def load_resources() -> Resources:
    resources = Resources()
    resources.add_feature(
        "python_feature",
        {
            "full_name": "main.default.python_feature",
            "source": {"delta_table_source": {"full_name": "main.default.source"}},
            "function": {
                "aggregation_function": {
                    "count_function": {"input": "value"},
                    "time_window": {"sliding": {"window_duration": "604800s", "slide_duration": "86400s"}},
                }
            },
        },
    )
    resources.add_materialization_set(
        "python_set",
        {
            "materialized_features": [
                {
                    "feature_name": "main.default.yaml_feature",
                    "offline_store_config": {
                        "catalog_name": "main",
                        "schema_name": "default",
                        "table_name_prefix": "yaml_feature",
                    },
                    "cron_schedule_trigger": {"mode": "DERIVED"},
                    "notifications": {"on_failure": {"email_addresses": ["oncall@example.com"]}},
                },
                {
                    "feature_name": "${resources.features.yaml_feature.full_name}",
                    "online_store_config": {
                        "catalog_name": "main",
                        "schema_name": "default",
                        "online_store_name": "store",
                        "table_name_prefix": "yaml_feature",
                    },
                    "streaming_mode": {"mode": "STREAMING_MODE_TYPE_RTM"},
                    "notifications": {"on_failure": {"email_addresses": ["oncall@example.com"]}},  # STREAMING_EMAIL
                },
            ]
        },
    )
    return resources
