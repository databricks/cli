import os

from databricks.bundles.core import Resources


def load_resources() -> Resources:
    resources = Resources()
    # json.dump writes the keys 1 and "1" as the same string, so each job gets a
    # duplicate-key warning located by its resource name.
    for name in os.environ["RESOURCE_NAMES"].split("|"):
        resources.add_job(
            resource_name=name,
            job={"name": name, "tags": {1: "first", "1": "second"}},
        )

    return resources
