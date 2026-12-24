from dataclasses import replace

from databricks.bundles.core import secret_scope_mutator
from databricks.bundles.secret_scopes import SecretScope


@secret_scope_mutator
def clear_permissions(scope: SecretScope) -> SecretScope:
    return replace(scope, permissions=[])
