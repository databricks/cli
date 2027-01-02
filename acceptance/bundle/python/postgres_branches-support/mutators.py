from dataclasses import replace

from databricks.bundles.core import postgres_branch_mutator
from databricks.bundles.postgres_branches import PostgresBranch


@postgres_branch_mutator
def update_postgres_branch(resource: PostgresBranch) -> PostgresBranch:
    assert isinstance(resource.branch_id, str)

    return replace(resource, branch_id=f"{resource.branch_id}-updated")
