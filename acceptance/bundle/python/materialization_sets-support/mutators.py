from dataclasses import replace

from databricks.bundles.core import materialization_set_mutator
from databricks.bundles.materialization_sets import MaterializationSet


@materialization_set_mutator
def update_materialization_set(
    materialization_set: MaterializationSet,
) -> MaterializationSet:
    # A set has no string field of its own, so the member's feature name is what a mutator can
    # observably change.
    members = list(materialization_set.materialized_features)
    first = members[0]
    assert isinstance(first.feature_name, str)

    return replace(
        materialization_set,
        materialized_features=[
            replace(first, feature_name=f"{first.feature_name}_updated"),
            *members[1:],
        ],
    )


@materialization_set_mutator
def clear_external_trigger(
    materialization_set: MaterializationSet,
) -> MaterializationSet:
    # Known limitation: Go restores an empty object that a mutator deletes (isOmitemptyDelete),
    # so the output keeps "external_trigger": {} for this member.
    members = [
        replace(m, external_trigger=None) if m.feature_name == "main.default.python_cleared_external_feature" else m
        for m in materialization_set.materialized_features
    ]

    return replace(materialization_set, materialized_features=members)
