import os

from databricks.bundles.core import Resources


def load_resources() -> Resources:
    resources = Resources()
    resources.add_job(
        resource_name="foo",
        job={
            "name": f"test-job-{os.environ['UNIQUE_NAME']}",
            "tasks": [
                {
                    "task_key": f"task_{i:04d}",
                    "notebook_task": {
                        "notebook_path": "/Shared/notebook",
                    },
                    "job_cluster_key": "main_cluster",
                }
                for i in range(1000)
            ],
            "job_clusters": [
                {
                    "job_cluster_key": "main_cluster",
                    "new_cluster": {
                        "spark_version": os.environ["DEFAULT_SPARK_VERSION"],
                        "node_type_id": os.environ["NODE_TYPE_ID"],
                        "num_workers": 1,
                    },
                }
            ],
        },
    )
    return resources
