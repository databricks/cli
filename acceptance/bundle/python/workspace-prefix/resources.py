from databricks.bundles.core import Bundle, Resources
from databricks.bundles.jobs import Job, Task, SparkPythonTask


def load_resources(bundle: Bundle) -> Resources:
    resources = Resources()
    resources.add_job(
        "python_job",
        Job(
            name="python_job",
            tasks=[
                Task(
                    task_key="t",
                    existing_cluster_id="0000-000000-test",
                    spark_python_task=SparkPythonTask(
                        python_file="/Workspace${workspace.file_path}/python.py",
                    ),
                ),
                Task(
                    task_key="t_slash",
                    existing_cluster_id="0000-000000-test",
                    spark_python_task=SparkPythonTask(
                        python_file="/Workspace/${workspace.file_path}/python_slash.py",
                    ),
                ),
            ],
        ),
    )
    return resources
