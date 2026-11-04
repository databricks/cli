from databricks.bundles.core import Resources


def load_resources() -> Resources:
    resources = Resources()

    resources.add_data_quality_monitor(
        "my_data_quality_monitor_2",
        {
            "object_type": "schema",
            "object_id": "my_schema_id_2",
            "anomaly_detection_config": {},
        },
    )

    return resources
