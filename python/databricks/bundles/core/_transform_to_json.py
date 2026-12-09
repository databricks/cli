from dataclasses import fields, is_dataclass
from enum import Enum
from typing import Any, Union

from databricks.bundles.core._variable import Variable

__all__ = [
    "_transform_to_json_value",
]


def _transform_to_json_value(
    value: Any,
) -> Union[str, bool, int, float, dict[str, Any], list[Any], None]:
    # you should read the returned datatype as recursive JSON

    if isinstance(value, Enum):
        return value.value
    elif isinstance(value, Variable):
        # order matters, because Variable is a dataclass as well
        return value.value
    elif is_dataclass(value):
        return _transform_to_json_object(value)
    elif isinstance(value, list):
        return [_transform_to_json_value(el) for el in value]
    elif isinstance(value, dict):
        return {
            item_key: _transform_to_json_value(item_value)
            for item_key, item_value in value.items()
        }
    elif isinstance(value, Union[str, bool, int, float, None]):
        return value

    raise ValueError(f"Can't serialize '{value}'")


def _transform_to_json_object(value: Any) -> dict[str, Any]:
    # assert is_dataclass(cls) doesn't always work, see:
    # https://github.com/python/cpython/issues/92893

    assert is_dataclass(value), f"Expected dataclass but got {value}"

    out = {}

    for field in sorted(fields(value), key=lambda f: f.name):
        field_value = _transform_to_json_value(getattr(value, field.name))
        if field_value not in [None, [], {}] or (
            field_value is not None and field.metadata.get("preserve_empty", False)
        ):
            out[field.name] = field_value

    return out
