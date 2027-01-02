import copy
from dataclasses import asdict, dataclass, field, replace
from enum import Enum
from typing import Any, ClassVar, Optional, cast

import pytest

from databricks.bundles.apps import App, AppDict
from databricks.bundles.clusters import Cluster
from databricks.bundles.core import Variable, VariableOrOptional
from databricks.bundles.core._transform_to_json import _transform_to_json_value
from databricks.bundles.jobs import Job, JobRunAs
from databricks.bundles.materialization_sets import MaterializedFeature, StreamingMode
from databricks.bundles.model_serving_endpoints import ModelServingEndpoint
from databricks.bundles.service_principals import ServicePrincipal


class Color(Enum):
    RED = "red"
    BLUE = "blue"


@dataclass
class Fake:
    enum_field: Optional[Color] = None
    int_field: Optional[int] = None
    list_field: list[int] = field(default_factory=list)
    dict_field: dict[str, int] = field(default_factory=dict)


@dataclass
class FakeKeptWhenEmpty:
    _keep_when_empty: ClassVar[bool] = True

    int_field: Optional[int] = None


@dataclass
class FakeParent:
    kept_field: Optional[FakeKeptWhenEmpty] = None
    nested_field: VariableOrOptional[Fake] = None


@pytest.mark.parametrize(
    ("input", "expected"),
    [
        (
            [1, 2, 3],
            [1, 2, 3],
        ),
        (
            [],
            [],
        ),
        (
            # empty lists, dicts and None is omitted
            Fake(),
            {},
        ),
        (
            # an empty object of a class marked _keep_when_empty is kept
            FakeParent(kept_field=FakeKeptWhenEmpty()),
            {"kept_field": {}},
        ),
        (
            # an unmarked object whose fields are all None is omitted
            FakeParent(nested_field=Fake()),
            {},
        ),
        (
            FakeParent(nested_field=Fake(int_field=1)),
            {"nested_field": {"int_field": 1}},
        ),
        (
            # Variable is a dataclass too, so it must be serialized before the dataclass check
            FakeParent(nested_field=Variable(path="var.my_var", type=Fake)),
            {"nested_field": "${var.my_var}"},
        ),
        (
            [{"a": Fake(enum_field=Color.RED)}],
            [{"a": {"enum_field": "red"}}],
        ),
        (
            [Fake(enum_field=Color.RED)],
            [{"enum_field": "red"}],
        ),
        (
            Variable(path="var.my_var", type=int),
            "${var.my_var}",
        ),
    ],
)
def test_transform_to_json_value(input, expected):
    assert _transform_to_json_value(input) == expected


@pytest.mark.parametrize(
    ("resource", "expected"),
    [
        (
            MaterializedFeature(feature_name="f", streaming_mode=StreamingMode()),
            {"feature_name": "f", "streaming_mode": {}},
        ),
        (
            Job(name="j", run_as=JobRunAs(service_principal_name=None)),
            {"name": "j"},
        ),
        (App(name="app"), {"name": "app"}),
        (App(name="app", user_api_scopes=[]), {"name": "app", "user_api_scopes": []}),
        (
            App.from_dict({"name": "app", "user_api_scopes": []}),
            {"name": "app", "user_api_scopes": []},
        ),
        (
            App.from_dict(cast(Any, {"name": "app", "user_api_scopes": None})),
            {"name": "app"},
        ),
        (App.from_dict(cast(AppDict, asdict(App(name="app")))), {"name": "app"}),
        (Cluster(libraries=[]), {"libraries": []}),
        (ServicePrincipal(display_name="sp"), {"display_name": "sp"}),
        (
            ServicePrincipal(display_name="sp", entitlements=[]),
            {"display_name": "sp", "entitlements": []},
        ),
        (
            ModelServingEndpoint(name="endpoint", tags=[]),
            {"name": "endpoint"},
        ),
        (Job(tasks=[]), {}),
    ],
)
def test_transform_to_json_value_generated_classes(resource, expected):
    assert resource.as_dict() == expected


def test_rebinding_default_list_makes_it_explicit():
    app = App(name="app")
    assert isinstance(app.user_api_scopes, list)
    app.user_api_scopes = list(app.user_api_scopes)
    assert app.as_dict() == {"name": "app", "user_api_scopes": []}


def test_copies_preserve_unset_list():
    app = App(name="app")
    assert replace(app).as_dict() == {"name": "app"}
    assert copy.deepcopy(app).as_dict() == {"name": "app"}


def test_in_place_mutation_preserves_unset_list():
    app = App(name="app")
    assert isinstance(app.user_api_scopes, list)
    app.user_api_scopes.append("sql")
    app.user_api_scopes.clear()
    assert app.as_dict() == {"name": "app"}
