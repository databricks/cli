Create your first bundle
========================

Start with the CLI's ``pydabs`` template. It wires up the Python environment and
resource loader so you can concentrate on the resources you want to deploy.

Before you start
----------------

* Install the `Databricks CLI <https://docs.databricks.com/aws/en/dev-tools/cli/install>`_
  version 0.275.0 or above and `uv <https://docs.astral.sh/uv/getting-started/installation/>`_.
* `Authenticate the CLI <https://docs.databricks.com/aws/en/dev-tools/cli/authentication>`_
  to your workspace. The examples use the ``DEFAULT`` profile; substitute your
  configured profile name if it differs.
* Use Python 3.10 or above, with the version constraints in your generated
  project's ``pyproject.toml``.

1. Initialize a project
-----------------------

.. code-block:: console

   databricks --profile DEFAULT bundle init pydabs

Follow the prompts, then change into the generated project directory. Install its
dependencies:

.. code-block:: console

   uv sync

This includes ``databricks-bundles``, the library imported in the Python examples
throughout this site. You do not need to install the Databricks SDK to define
bundle resources.

2. Find the configuration
-------------------------

The generated project separates bundle settings from Python definitions:

.. code-block:: text

   databricks.yml          Bundle settings, targets, and Python entry points
   pyproject.toml         Python version and dependencies
   resources/
     __init__.py          Resource loader called by the CLI
     sample_job.py        A sample job definition

``databricks.yml`` connects the virtual environment and resource loader:

.. code-block:: yaml

   python:
     venv_path: .venv
     resources:
       - "resources:load_resources"

Keep the rest of the generated configuration. This is an excerpt, not a complete
bundle definition. Python resources can coexist with resources defined in YAML.

3. Validate before deploying
----------------------------

From the project directory, run:

.. code-block:: console

   databricks --profile DEFAULT bundle validate -t dev

Validation loads the Python configuration and checks the resulting bundle. It
uses your workspace authentication but does not deploy resources. When you are
ready to create or update workspace resources, follow the
`bundle deployment workflow <https://docs.databricks.com/aws/en/dev-tools/bundles/work-tasks>`_.

Next steps
----------

* :doc:`guides/resources` explains discovery, typed resource classes, and factories.
* :doc:`guides/customization` covers variables and resource mutators.
* :doc:`reference` lists resource classes and configuration fields.
