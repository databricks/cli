from dataclasses import replace

import codegen.packages as packages
import pytest
from codegen.code_builder import CodeBuilder
from codegen.generated_dataclass import (
    GeneratedDataclass,
    GeneratedField,
    GeneratedType,
    _append_description,
    dict_type,
    generate_dataclass,
    generate_type,
    get_code,
    str_type,
    variable_or_type,
)
from codegen.generated_enum import generate_enum
from codegen.generated_enum import get_code as get_enum_code
from codegen.jsonschema import Property, Schema, SchemaType, get_schemas


def test_generate_type_string():
    generated_type = generate_type(
        namespace="jobs",
        ref="#/$defs/string",
        is_param=False,
    )

    assert generated_type == GeneratedType(
        name="str",
        package=None,
        parameters=[],
    )


def test_generate_type_dict():
    generated_type = generate_type(
        namespace="jobs",
        ref="#/$defs/map/string",
        is_param=False,
    )

    assert generated_type == dict_type()


def test_generate_dataclass():
    generated = generate_dataclass(
        namespace="bananas",
        schema_name="jobs.Task",
        schema=Schema(
            type=SchemaType.OBJECT,
            description="task description",
            properties={
                "task_key": Property(
                    description="task_key description",
                    ref="#/$defs/string",
                ),
            },
            required=["task_key"],
        ),
    )

    assert generated == GeneratedDataclass(
        class_name="Task",
        package="databricks.bundles.bananas._models.task",
        description="task description",
        extends=[],
        fields=[
            GeneratedField(
                default=None,
                default_factory=None,
                description="task_key description",
                field_name="task_key",
                param_type_name=variable_or_type(str_type(), is_required=True),
                type_name=variable_or_type(str_type(), is_required=True),
                experimental=False,
                deprecated=False,
            ),
        ],
        experimental=False,
        deprecated=False,
    )


def test_get_class_name_string():
    class_name = packages.get_class_name("#/$defs/string")

    assert class_name == "str"


@pytest.mark.parametrize(
    ("schema_name", "field", "old", "expected"),
    [
        (
            name,
            field,
            "https://docs.databricks.com/jobs.html#parameter-variables",
            "https://docs.databricks.com/aws/en/jobs/dynamic-value-references",
        )
        for name, field in [
            ("jobs.NotebookTask", "base_parameters"),
            ("jobs.SparkJarTask", "parameters"),
            ("jobs.SparkPythonTask", "parameters"),
            ("jobs.SparkSubmitTask", "parameters"),
        ]
    ]
    + [
        (
            "jobs.NotebookTask",
            "base_parameters",
            ":method:jobs/run\nNow",
            "``jobs/run-now``",
        ),
        (
            "compute.DiskType",
            "azure_disk_volume_type",
            "https://docs.microsoft.com/en-us/azure/storage/storage-about-disks-and-vhds-linux#types-of-disks",
            "https://learn.microsoft.com/en-us/azure/virtual-machines/disks-types",
        ),
        (
            "compute.DiskTypeAzureDiskVolumeType",
            None,
            "https://docs.microsoft.com/en-us/azure/storage/storage-about-disks-and-vhds-linux#types-of-disks",
            "https://learn.microsoft.com/en-us/azure/virtual-machines/disks-types",
        ),
        (
            "catalog.MonitorCronSchedulePauseStatus",
            None,
            "Source link: https://src.dev.databricks.com/databricks/universe/-/blob/elastic-spark-common/api/messages/schedule.proto",
            "Monitoring workflow schedule pause status.",
        ),
    ],
)
def test_generated_docstrings_use_public_documentation_links(
    schema_name, field, old, expected
):
    schema = get_schemas()[schema_name]
    description = schema.properties[field].description if field else schema.description
    upstream_description = (
        f"New upstream introduction.\n{description}\nNew upstream conclusion."
    )
    if field:
        schema = replace(
            schema,
            properties={
                **schema.properties,
                field: replace(
                    schema.properties[field], description=upstream_description
                ),
            },
        )
    else:
        schema = replace(schema, description=upstream_description)

    namespace = schema_name.split(".")[0]
    if field:
        code = get_code(generate_dataclass(namespace, schema_name, schema))
    else:
        code = get_enum_code(generate_enum(namespace, schema_name, schema))
    assert expected in code
    assert old not in code
    assert "New upstream introduction." in code
    assert "New upstream conclusion." in code
    actual_description = (
        schema.properties[field].description if field else schema.description
    )
    assert actual_description == upstream_description


@pytest.mark.parametrize("separator", ["", " ", "\n", "\n    ", "\r\n"])
def test_generated_docstrings_repair_wrapped_method_reference(separator):
    builder = CodeBuilder()

    _append_description(
        builder,
        f"Before :method:jobs/run{separator}Now after.",
        experimental=False,
        deprecated=False,
    )

    assert builder.build() == '    """\n    Before ``jobs/run-now`` after.\n    """\n'


@pytest.mark.parametrize("ending", ["", "\n", "\r\n"])
def test_generated_docstrings_remove_internal_source_link_at_line_boundary(ending):
    builder = CodeBuilder()

    _append_description(
        builder,
        "Before.\nSource link: https://src.dev.databricks.com/databricks/universe/-/blob/elastic-spark-common/api/messages/schedule.proto"
        + ending,
        experimental=False,
        deprecated=False,
    )

    assert builder.build() == '    """\n    Before.\n    \n    """\n'


@pytest.mark.parametrize(
    "description",
    [
        "Before :method:jobs/runNowExtra after.",
        "See Source link: https://src.dev.databricks.com/databricks/universe/-/blob/elastic-spark-common/api/messages/schedule.proto here.",
        "Source link: https://src.dev.databricks.com/databricks/universe/-/blob/elastic-spark-common/api/messages/schedule.proto.other",
        "Source link: https://example.test/schedule.proto",
    ],
)
def test_generated_docstrings_preserve_nonmatching_text(description):
    builder = CodeBuilder()

    _append_description(builder, description, experimental=False, deprecated=False)

    assert builder.build() == f'    """\n    {description}\n    """\n'
