# Sphinx configuration for the legacy site at https://databricks.github.io/cli/python/.
#
# The redesigned site (../conf.py) is published to /cli/python-preview/ until the
# cutover. Until then, releases keep refreshing the legacy site with this
# configuration: the pre-redesign theme options and index, built over the same
# generated API pages. Delete this directory at the cutover.
#
# Build with `-c docs/legacy` over a source directory holding index.rst (from
# this directory) and the databricks.bundles.*.rst pages; see `task pydabs-docs`.

import sys
from pathlib import Path

docs_path = Path(__file__).resolve().parents[1]
sys.path.insert(0, str(docs_path.parent))
sys.path.insert(0, str(docs_path / "ext"))


project = "databricks-bundles"
copyright = "2024, Databricks"
author = "Gleb Kanterov"

extensions = [
    "autodoc_databricks_bundles",
    "sphinx.ext.autodoc",
    "sphinx.ext.autosummary",
    "sphinx.ext.intersphinx",
]

autodoc_typehints = "signature"
nitpicky = True

# ../_templates holds the redesign's layout overrides; the legacy site uses none.
templates_path: list[str] = []
exclude_patterns = ["Thumbs.db", ".DS_Store"]

html_theme = "alabaster"
html_static_path = [str(docs_path / "images")]
html_theme_options = {
    "logo": "databricks-logo.svg",
    "github_user": "databricks",
    "github_repo": "databricks-bundles",
    "description": "databricks-bundles: Python support for Declarative Automation Bundles",
    "fixed_sidebar": "true",
    "logo_text_align": "center",
    "github_button": "true",
    "show_related": "true",
    "sidebar_collapse": "true",
}

python_maximum_signature_line_length = 20

add_module_names = False
python_use_unqualified_type_names = True

# we include all classes by hand, because not everything is documented
autosummary_generate = False

autodoc_default_options = {
    "members": True,
    "member-order": "bysource",
    "undoc-members": True,
}

autoclass_content = "class"

toc_object_entries = False

intersphinx_mapping = {
    "python": ("https://docs.python.org/3.10", None),
}
