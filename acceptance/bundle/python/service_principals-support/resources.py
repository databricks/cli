from databricks.bundles.core import Resources


def load_resources() -> Resources:
    resources = Resources()

    resources.add_service_principal(
        "my_service_principal_2",
        {
            "display_name": "my_service_principal_2",
            "entitlements": [{"value": "allow-cluster-create"}],
        },
    )

    return resources
