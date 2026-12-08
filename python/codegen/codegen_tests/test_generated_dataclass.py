import codegen.packages as packages
import pytest
from codegen.generated_dataclass import (
    GeneratedDataclass,
    GeneratedField,
    GeneratedType,
    dict_type,
    generate_dataclass,
    generate_type,
    get_code,
    str_type,
    variable_or_type,
)
from codegen.jsonschema import Property, Schema, SchemaType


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
    ("source", "expected"),
    [
        (
            "[Task parameter variables](https://docs.databricks.com/jobs.html#parameter-variables)",
            "[Task parameter variables](https://docs.databricks.com/aws/en/jobs/dynamic-value-references)",
        ),
        (
            "See https://docs.microsoft.com/en-us/azure/storage/storage-about-disks-and-vhds-linux#types-of-disks",
            "See https://learn.microsoft.com/en-us/azure/virtual-machines/disks-types",
        ),
        (
            "Source link: https://src.dev.databricks.com/databricks/universe/-/blob/elastic-spark-common/api/messages/schedule.proto\nMonitoring workflow schedule pause status.",
            "Monitoring workflow schedule pause status.",
        ),
    ],
)
def test_generated_docstrings_use_public_documentation_links(source, expected):
    generated = generate_dataclass(
        namespace="example",
        schema_name="example.Resource",
        schema=Schema(
            type=SchemaType.OBJECT,
            description=source,
            properties={
                "name": Property(description=source, ref="#/$defs/string"),
            },
            required=["name"],
        ),
    )

    code = get_code(generated)

    assert source.splitlines()[0] not in code
    assert code.count(expected) == 3
