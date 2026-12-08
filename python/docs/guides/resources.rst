Define resources
================

A Python resource is an instance of a bundle resource class, such as
:class:`~databricks.bundles.jobs.Job` or
:class:`~databricks.bundles.pipelines.Pipeline`. These classes describe
configuration; they are not API clients and do not create workspace objects when
you construct them.

Use Python alongside YAML
-------------------------

Keep shared settings, targets, and the Python entry points in ``databricks.yml``.
Use Python for definitions that benefit from functions, loops, or shared metadata.
You can leave other resources in YAML.

The ``pydabs`` template registers ``resources:load_resources``. In
``resources/__init__.py``, that function calls
:func:`~databricks.bundles.core.load_resources_from_current_package_module` to
collect resource objects from Python modules in the package. A module variable's
name becomes its bundle resource key; its ``name`` field is the resource's display
name. Resource keys must be unique within each resource type.

Define a typed resource
-----------------------

For example, save this definition as ``resources/reports.py`` in the initialized
project:

.. testcode:: resources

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

.. testcode:: resources
   :hide:

   assert daily_report.as_dict()["name"] == "daily_report"

The resource key is ``daily_report``. Other bundle configuration can refer to the
deployed job ID using ``${resources.jobs.daily_report.id}``.

Use :doc:`../databricks.bundles.jobs` for task and job fields, or
:doc:`../databricks.bundles.pipelines` for pipeline configuration. Nested
configuration also has typed classes, so editors can help discover its fields.

Build resources with a factory
------------------------------

Return a :class:`~databricks.bundles.core.Resources` collection when you need to
choose resource keys dynamically. Save this factory, which creates one job for
each notebook, as ``resources/report_factory.py``:

.. testcode:: resources

   from databricks.bundles.core import Bundle, Resources
   from databricks.bundles.jobs import Job, NotebookTask, Task

   def load_reports(bundle: Bundle) -> Resources:
       resources = Resources()
       notebooks = {"generated_report": "src/sample_notebook.ipynb"}
       for resource_key, notebook_path in notebooks.items():
           resources.add_job(
               resource_key,
               Job(
                   name=resource_key,
                   tasks=[
                       Task(
                           task_key="report",
                           notebook_task=NotebookTask(notebook_path=notebook_path),
                       ),
                   ],
               ),
           )
       return resources

.. testcode:: resources
   :hide:

   generated = load_reports(Bundle(target="dev"))
   assert list(generated.jobs) == ["generated_report"]
   assert generated.jobs["generated_report"].tasks[0].task_key == "report"
   combined = Resources()
   combined.add_job("daily_report", daily_report)
   combined.add_resources(generated)
   assert not combined.diagnostics.has_error()
   assert sorted(combined.jobs) == ["daily_report", "generated_report"]

Add the factory to the existing ``python.resources`` list in ``databricks.yml``,
keeping the other bundle settings and loader entries unchanged:

.. code-block:: yaml

   python:
     venv_path: .venv
     resources:
       - "resources:load_resources"
       - "resources.report_factory:load_reports"

Keep ``resources:load_resources`` so it still collects the template's sample job
and pipeline, as well as the typed ``daily_report`` resource. The factory returns
a separate ``generated_report`` job. Resource keys must be unique across all
loaders for each resource type.

Factories run while the CLI loads bundle configuration, not when a deployed job
runs. Keep workload execution in the notebooks, Python packages, or other tasks
referenced by your resources. See :doc:`customization` to apply shared settings
without rewriting each resource definition.
