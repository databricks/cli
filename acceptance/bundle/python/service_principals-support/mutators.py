from dataclasses import replace

from databricks.bundles.core import service_principal_mutator
from databricks.bundles.service_principals import ServicePrincipal


@service_principal_mutator
def update_service_principal(service_principal: ServicePrincipal) -> ServicePrincipal:
    assert isinstance(service_principal.display_name, str)

    return replace(
        service_principal,
        display_name=f"{service_principal.display_name} (updated)",
    )
