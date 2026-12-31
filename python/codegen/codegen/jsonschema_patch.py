import re
from dataclasses import replace
from typing import Optional

from codegen.jsonschema import Schema

REMOVED_FIELDS = {
    # fields that were deprecated a long time ago
    "resources.Pipeline": {
        # 'trigger' is deprecated, use 'continuous' or schedule pipeline refresh using job instead
        "trigger",
    },
    "pipelines.PipelineLibrary": [
        # 'whl' is deprecated, install libraries through notebooks and %pip command
        "whl",
    ],
}

EXTRA_REQUIRED_FIELDS: dict[str, list[str]] = {
    "jobs.SparkJarTask": ["main_class_name"],
}

# Burn-down list of upstream property descriptions that aren't valid
# reStructuredText and break the Sphinx docs build. We can't render them and don't
# want to maintain a hand-copied RST version, so drop the description entirely
# until the proto comment is fixed upstream. Keyed by schema name, then the field
# names whose descriptions to drop. drop_field_descriptions flags entries that
# upstream has already fixed (the description is now empty).
#
# jobs.DeploymentSpec.command_path: embeds a Markdown ```bash code fence, which
# docutils parses as an unterminated inline literal.
# compute.InstancePoolGcpAttributes.gcp_availability: the final bullet wraps onto
# an unindented continuation line, which docutils rejects as an unexpected unindent.
DROP_FIELD_DESCRIPTIONS: dict[str, list[str]] = {
    "jobs.DeploymentSpec": ["command_path"],
    "compute.InstancePoolGcpAttributes": ["gcp_availability"],
    # ml.DeltaTableSource.transformation_sql: the example's leading `*` opens an RST
    # emphasis span that is never closed, which Sphinx reports as a docs warning.
    "ml.DeltaTableSource": ["transformation_sql"],
}


# Keep presentation repairs Python-only rather than freezing complete upstream
# descriptions in CLI schema annotations.
DOCUMENTATION_LINK_REPLACEMENTS = {
    re.compile(
        re.escape("https://docs.databricks.com/jobs.html#parameter-variables")
    ): "https://docs.databricks.com/aws/en/jobs/dynamic-value-references",
    re.compile(
        re.escape(
            "https://docs.microsoft.com/en-us/azure/storage/storage-about-disks-and-vhds-linux#types-of-disks"
        )
    ): "https://learn.microsoft.com/en-us/azure/virtual-machines/disks-types",
    re.compile(
        r"^Source link: https://src\.dev\.databricks\.com/databricks/universe/-/blob/elastic-spark-common/api/messages/schedule\.proto(?:\r?\n|$)",
        re.MULTILINE,
    ): "",
    re.compile(r":method:jobs/run(\s*)Now\b( ?)"): (
        lambda match: _replace_wrapped_run_now(*match.groups())
    ),
}


def _replace_wrapped_run_now(separator: str, trailing_space: str) -> str:
    # Upstream wraps the reference as "jobs/run\nNow with ..."; move the line
    # break after the literal so docstrings keep their original wrapping.
    if "\n" in separator and trailing_space:
        return "``jobs/run-now``" + separator
    return "``jobs/run-now``" + trailing_space


def repair_documentation_links(schemas: dict[str, Schema]):
    """Rewrite schema/property descriptions with DOCUMENTATION_LINK_REPLACEMENTS.

    Rules repair dead links and API markup and remove internal source references.
    Unused rules raise ValueError so they must be removed when upstream is fixed.
    """
    match_counts = dict.fromkeys(DOCUMENTATION_LINK_REPLACEMENTS, 0)

    def repair_description(description: Optional[str]) -> Optional[str]:
        if not description:
            return description

        for pattern, replacement in DOCUMENTATION_LINK_REPLACEMENTS.items():
            description, count = pattern.subn(replacement, description)
            match_counts[pattern] += count

        return description

    output = {}
    for name, schema in schemas.items():
        output[name] = replace(
            schema,
            description=repair_description(schema.description),
            properties={
                field_name: replace(
                    prop, description=repair_description(prop.description)
                )
                for field_name, prop in schema.properties.items()
            },
        )

    for pattern, count in match_counts.items():
        if not count:
            raise ValueError(
                f"Documentation link replacement for {pattern.pattern!r} is a no-op; "
                "remove the entry if the upstream description is already fixed"
            )

    return output


def add_extra_required_fields(schemas: dict[str, Schema]):
    output = {}

    for name, schema in schemas.items():
        if extra_required := EXTRA_REQUIRED_FIELDS.get(name):
            new_required = [*schema.required, *extra_required]
            new_required = list(set(new_required))

            if set(new_required) == set(schema.required):
                raise ValueError(
                    f"Extra required fields for {name} are already present in the schema"
                )

            new_schema = replace(schema, required=new_required)

            output[name] = new_schema
        else:
            output[name] = schema

    return output


def drop_field_descriptions(schemas: dict[str, Schema]):
    if missing := DROP_FIELD_DESCRIPTIONS.keys() - schemas.keys():
        raise ValueError(
            f"Cannot drop field descriptions for unknown schemas: {missing}"
        )

    output = {}
    for name, schema in schemas.items():
        if drop_fields := DROP_FIELD_DESCRIPTIONS.get(name):
            if unknown := set(drop_fields) - schema.properties.keys():
                raise ValueError(
                    f"Cannot drop description for unknown fields {unknown} in schema {name}"
                )

            new_properties = dict(schema.properties)
            for field_name in drop_fields:
                prop = new_properties[field_name]
                if not prop.description:
                    raise ValueError(
                        f"Field description drop for {name}.{field_name} is a no-op; "
                        "the upstream description is already empty, so remove the entry"
                    )
                new_properties[field_name] = replace(prop, description=None)

            output[name] = replace(schema, properties=new_properties)
        else:
            output[name] = schema

    return output


def remove_unsupported_fields(schemas: dict[str, Schema]):
    output = {}

    for name, schema in schemas.items():
        if removed_fields := REMOVED_FIELDS.get(name):
            new_properties = {
                field: prop
                for field, prop in schema.properties.items()
                if field not in removed_fields
            }

            if new_properties.keys() == schema.properties.keys():
                raise ValueError(f"No fields to remove in schema {name}")

            new_schema = replace(schema, properties=new_properties)

            output[name] = new_schema
        else:
            output[name] = schema

    return output
