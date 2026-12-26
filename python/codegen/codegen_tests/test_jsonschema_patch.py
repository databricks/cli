from copy import deepcopy

import codegen.jsonschema_patch as jsonschema_patch
import pytest
from codegen.generated_dataclass import generate_dataclass, get_code
from codegen.generated_enum import generate_enum
from codegen.generated_enum import get_code as get_enum_code
from codegen.jsonschema import Property, Schema, SchemaType, get_schemas

UPSTREAM_DESCRIPTION = (
    "New upstream introduction.\n"
    "https://docs.databricks.com/jobs.html#parameter-variables\n"
    "https://docs.microsoft.com/en-us/azure/storage/storage-about-disks-and-vhds-linux#types-of-disks\n"
    ":method:jobs/run\nNow\n"
    "Source link: https://src.dev.databricks.com/databricks/universe/-/blob/elastic-spark-common/api/messages/schedule.proto\n"
    "New upstream conclusion."
)
REPAIRED_DESCRIPTION = (
    "New upstream introduction.\n"
    "https://docs.databricks.com/aws/en/jobs/dynamic-value-references\n"
    "https://learn.microsoft.com/en-us/azure/virtual-machines/disks-types\n"
    "``jobs/run-now``\n"
    "New upstream conclusion."
)
SOURCE_LINK = (
    "Source link: https://src.dev.databricks.com/databricks/universe/-/blob/"
    "elastic-spark-common/api/messages/schedule.proto"
)


@pytest.fixture
def schemas_with_links():
    return {
        "jobs.Documentation": Schema(
            type=SchemaType.OBJECT,
            description=UPSTREAM_DESCRIPTION,
        ),
    }


@pytest.mark.parametrize(
    ("schema_name", "field_name", "schema_type"),
    [
        ("jobs.NotebookTask", "base_parameters", SchemaType.OBJECT),
        ("jobs.SparkJarTask", "parameters", SchemaType.OBJECT),
        ("jobs.SparkPythonTask", "parameters", SchemaType.OBJECT),
        ("jobs.SparkSubmitTask", "parameters", SchemaType.OBJECT),
        ("compute.DiskType", "azure_disk_volume_type", SchemaType.OBJECT),
        ("compute.DiskTypeAzureDiskVolumeType", None, SchemaType.STRING),
        ("catalog.MonitorCronSchedulePauseStatus", None, SchemaType.STRING),
        ("jobs.Task", None, SchemaType.OBJECT),
    ],
)
def test_repair_documentation_links_before_emission(
    schema_name, field_name, schema_type
):
    if field_name:
        schema = Schema(
            type=schema_type,
            properties={
                field_name: Property(
                    ref="#/$defs/string", description=UPSTREAM_DESCRIPTION
                ),
            },
        )
    else:
        schema = Schema(
            type=schema_type,
            enum=["ACTIVE"] if schema_type == SchemaType.STRING else [],
            description=UPSTREAM_DESCRIPTION,
        )
    schemas = {schema_name: schema}
    original = deepcopy(schemas)

    patched = jsonschema_patch.repair_documentation_links(schemas)[schema_name]

    assert schemas == original
    description = (
        patched.properties[field_name].description
        if field_name
        else patched.description
    )
    assert description == REPAIRED_DESCRIPTION
    namespace = schema_name.split(".")[0]
    if schema_type == SchemaType.OBJECT:
        code = get_code(generate_dataclass(namespace, schema_name, patched))
    else:
        code = get_enum_code(generate_enum(namespace, schema_name, patched))
    docstring = (
        '    """\n'
        + "".join(f"    {line}\n" for line in REPAIRED_DESCRIPTION.split("\n"))
        + '    """\n'
    )
    assert code.count(docstring) == (2 if field_name else 1)


