from dataclasses import fields, is_dataclass
from enum import Enum
from typing import Any, Union

from databricks.bundles.core._unset import UnsetList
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
        python_value = getattr(value, field.name)
        json_value = _transform_to_json_value(python_value)

        # Omit None, [], and {}, except KEEP_WHEN_EMPTY objects and explicit lists on
        # UnsetList fields; defaults remain omitted even after in-place edits.
        if (
            json_value not in [None, [], {}]
            or getattr(python_value, "_keep_when_empty", False)
            or (
                json_value == []
                and field.default_factory is UnsetList
                and not isinstance(python_value, UnsetList)
            )
        ):
            out[field.name] = json_value

    return out
