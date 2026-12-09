from dataclasses import replace

from codegen.generated_dataclass import (
    GeneratedDataclass,
    GeneratedField,
    GeneratedType,
)


def reorder_required_fields(models: dict[str, GeneratedDataclass]):
    """
    Reorder fields in dataclasses so that required fields come first.
    It's necessary for kwargs in the constructor to work correctly.
    """
    for name, model in models.items():
        if not model.fields:
            continue

        required_fields = [field for field in model.fields if _is_required(field)]
        optional_fields = [field for field in model.fields if not _is_required(field)]

        models[name] = replace(model, fields=required_fields + optional_fields)


def quote_recursive_references(models: dict[str, GeneratedDataclass]):
    """
    If there is a cycle between two dataclasses, we need to quote one of them.

    Example:

        class Foo:
            bar: Optional[Bar]

        class Bar:
            foo: "Foo"
    """

    # see also _append_resolve_recursive_imports

    if "jobs.ForEachTask" in models:
        models["jobs.ForEachTask"] = _quote_recursive_references_for_model(
            models["jobs.ForEachTask"],
            references={"Task", "TaskParam"},
        )


def _quote_recursive_references_for_model(
    model: GeneratedDataclass,
    references: set[str],
) -> GeneratedDataclass:
    def update_type_name(type_name: GeneratedType):
        if type_name.name in references:
            return replace(
                type_name,
                name=f'"{type_name.name}"',
            )
        elif type_name.parameters:
            return replace(
                type_name,
                parameters=[update_type_name(param) for param in type_name.parameters],
            )
        else:
            return type_name

    def update_field(field: GeneratedField):
        return replace(
            field,
            type_name=update_type_name(field.type_name),
            param_type_name=update_type_name(field.param_type_name),
        )

    return replace(
        model,
        fields=[update_field(field) for field in model.fields],
    )


def _is_required(field: GeneratedField) -> bool:
    return field.default is None and field.default_factory is None


def preserve_managed_empty_collections(models: dict[str, GeneratedDataclass]):
    # An absent entitlement list is unmanaged, while an empty one clears entitlements.
    model = models.get("resources.ServicePrincipal")
    if model is None:
        return
    fields = []
    for field in model.fields:
        if field.field_name == "entitlements":
            field = replace(
                field,
                type_name=GeneratedType(
                    name="Optional", package=None, parameters=[field.type_name]
                ),
                default="None",
                default_factory=None,
                preserve_empty=True,
            )
        fields.append(field)
    models["resources.ServicePrincipal"] = replace(model, fields=fields)
