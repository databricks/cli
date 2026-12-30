from databricks.bundles.core import Resources


def load_resources() -> Resources:
    resources = Resources()

    resources.add_postgres_branch(
        "my_postgres_branch_2",
        {"branch_id": "test-branch-2", "parent": "projects/test-project"},
    )

    return resources
