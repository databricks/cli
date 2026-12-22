from dataclasses import replace

from databricks.bundles.core import job_mutator
from databricks.bundles.jobs import CronSchedule, Job


@job_mutator
def rewrite(job: Job) -> Job:
    schedule = CronSchedule(quartz_cron_expression="0 0 3 * * ?", timezone_id="UTC")
    return replace(job, name=f"{job.name} (mutated)", max_concurrent_runs=None, schedule=schedule)
