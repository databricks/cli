from databricks.bundles.core import Resources, Bundle
from databricks.bundles.jobs import Job


def load_resources(bundle: Bundle) -> Resources:
    resources = Resources()
    resources.add_job(
        "py_job",
        Job.from_dict(
            {
                "name": "py-job",
                "tasks": [{"task_key": "p1", "notebook_task": {"notebook_path": "/Users/x/p1"}}],
            }
        ),
    )
    return resources
