from databricks.bundles.core import Bundle, Resources


def load_resources(bundle: Bundle) -> Resources:
    resources = Resources()
    path = "./missing.py" if bundle.target == "missing" else "./nb.py"
    resources.add_job(
        "python_job",
        {
            "name": "python job",
            "tasks": [{"task_key": "t", "notebook_task": {"notebook_path": path}}],
        },
    )
    return resources
