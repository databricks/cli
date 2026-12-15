# Externally triggered feature materialization

Declare `external_trigger: {}` on each batch member of a materialization set when another workflow decides when to materialize it. Creation provisions the materializations without an initial run or an automatic schedule. Deploying the bundle does not trigger a run: after its inputs are ready, the workflow calls the Feature Engineering `TriggerMaterializationSet` API with the set ID.

The referenced Feature View and destination catalog/schema must already exist or be declared in the bundle. Online materialization also requires an online store. Materialization creates its output tables. For example, an offline materialization of the bundle's `total` Feature View is:

```yaml
resources:
  materialization_sets:
    external_total:
      materialized_features:
        - feature_name: ${resources.features.total.full_name}
          offline_store_config:
            catalog_name: main
            schema_name: features
            table_name_prefix: total
          external_trigger: {}
```

Set exactly one trigger per member. To materialize the same feature online as well, add another member with `online_store_config` and `external_trigger: {}`. External triggers are supported for batch materializations in a set.

With Python bundles, register the loader in `databricks.yml`:

```yaml
python:
  resources:
    - resources:load_resources
```

Put the loader in `resources.py`, using the types from `databricks.bundles.materialization_sets`:

```python
from databricks.bundles.core import Resources
from databricks.bundles.materialization_sets import (
    ExternalTrigger,
    MaterializationSet,
    MaterializedFeature,
    OfflineStoreConfig,
)


def load_resources() -> Resources:
    resources = Resources()
    resources.add_materialization_set(
        "external_total",
        MaterializationSet(
            materialized_features=[
                MaterializedFeature(
                    feature_name="${resources.features.total.full_name}",
                    offline_store_config=OfflineStoreConfig(
                        catalog_name="main",
                        schema_name="features",
                        table_name_prefix="total",
                    ),
                    external_trigger=ExternalTrigger(),
                ),
            ],
        ),
    )
    return resources
```

Python bundles require a `databricks-bundles` build containing [the empty-object serialization fix](https://github.com/databricks/cli/pull/8645). Older builds can drop `ExternalTrigger()` because it has no fields. Check that `databricks bundle validate --output json` retains `"external_trigger": {}` in every applicable member. An empty object selects this trigger; omitting the field does not.

Redeploying the same declaration leaves the set unchanged. Removing a member updates membership while preserving the retained members' external triggers. Changing an existing member between an automatic and an external trigger currently requires recreating the set; review the plan before deploying. Destroy removes the set through the usual bundle lifecycle.
