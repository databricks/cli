from databricks.bundles.core import Resources


def load_resources() -> Resources:
    resources = Resources()
    resources.add_schema(
        resource_name="schema_b",
        schema={"catalog_name": "main", "name": "same"},
    )

    return resources
