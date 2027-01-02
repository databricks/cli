from databricks.bundles.core import Resources


def load_resources() -> Resources:
    resources = Resources()

    resources.add_postgres_endpoint(
        "my_postgres_endpoint_2",
        {
            "endpoint_id": "test-endpoint-2",
            "endpoint_type": "ENDPOINT_TYPE_READ_WRITE",
            "parent": "projects/test-project/branches/production",
        },
    )

    return resources
