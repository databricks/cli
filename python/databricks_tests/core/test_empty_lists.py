import copy
import pickle
from dataclasses import asdict, dataclass, field, replace

import pytest

from databricks.bundles.apps import App
from databricks.bundles.clusters import Cluster
from databricks.bundles.core import Variable
from databricks.bundles.core._transform_to_json import _transform_to_json_object
from databricks.bundles.jobs import Job
from databricks.bundles.model_serving_endpoints import ModelServingEndpoint


@pytest.mark.parametrize(
    "model, field_name",
    [
        (App(name="app"), "user_api_scopes"),
        (Cluster(), "libraries"),
        (ModelServingEndpoint(name="endpoint"), "tags"),
    ],
)
def test_allowlisted_fields(model, field_name):
    assert field_name not in model.as_dict()
    assert replace(model, **{field_name: []}).as_dict()[field_name] == []


def test_app_list_construction_and_conversion():
    assert App(name="app").as_dict() == {"name": "app"}
    assert App(name="app", user_api_scopes=[]).as_dict()["user_api_scopes"] == []
    assert (
        App.from_dict({"name": "app", "user_api_scopes": []}).as_dict()[
            "user_api_scopes"
        ]
        == []
    )
    assert "user_api_scopes" not in App.from_dict({"name": "app"}).as_dict()
    assert (
        "user_api_scopes"
        not in App.from_dict({"name": "app", "user_api_scopes": None}).as_dict()
    )  # type: ignore
    assert App(name="app", user_api_scopes=["sql"]).as_dict()["user_api_scopes"] == [
        "sql"
    ]
    assert (
        App(
            name="app", user_api_scopes=Variable(path="var.scopes", type=list[str])
        ).as_dict()["user_api_scopes"]
        == "${var.scopes}"
    )


def test_copies_preserve_unset_list():
    app = App(name="app")
    for copied in (
        replace(app),
        copy.deepcopy(app),
        pickle.loads(pickle.dumps(app)),
        App(**asdict(app)),
    ):
        assert "user_api_scopes" not in copied.as_dict()
    assert replace(app, user_api_scopes=[]).as_dict()["user_api_scopes"] == []


def test_rebinding_empty_default_makes_it_explicit():
    app = App(name="app")
    scopes = app.user_api_scopes
    assert isinstance(scopes, list)
    # Each common rebinding operation must discard the sentinel.
    for copied in (scopes[:], scopes + [], scopes.copy(), [scope for scope in scopes]):  # noqa: RUF005, C416
        app.user_api_scopes = copied
        assert app.as_dict()["user_api_scopes"] == []


def test_in_place_mutation_preserves_unset():
    app = App(name="app")
    scopes = app.user_api_scopes
    assert isinstance(scopes, list)
    scopes.append("sql")
    assert app.as_dict()["user_api_scopes"] == ["sql"]
    scopes.clear()
    assert "user_api_scopes" not in app.as_dict()


def test_other_lists_keep_omitempty():
    assert "tasks" not in Job(tasks=[]).as_dict()
    assert "tasks" not in Job.from_dict({"tasks": []}).as_dict()

    @dataclass
    class Fake:
        values: list[str] = field(default_factory=list)

    assert _transform_to_json_object(Fake(values=[])) == {}
