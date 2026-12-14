from databricks.bundles.core import Resources


def load_resources() -> Resources:
    resources = Resources()
    resources.add_job(
        resource_name="my_job",
        # json.dump writes the keys 1 and "1" as the same string.
        job={"name": "Job", "tags": {1: "first", "1": "second"}},
    )

    return resources
