import subprocess
from pathlib import Path

from sphinx.config import Config


def test_cross_references_are_nitpicky_without_command_line_flags():
    docs_root = Path(__file__).resolve().parents[1]

    assert Config.read(str(docs_root)).nitpicky


def test_documentation_requirements_match_frozen_lock():
    python_root = Path(__file__).resolve().parents[2]
    exported = subprocess.run(
        [
            "uv",
            "export",
            "--frozen",
            "--only-group",
            "dev",
            "--no-hashes",
            "--no-header",
            "--no-emit-project",
            "--prune",
            "pyright",
            "--prune",
            "pytest-cov",
            "--prune",
            "pytest",
            "--prune",
            "typing-extensions",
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
