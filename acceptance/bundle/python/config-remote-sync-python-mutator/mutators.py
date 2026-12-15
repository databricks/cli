from dataclasses import replace

from databricks.bundles.core import Bundle, job_mutator
from databricks.bundles.jobs import Job, JobNotificationSettings


@job_mutator
def tweak(bundle: Bundle, job: Job) -> Job:
    tasks = bundle.resolve_variable(job.tasks)
    return replace(
        job,
        max_concurrent_runs=4,
        tasks=[replace(task, timeout_seconds=10) for task in tasks],
        email_notifications=replace(job.email_notifications, on_failure=["a@example.com"]),
        notification_settings=JobNotificationSettings(no_alert_for_skipped_runs=True),
    )
