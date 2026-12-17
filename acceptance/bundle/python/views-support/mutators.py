from dataclasses import replace

from databricks.bundles.core import view_mutator
from databricks.bundles.views import View


@view_mutator
def update_view(view: View) -> View:
    assert isinstance(view.comment, str)

    return replace(view, comment=f"{view.comment} (updated)")
