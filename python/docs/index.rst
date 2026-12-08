.. rst-class:: eyebrow

   Python for Declarative Automation Bundles

Bundle configuration, in Python.
================================

.. rst-class:: lead

   Define resources with typed Python classes. Reuse your own functions, generate
   configuration from metadata, and keep Python and YAML in the same bundle.

.. container:: actions

   :doc:`Create your first bundle <getting-started>`

   :doc:`Explore the API <reference>`

Choose your next step
---------------------

.. container:: path-grid

   .. container:: path-card

      :doc:`Get started <getting-started>`

      Set up a project, find its resource definitions, and validate your bundle.

   .. container:: path-card

      :doc:`Define resources <guides/resources>`

      Configure a job or pipeline and build reusable resource factories.

   .. container:: path-card

      :doc:`Customize a bundle <guides/customization>`

      Work with variables, selected targets, and resource mutators.

   .. container:: path-card

      :doc:`Look up a field <reference>`

      Browse every supported resource package, or search for a class by name.

From a definition to a deployed resource
----------------------------------------

In a project created with the ``pydabs`` template, add a Python file under
``resources/``. The template's loader discovers its resource objects by name.

.. testcode:: homepage

   from databricks.bundles.jobs import Job, NotebookTask, Task

   daily_report = Job(
       name="daily_report",
       tasks=[
           Task(
               task_key="report",
               notebook_task=NotebookTask(
                   notebook_path="src/sample_notebook.ipynb",
               ),
           ),
       ],
   )

.. testcode:: homepage
   :hide:

   assert daily_report.as_dict()["tasks"][0]["task_key"] == "report"

The CLI evaluates your definitions during bundle commands; it does not run this
configuration code as part of the deployed job. Learn how the pieces fit together
in :doc:`guides/resources`.

Python configuration is provided by the ``databricks-bundles`` package. For
installation, authentication, deployment concepts, and cloud-specific guidance,
see the `Databricks bundle documentation <https://docs.databricks.com/aws/en/dev-tools/bundles/python>`_.

.. toctree::
   :hidden:
   :caption: Learn
   :maxdepth: 1

   getting-started
   guides/resources
   guides/customization

.. toctree::
   :hidden:
   :caption: Reference
   :maxdepth: 2

   reference
