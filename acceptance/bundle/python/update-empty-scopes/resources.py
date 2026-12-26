import os

from databricks.bundles.apps import App
from databricks.bundles.core import Resources


def load_resources() -> Resources:
    resources = Resources()
    description = os.environ.get("DESCRIPTION", "before")
    explicit = App(name="explicit-app", description=description, source_code_path="./app")
    if os.environ.get("CLEAR_SCOPES"):
        explicit.user_api_scopes = []
    resources.add_app("explicit", explicit)
    resources.add_app(
        "default",
        App(name="default-app", description=description, source_code_path="./app2"),
    )
    return resources
