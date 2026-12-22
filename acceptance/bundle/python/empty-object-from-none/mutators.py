from dataclasses import replace

from databricks.bundles.core import Bundle, job_mutator
from databricks.bundles.jobs import Job


@job_mutator
def not_continuous_in_dev(bundle: Bundle, job: Job) -> Job:
    if bundle.target == "dev":
        return replace(job, continuous=None)
    return job
