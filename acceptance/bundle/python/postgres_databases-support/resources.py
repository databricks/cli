from databricks.bundles.core import Resources


def load_resources() -> Resources:
    resources = Resources()

    resources.add_postgres_database(
        "my_postgres_database_2",
        {
            "database_id": "test-database-2",
            "parent": "projects/test-project/branches/production",
            "role": "projects/test-project/branches/production/roles/app-role",
            "postgres_database": "app_db",
        },
    )

    return resources
