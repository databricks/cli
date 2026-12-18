from dataclasses import replace

from databricks.bundles.core import materialization_set_mutator
from databricks.bundles.materialization_sets import MaterializationSet


@materialization_set_mutator
def update_materialization_set(materialization_set: MaterializationSet) -> MaterializationSet:
    members = list(materialization_set.materialized_features)
    first = members[0]
    return replace(
        materialization_set,
        materialized_features=[
            replace(first, offline_store_config=replace(first.offline_store_config, table_name_prefix="updated")),
            *members[1:],
        ],
    )
