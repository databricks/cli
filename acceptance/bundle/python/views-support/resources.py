from databricks.bundles.core import Resources


def load_resources() -> Resources:
    resources = Resources()

    resources.add_view(
        "my_view_2",
        {
            "catalog_name": "main",
            "schema_name": "default",
            "name": "my_view_2",
            "warehouse_id": "abc123",
            "comment": "My view (2)",
            "schema_binding": "BINDING",
            "properties": {"team": "sales"},
            "query": "SELECT 2 AS id",
        },
    )

    return resources
