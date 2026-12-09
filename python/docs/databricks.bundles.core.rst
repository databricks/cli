Core
===============================

.. currentmodule:: databricks.bundles.core

**Package:** ``databricks.bundles.core``

.. comment:
    We don't use automodule to manually order the classes,
    and ensure that every class is documented well before
    adding it to the documentation.

Classes
-----------

.. autoclass:: databricks.bundles.core.Resources
.. autoclass:: databricks.bundles.core.Resource
.. autoclass:: databricks.bundles.core.ResourceMutator
.. autoclass:: databricks.bundles.core.Bundle
.. autoclass:: databricks.bundles.core.Variable
.. autoclass:: databricks.bundles.core.Diagnostics
.. autoclass:: databricks.bundles.core.Diagnostic
.. autoclass:: databricks.bundles.core.Location
.. autoclass:: databricks.bundles.core.Severity

.. class:: T

    :class:`~typing.TypeVar` for variable value

Methods
-----------

.. automethod:: databricks.bundles.core.load_resources_from_current_package_module
.. automethod:: databricks.bundles.core.load_resources_from_module
.. automethod:: databricks.bundles.core.load_resources_from_modules
.. automethod:: databricks.bundles.core.load_resources_from_package_module

Decorators
-----------

Every resource type has a ``<singular>_mutator`` decorator in
``databricks.bundles.core``. For example, ``cluster_mutator`` applies to clusters
and ``app_mutator`` applies to apps. The selected decorators below illustrate
the calling convention shared by all resource mutators.

.. autodecorator:: databricks.bundles.core.job_mutator
.. autodecorator:: databricks.bundles.core.pipeline_mutator
.. autodecorator:: databricks.bundles.core.schema_mutator
.. autodecorator:: databricks.bundles.core.volume_mutator
.. autodecorator:: databricks.bundles.core.variables
