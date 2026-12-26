from databricks.bundles.core import Bundle, Resources
from databricks.bundles.jobs import Job


def load_resources(bundle: Bundle) -> Resources:
    resources = Resources()
    name = "runtime auth pydabs"
    if bundle.target == "python_sdk":
        from databricks.sdk import WorkspaceClient

        name += " " + WorkspaceClient().current_user.me().user_name
    resources.add_resource("pydabs", Job(name=name))
    return resources
