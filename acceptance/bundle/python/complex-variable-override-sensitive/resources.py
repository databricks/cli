from databricks.bundles.core import Resources


def load_resources() -> Resources:
    resources = Resources()

    resources.add_secret(
        "token",
        {
            "catalog_name": "main",
            "schema_name": "default",
            "name": "token",
            "value": "${var.creds.spark_env_vars.TOKEN}",
            "expire_time": "2030-01-01T00:00:00Z",
        },
    )

    return resources
