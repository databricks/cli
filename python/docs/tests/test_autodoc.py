from unittest.mock import Mock

import pytest

from docs.ext import autodoc_databricks_bundles


@pytest.mark.parametrize(
    ("source", "expected"),
    [
        (
            "[Task parameter variables](https://docs.databricks.com/jobs.html#parameter-variables)",
            "`Task parameter variables <https://docs.databricks.com/aws/en/jobs/dynamic-value-references>`_",
        ),
        (
            "See https://docs.microsoft.com/en-us/azure/storage/storage-about-disks-and-vhds-linux#types-of-disks",
            "See https://learn.microsoft.com/en-us/azure/virtual-machines/disks-types",
        ),
        (
            "Source link: https://src.dev.databricks.com/databricks/universe/-/blob/elastic-spark-common/api/messages/schedule.proto",
            "",
        ),
        (
            "Monitoring workflow schedule pause status.",
            "Monitoring workflow schedule pause status.",
        ),
    ],
)
def test_documentation_links(source, expected):
    lines = [source]

    autodoc_databricks_bundles.process_docstring(
        None, "class", "example", None, None, lines
    )

    assert lines == [expected]


def test_sphinx_setup_preserves_callable_decorators():
    import databricks.bundles.core
    from databricks.bundles.jobs import Job

    original_decorator = databricks.bundles.core.job_mutator
    autodoc_databricks_bundles.setup(Mock())

    assert databricks.bundles.core.job_mutator is original_decorator

    @databricks.bundles.core.job_mutator
    def keep_job(job: Job) -> Job:
        return job

    original = Job(name="example")
    assert keep_job.function(original) is original


def test_documentation_uses_typed_overload_signature():
    from databricks.bundles.core import job_mutator

    result = autodoc_databricks_bundles.process_signature(
        None,
        "function",
        "databricks.bundles.core.job_mutator",
        job_mutator,
        None,
        None,
        None,
    )

    assert result is not None
    signature, return_annotation = result
    assert "Bundle" in signature
    assert "Job" in signature
    assert "ResourceMutator" in return_annotation
