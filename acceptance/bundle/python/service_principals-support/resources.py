from databricks.bundles.core import Resources
from databricks.bundles.service_principals import ServicePrincipal


def load_resources() -> Resources:
    resources = Resources()

    resources.add_service_principal(
        "my_service_principal_2",
        {
            "display_name": "my_service_principal_2",
            "entitlements": [{"value": "allow-cluster-create"}],
        },
    )

    resources.add_service_principal(
        "my_service_principal_3",
        ServicePrincipal(display_name="my_service_principal_3", entitlements=[]),
    )

    return resources
