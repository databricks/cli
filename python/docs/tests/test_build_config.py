import subprocess
from pathlib import Path

from sphinx.config import Config


def test_cross_references_are_nitpicky_without_command_line_flags():
    docs_root = Path(__file__).resolve().parents[1]

    assert Config.read(str(docs_root)).nitpicky


def test_site_name_matches_the_product_documentation():
    docs_root = Path(__file__).resolve().parents[1]
    config = Config.read(str(docs_root))
    config.add("html_title", None, "html", str)

    assert config.html_title == "Bundle configuration in Python"


def test_documentation_requirements_match_frozen_lock():
    python_root = Path(__file__).resolve().parents[2]
    exported = subprocess.run(
        [
            "uv",
            "export",
            "--frozen",
            "--only-group",
            "docs",
            "--no-hashes",
            "--no-header",
            "--no-emit-project",
        ],
        cwd=python_root,
        capture_output=True,
        check=True,
        text=True,
    )

    pins = [
        line
        for line in exported.stdout.splitlines()
        if not line.lstrip().startswith("#")
    ]
    assert (python_root / "docs" / "requirements.txt").read_text().splitlines() == pins
