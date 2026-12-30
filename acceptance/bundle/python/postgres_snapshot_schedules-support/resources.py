from databricks.bundles.core import Resources


def load_resources() -> Resources:
    resources = Resources()

    resources.add_postgres_snapshot_schedule(
        "my_postgres_snapshot_schedule_2",
        {
            "branch": "projects/test-project/branches/production",
            "schedule": [{"daily_schedule": {"hour": 3}, "retention": "604800s"}],
        },
    )

    return resources
