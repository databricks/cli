from databricks.bundles.core import Resources


def load_resources() -> Resources:
    resources = Resources()

    resources.add_postgres_role(
        "my_postgres_role_2",
        {"role_id": "test-role-2", "parent": "projects/test-project/branches/production", "postgres_role": "app_role"},
    )

    return resources
