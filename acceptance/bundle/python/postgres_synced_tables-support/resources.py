from databricks.bundles.core import Resources


def load_resources() -> Resources:
    resources = Resources()

    resources.add_postgres_synced_table(
        "my_postgres_synced_table_2",
        {
            "synced_table_id": "lakebase.public.trips_2",
            "source_table_full_name": "main.raw.trips",
            "primary_key_columns": ["id"],
            "scheduling_policy": "SNAPSHOT",
        },
    )

    return resources
