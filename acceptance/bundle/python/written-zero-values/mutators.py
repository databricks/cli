from databricks.bundles.core import Bundle, job_mutator
from databricks.bundles.jobs import Job


@job_mutator
def noop(bundle: Bundle, job: Job) -> Job:
    return job
