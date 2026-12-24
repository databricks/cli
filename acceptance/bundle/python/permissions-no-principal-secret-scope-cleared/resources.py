from databricks.bundles.core import Resources


def load_resources() -> Resources:
    resources = Resources()

    resources.add_secret_scope(
        "my_scope",
        {
            "name": "my_scope",
            "backend_type": "DATABRICKS",
        },
    )

    return resources
