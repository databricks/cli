from pathlib import Path

from codegen.generated_docs import write_docs


def test_write_docs_preserves_authored_pages_and_tracks_public_packages(tmp_path):
    docs = tmp_path / "docs"
    docs.mkdir()
    authored = {
        "index.rst": "Hand-written landing page\n",
        "getting-started.rst": "Getting started\n",
        "databricks.bundles.core.rst": "Core API\n",
    }
    for name, content in authored.items():
        (docs / name).write_text(content)
    stale_page = docs / "databricks.bundles.removed.rst"
    stale_page.write_text("Stale resource\n")

    for namespace in ("volumes", "jobs", "sql_warehouses", "core", "_private"):
        package = tmp_path / "databricks" / "bundles" / namespace
        package.mkdir(parents=True)
        (package / "__init__.py").touch()
    (tmp_path / "databricks" / "bundles" / "not_a_package").mkdir()

    write_docs(str(tmp_path))

    for name, content in authored.items():
        assert (docs / name).read_text() == content
    assert not stale_page.exists()
    assert sorted(page.name for page in docs.glob("databricks.bundles.*.rst")) == [
        "databricks.bundles.core.rst",
        "databricks.bundles.jobs.rst",
        "databricks.bundles.sql_warehouses.rst",
        "databricks.bundles.volumes.rst",
    ]
    reference = (docs / "reference.rst").read_text()
    assert reference.endswith(
        "   databricks.bundles.core\n"
        "   databricks.bundles.jobs\n"
        "   databricks.bundles.sql_warehouses\n"
        "   databricks.bundles.volumes\n"
    )
    assert (
        (docs / "databricks.bundles.sql_warehouses.rst")
        .read_text()
        .startswith("SQL Warehouses\n")
    )

    first_output = {page.name: page.read_text() for page in docs.glob("*.rst")}
    write_docs(str(tmp_path))
    assert {page.name: page.read_text() for page in docs.glob("*.rst")} == first_output


def test_docs_sphinx_pin_matches_development_dependency():
    python_root = Path(__file__).resolve().parents[2]
    requirements = (python_root / "docs" / "requirements.txt").read_text().splitlines()
    sphinx_pin = next(
        requirement
        for requirement in requirements
        if requirement.startswith("sphinx==")
    )
    assert f'"{sphinx_pin}"' in (python_root / "pyproject.toml").read_text()
