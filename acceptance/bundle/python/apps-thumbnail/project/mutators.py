from dataclasses import replace

from databricks.bundles.apps import App
from databricks.bundles.core import app_mutator


@app_mutator
def update_app(app: App) -> App:
    return replace(app, description="updated by a mutator")
