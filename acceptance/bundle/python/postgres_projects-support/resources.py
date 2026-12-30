from databricks.bundles.core import Resources


def load_resources() -> Resources:
    resources = Resources()

    resources.add_postgres_project(
        "my_postgres_project_2",
        {"project_id": "test-project-2"},
    )

    return resources
