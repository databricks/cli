from dataclasses import replace

from databricks.bundles.core import policy_mutator
from databricks.bundles.policies import Policy


@policy_mutator
def update_policy(policy: Policy) -> Policy:
    assert isinstance(policy.comment, str)

    return replace(policy, comment=f"{policy.comment} (updated)")
