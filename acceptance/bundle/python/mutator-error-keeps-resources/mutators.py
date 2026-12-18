import os
from dataclasses import replace

from databricks.bundles.core import job_mutator
from databricks.bundles.jobs import Job


@job_mutator
def update_job_a(job: Job) -> Job:
    if job.name != "job a" or not os.environ.get("BAD_UPDATED_JOB"):
        return job

    # Updated resources are normalized by NormalizeResources,
    # which fails on the unknown variable.
    return replace(job, description="${var.missing}")
