import os

from databricks.bundles.core import Resources
from databricks.bundles.jobs import Continuous, Job, JobRunAs, TriggerSettings
from databricks.bundles.pipelines import Pipeline, RunAs


def load_resources() -> Resources:
    resources = Resources()

    # The test runs with RUN_AS_SP and PAUSE_STATUS unset, so every argument below is None.
    resources.add_job(
        "job_run_as",
        Job(
            name="job_run_as",
            run_as=JobRunAs(service_principal_name=os.getenv("RUN_AS_SP")),
        ),
    )
    resources.add_job(
        "job_run_as_dict",
        {
            "name": "job_run_as_dict",
            "run_as": {"service_principal_name": os.getenv("RUN_AS_SP")},
        },
    )
    resources.add_pipeline(
        "pipeline_run_as",
        Pipeline(
            name="pipeline_run_as",
            run_as=RunAs(service_principal_name=os.getenv("RUN_AS_SP")),
        ),
    )
    resources.add_job(
        "job_continuous",
        Job(
            name="job_continuous",
            continuous=Continuous(pause_status=os.getenv("PAUSE_STATUS")),
        ),
    )
    resources.add_job(
        "job_trigger",
        Job(
            name="job_trigger",
            trigger=TriggerSettings(pause_status=os.getenv("PAUSE_STATUS")),
        ),
    )

    return resources
