from databricks.bundles.core import Resources


def load_resources() -> Resources:
    resources = Resources()

    resources.add_pipeline("my_pipeline", {"name": "from Python"})
    resources.add_job("other_job", {"name": "from Python"})
    resources.add_job("my_job", {"name": "from Python"})

    return resources