@pytest.mark.parametrize("separator", ["", " ", "\t", "\n", "\n    ", "\r\n", "\r\n\t"])
def test_repair_wrapped_method_reference(schemas_with_links, separator):
    description = f"Before :method:jobs/run{separator}Now after."
    schemas_with_links["jobs.Task"] = Schema(
        type=SchemaType.OBJECT,
        properties={
            "description": Property(ref="#/$defs/string", description=description)
        },
    )

    patched = jsonschema_patch.repair_documentation_links(schemas_with_links)

    preserved_break = separator if "\n" in separator else " "
    assert patched["jobs.Task"].properties["description"].description == (
        f"Before ``jobs/run-now``{preserved_break}after."
    )
    if "\n" not in separator:
        code = get_code(generate_dataclass("jobs", "jobs.Task", patched["jobs.Task"]))
        assert code.count('    """\n    Before ``jobs/run-now`` after.\n    """\n') == 2
    assert (
        schemas_with_links["jobs.Task"].properties["description"].description
        == description
    )


@pytest.mark.parametrize("ending", ["", "\n", "\r\n"])
def test_remove_internal_source_link_at_line_boundary(schemas_with_links, ending):
    description = f"Before.\n{SOURCE_LINK}{ending}"
    schemas_with_links["catalog.PauseStatus"] = Schema(
        type=SchemaType.STRING, enum=["ACTIVE"], description=description
    )

    patched = jsonschema_patch.repair_documentation_links(schemas_with_links)

    assert patched["catalog.PauseStatus"].description == "Before.\n"
    code = get_enum_code(
        generate_enum("catalog", "catalog.PauseStatus", patched["catalog.PauseStatus"])
    )
    assert '    """\n    Before.\n    \n    """\n' in code
    assert schemas_with_links["catalog.PauseStatus"].description == description


@pytest.mark.parametrize(
    "description",
    [
        "Before :method:jobs/runNowExtra after.",
        "Before :method:jobs/run-now after.",
        f"See {SOURCE_LINK} here.",
        f"{SOURCE_LINK}.other",
        f"{SOURCE_LINK} trailing text",
        f" {SOURCE_LINK}",
        "Source link: https://example.test/schedule.proto",
        "https://docs.databricks.com/jobs.html#other-anchor",
        "https://docs.microsoft.com/en-us/azure/storage/storage-about-disks-and-vhds-linux#other-anchor",
        None,
        "",
    ],
)
def test_preserve_unmatched_or_absent_descriptions(schemas_with_links, description):
    schemas_with_links["jobs.Task"] = Schema(
        type=SchemaType.OBJECT,
        description=description,
        properties={
            "description": Property(ref="#/$defs/string", description=description)
        },
    )
    schemas_with_links["catalog.PauseStatus"] = Schema(
        type=SchemaType.STRING, enum=["ACTIVE"], description=description
    )
    original = deepcopy(schemas_with_links)

    patched = jsonschema_patch.repair_documentation_links(schemas_with_links)

    assert schemas_with_links == original
    assert patched["jobs.Task"] == original["jobs.Task"]
    assert patched["catalog.PauseStatus"] == original["catalog.PauseStatus"]


@pytest.mark.parametrize(
    ("pattern", "replacement"),
    jsonschema_patch.DOCUMENTATION_LINK_REPLACEMENTS.items(),
)
def test_reject_upstream_fixed_repair(schemas_with_links, pattern, replacement):
    schemas_with_links["jobs.Documentation"].description = pattern.sub(
        replacement, UPSTREAM_DESCRIPTION
    )
    original = deepcopy(schemas_with_links)

    with pytest.raises(ValueError, match="no-op") as error:
        jsonschema_patch.repair_documentation_links(schemas_with_links)

    assert repr(pattern.pattern) in str(error.value)
    assert schemas_with_links == original


@pytest.mark.parametrize("description", [None, "", REPAIRED_DESCRIPTION])
def test_reject_obsolete_repairs(description):
    schemas = {"jobs.Task": Schema(type=SchemaType.OBJECT, description=description)}

    with pytest.raises(ValueError, match="no-op"):
        jsonschema_patch.repair_documentation_links(schemas)


def test_repair_documentation_links_current_schema():
    schemas = get_schemas()
    original = deepcopy(schemas)

    patched = jsonschema_patch.repair_documentation_links(schemas)

    assert schemas == original
    assert patched.keys() == schemas.keys()
    assert patched != schemas
    for schema in patched.values():
        descriptions = [schema.description] + [
            prop.description for prop in schema.properties.values()
        ]
        for description in descriptions:
            if description:
                for pattern in jsonschema_patch.DOCUMENTATION_LINK_REPLACEMENTS:
                    assert not pattern.search(description)
