# Configuration file for the Sphinx documentation builder.
#
# For the full list of built-in configuration values, see the documentation:
# https://www.sphinx-doc.org/en/master/usage/configuration.html

# -- Project information -----------------------------------------------------
# https://www.sphinx-doc.org/en/master/usage/configuration.html#project-information

import sys
from pathlib import Path

docs_path = Path(__file__).resolve().parent
sys.path.insert(0, str(docs_path.parent))
sys.path.insert(0, str(docs_path / "ext"))


project = "databricks-bundles"
copyright = "2024, Databricks"
author = "Gleb Kanterov"

# -- General configuration ---------------------------------------------------
# https://www.sphinx-doc.org/en/master/usage/configuration.html#general-configuration

# Add any Sphinx extension module names here, as strings. They can be
# extensions coming with Sphinx (named 'sphinx.ext.*') or your custom
# ones.
extensions = [
    "autodoc_databricks_bundles",
    "sphinx.ext.autodoc",
    "sphinx.ext.autosummary",
    "sphinx.ext.doctest",
    "sphinx.ext.intersphinx",
]

autodoc_typehints = "signature"
nitpicky = True

templates_path = ["_templates"]
exclude_patterns = [
    "_build",
    "_output",
    "_output_legacy",
    "legacy",
    "Thumbs.db",
    ".DS_Store",
    "__generated__",
]

# -- Options for HTML output -------------------------------------------------
# https://www.sphinx-doc.org/en/master/usage/configuration.html#options-for-html-output

html_theme = "alabaster"
html_static_path = ["images", "_static"]
html_css_files = ["pydabs.css"]
html_title = "Bundle configuration in Python"
html_sidebars = {"**": ["sidebar.html"]}
# pydabs.css overrides the positioning, but Alabaster only renders the sidebar
# before the document (the order the CSS grid relies on) when this is set.
html_theme_options = {"fixed_sidebar": "true"}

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
