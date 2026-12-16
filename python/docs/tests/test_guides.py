import ast
import importlib
import shutil
import sys
from io import StringIO
from pathlib import Path

import pytest
from docutils import nodes
from sphinx.application import Sphinx

from databricks.bundles.core import Bundle, Resources
from databricks.bundles.jobs import Job


@pytest.fixture(scope="module")
def guide_blocks(tmp_path_factory):
    docs_root = Path(__file__).resolve().parents[1]
    build_root = tmp_path_factory.mktemp("guide-documents")
    application = Sphinx(
        srcdir=docs_root,
        confdir=docs_root,
        outdir=build_root / "output",
        doctreedir=build_root / "doctrees",
        buildername="dummy",
        confoverrides={"extensions": ["sphinx.ext.doctest"]},
        status=StringIO(),
        warning=StringIO(),
        freshenv=True,
    )

    result = {}
    for document in ("resources", "customization"):
        document_name = f"guides/{document}"
        application.builder.read_doc(document_name)
        result[document] = list(
            application.env.get_doctree(document_name).findall(nodes.literal_block)
        )

    return result


def _python_examples(blocks, group):
    return [
        block.astext()
        for block in blocks
        if block.get("testnodetype") == "testcode" and group in block["groups"]
    ]


def _entry_points(configuration):
    return [
        ast.literal_eval(line.strip()[2:])
        for line in configuration.splitlines()
        if line.strip().startswith("- ")
    ]


def test_resource_guides_compose_with_template_loader(
    guide_blocks, tmp_path, monkeypatch
):
    repository_root = Path(__file__).resolve().parents[3]
    template_resources = (
        repository_root
        / "acceptance/bundle/templates/pydabs/init-classic/output/my_pydabs/resources"
    )
    project_resources = tmp_path / "resources"
    shutil.copytree(template_resources, project_resources)
    reports, report_factory = _python_examples(guide_blocks["resources"], "resources")
    (project_resources / "reports.py").write_text(reports)
    (project_resources / "report_factory.py").write_text(report_factory)
    [team_factory] = _python_examples(guide_blocks["customization"], "variables")
    (project_resources / "team_reports.py").write_text(team_factory)
    [mutator] = _python_examples(guide_blocks["customization"], "mutator")
    (project_resources / "customize.py").write_text(mutator)

    [registration] = [
        block.astext()
        for block in guide_blocks["customization"]
        if block.get("language") == "yaml" and "resources:" in block.astext()
    ]
    loaders = _entry_points(registration)
    bundle = Bundle(target="dev", variables={"team": "analytics"})
    resources = Resources()
    monkeypatch.syspath_prepend(str(tmp_path))
    original_modules = {
        name: module
        for name, module in sys.modules.items()
        if name == "resources" or name.startswith("resources.")
    }
    for name in original_modules:
        del sys.modules[name]

    try:
        for entry_point in loaders:
            module_name, function_name = entry_point.split(":")
            factory = getattr(importlib.import_module(module_name), function_name)
            resources.add_resources(factory(bundle))

        assert not resources.diagnostics.has_error(), resources.diagnostics
        assert set(resources.jobs) == {
            "sample_job",
            "daily_report",
            "generated_report",
            "team_report",
        }
        assert resources.pipelines
        tag_jobs = importlib.import_module("resources.customize").tag_jobs
        for job in resources.jobs.values():
            assert tag_jobs.function(bundle, job).tags["team"] == "analytics"
    finally:
        for name in tuple(sys.modules):
            if name == "resources" or name.startswith("resources."):
                del sys.modules[name]
        sys.modules.update(original_modules)


def test_customization_settings_preserve_resource_factories(guide_blocks):
    [existing] = [
        block.astext()
        for block in guide_blocks["resources"]
        if block.get("language") == "yaml" and "resources:" in block.astext()
    ]
    configurations = [
        block.astext()
        for block in guide_blocks["customization"]
        if block.get("language") == "yaml"
    ]
    [loaders] = [block for block in configurations if "resources:" in block]
    assert set(_entry_points(existing)) < set(_entry_points(loaders))
    assert "resources.team_reports:load_team_reports" in _entry_points(loaders)
    [mutators] = [block for block in configurations if "mutators:" in block]
    assert mutators.startswith("mutators:\n")
    assert "resources:" not in mutators
    assert "venv_path:" not in mutators


def test_mutator_preserves_whole_map_resource_references(guide_blocks):
    [example] = _python_examples(guide_blocks["customization"], "mutator")
    namespace = {}
    exec(example, namespace)
    bundle = Bundle(target="dev", variables={"team": "analytics"})
    original = Job.from_dict(
        {"name": "yaml_report", "tags": "${resources.schemas.s.properties}"}
    )

    tagged = namespace["tag_jobs"].function(bundle, original)

    assert tagged is original
    assert tagged.as_dict()["tags"] == "${resources.schemas.s.properties}"
