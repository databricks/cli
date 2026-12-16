import codegen.main as main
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

from codegen import generated_dataclass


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


def test_generate_dataclass_keep_when_empty():
    generated = generate_dataclass(
        namespace="materialization_sets",
        schema_name="ml.StreamingMode",
        schema=Schema(
            type=SchemaType.OBJECT,
            properties={"mode": Property(ref="#/$defs/string")},
        ),
    )

    assert generated.keep_when_empty
    assert "    _keep_when_empty: ClassVar[bool] = True\n" in get_code(generated)


def test_generate_dataclass_keep_empty_list():
    generated = generate_dataclass(
        namespace="apps",
        schema_name="resources.App",
        schema=Schema(
            type=SchemaType.OBJECT,
            properties={
                "user_api_scopes": Property(ref="#/$defs/slice/string"),
                "other": Property(ref="#/$defs/slice/string"),
            },
        ),
    )

    code = get_code(generated)
    assert (
        "user_api_scopes: VariableOrList[str] = field(default_factory=UnsetList)"
        in code
    )
    assert "other: VariableOrList[str] = field(default_factory=list)" in code


@pytest.mark.parametrize(
    "entry", ["resources.Missing.field", "resources.App.missing", "resources.App.name"]
)
def test_main_rejects_invalid_keep_empty_list(monkeypatch, entry):
    monkeypatch.setattr(generated_dataclass, "KEEP_EMPTY_LIST", {entry})
    with pytest.raises(ValueError, match="Cannot keep unknown or non-list field empty"):
        main.main("unused")


def test_get_class_name_string():
    class_name = packages.get_class_name("#/$defs/string")

    assert class_name == "str"
