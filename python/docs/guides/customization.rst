Customize a bundle
==================

Use a :class:`~databricks.bundles.core.Bundle` to read the selected target and
resolved variable values. Use resource mutators to apply a shared change to
resources defined in either YAML or Python.

Read target and variable values
-------------------------------

Declare variables in ``databricks.yml``, just as you would for a YAML-only bundle:

.. code-block:: yaml

   variables:
     team:
       description: Team responsible for these resources
       default: analytics

A resource factory receives the selected target and resolved values through its
``bundle`` argument:

.. testcode:: variables

   from databricks.bundles.core import Bundle, Resources
   from databricks.bundles.jobs import Job

   def load_resources(bundle: Bundle) -> Resources:
       resources = Resources()
       resources.add_job(
           "daily_report",
           Job(
               name=f"daily_report_{bundle.target}",
               tags={"team": bundle.variables["team"]},
           ),
       )
       return resources

.. testcode:: variables
   :hide:

   result = load_resources(Bundle(target="dev", variables={"team": "analytics"}))
   assert result.jobs["daily_report"].name == "daily_report_dev"
   assert result.jobs["daily_report"].tags == {"team": "analytics"}

This example focuses on names and tags; add tasks before deploying the job. Register
the factory as described in :doc:`resources`. For structured variable types, see
:class:`~databricks.bundles.core.Variable` and
:meth:`~databricks.bundles.core.Bundle.resolve_variable`.

Apply a shared change with a mutator
------------------------------------

Use :func:`~databricks.bundles.core.job_mutator` to modify every job in the bundle.
For example, save this code as ``resources/customize.py``:

.. testcode:: mutator

   from dataclasses import replace

   from databricks.bundles.core import Bundle, job_mutator
   from databricks.bundles.jobs import Job

   @job_mutator
   def tag_jobs(bundle: Bundle, job: Job) -> Job:
       tags = dict(bundle.resolve_variable(job.tags))
       tags["team"] = bundle.variables["team"]
       return replace(job, tags=tags)

.. testcode:: mutator
   :hide:

   original = Job(name="daily_report", tags={"owner": "reports"})
   tagged = tag_jobs.function(Bundle(target="dev", variables={"team": "analytics"}), original)
   assert tagged.tags == {"owner": "reports", "team": "analytics"}
   assert original.tags == {"owner": "reports"}

   variable_values = {"owner": "reports", "team": "previous"}
   bundle = Bundle(target="dev", variables={"team": "analytics", "job_tags": variable_values})
   variable_job = Job.from_dict({"name": "yaml_report", "tags": "${var.job_tags}"})
   variable_tagged = tag_jobs.function(bundle, variable_job)
   assert variable_tagged.name == "yaml_report"
   assert variable_tagged.tags == {"owner": "reports", "team": "analytics"}
   assert variable_job.as_dict()["tags"] == "${var.job_tags}"
   assert variable_values == {"owner": "reports", "team": "previous"}
   assert tag_jobs.function(bundle, Job()).tags == {"team": "analytics"}

Register it alongside your existing Python settings:

.. code-block:: yaml

   python:
     venv_path: .venv
     resources:
       - "resources:load_resources"
     mutators:
       - "resources.customize:tag_jobs"

The decorator restricts this mutator to jobs. It applies to jobs from both YAML
and Python; mutators run in the order listed in ``databricks.yml``. Returning a
replacement preserves the fields you did not change. Resolving ``job.tags`` also
handles a YAML setting such as ``tags: ${var.job_tags}``. Copying the resolved map
preserves existing tags without modifying the bundle variable's value.

Run ``databricks --profile DEFAULT bundle validate -t dev`` after changing a
factory or mutator. Find decorators for other resource types in
:doc:`../databricks.bundles.core`.
