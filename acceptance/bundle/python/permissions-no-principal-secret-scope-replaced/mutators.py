from dataclasses import replace

from databricks.bundles.core import secret_scope_mutator
from databricks.bundles.secret_scopes import SecretScope, SecretScopePermission


@secret_scope_mutator
def replace_permissions(scope: SecretScope) -> SecretScope:
    return replace(
        scope,
        permissions=[
            SecretScopePermission(level="READ", group_name="readers"),
            SecretScopePermission(level="WRITE"),
        ],
    )
