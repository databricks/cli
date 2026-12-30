from databricks.bundles.core import Resources


def load_resources() -> Resources:
    resources = Resources()

    resources.add_postgres_catalog(
        "my_postgres_catalog_2",
        {
            "catalog_id": "test_catalog_2",
            "postgres_database": "appdb",
            "branch": "projects/test-project/branches/production",
        },
    )

    return resources
