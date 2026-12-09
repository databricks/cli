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
``bundle`` argument. Save this factory as ``resources/team_reports.py``:

.. testcode:: variables

   from databricks.bundles.core import Bundle, Resources
   from databricks.bundles.jobs import Job

   def load_team_reports(bundle: Bundle) -> Resources:
       resources = Resources()
       resources.add_job(
           "team_report",
           Job(
               name=f"team_report_{bundle.target}",
               tags={"team": bundle.variables["team"]},
           ),
       )
       return resources

.. testcode:: variables
   :hide:

   result = load_team_reports(Bundle(target="dev", variables={"team": "analytics"}))
   assert result.jobs["team_report"].name == "team_report_dev"
   assert result.jobs["team_report"].tags == {"team": "analytics"}

This example focuses on names and tags; add tasks before deploying the job.
Under your existing ``python:`` settings, add the factory to ``resources:``.
If you followed :doc:`resources`, keep its two loader entries and extend the list:

.. code-block:: yaml

   resources:
     - "resources:load_resources"
     - "resources.report_factory:load_reports"
     - "resources.team_reports:load_team_reports"

The new ``team_report`` key is distinct from ``daily_report`` and
``generated_report`` in that guide. For structured variable types, see
:class:`~databricks.bundles.core.Variable` and
:meth:`~databricks.bundles.core.Bundle.resolve_variable`.

Apply a shared change with a mutator
------------------------------------

Use :func:`~databricks.bundles.core.job_mutator` to modify every job in the bundle.
For example, save this code as ``resources/customize.py``:

.. testcode:: mutator

   from dataclasses import replace

   from databricks.bundles.core import Bundle, Variable, job_mutator
   from databricks.bundles.jobs import Job

   @job_mutator
   def tag_jobs(bundle: Bundle, job: Job) -> Job:
       if isinstance(job.tags, Variable) and not job.tags.path.startswith("var."):
           return job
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

   linked_job = Job.from_dict({"tags": "${resources.schemas.s.properties}"})
   assert tag_jobs.function(bundle, linked_job) is linked_job

Under your existing ``python:`` settings, add ``mutators:`` without replacing
``resources:`` or ``venv_path:``:

.. code-block:: yaml

   mutators:
     - "resources.customize:tag_jobs"

The decorator restricts this mutator to jobs. It applies to jobs from both YAML
and Python; mutators run in the order listed in ``databricks.yml``. Returning a
replacement preserves the fields you did not change. Resolving ``job.tags`` also
handles a YAML setting such as ``tags: ${var.job_tags}``. Copying the resolved map
preserves existing tags without modifying the bundle variable's value.

Whole-map references to other resources, such as
``tags: ${resources.schemas.s.properties}``, are resolved later by the CLI, not
by ``Bundle.resolve_variable``. This mutator leaves those jobs unchanged.

Run ``databricks --profile DEFAULT bundle validate -t dev`` after changing a
factory or mutator. For other resource types, import the corresponding decorator
from ``databricks.bundles.core``, such as ``cluster_mutator`` or ``app_mutator``.
MLflow experiments and models use ``mlflow_experiment_mutator`` and
``mlflow_model_mutator``, respectively.
See :doc:`../databricks.bundles.core` for the shared calling convention.
