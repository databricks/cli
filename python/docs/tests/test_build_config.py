from pathlib import Path

from sphinx.config import Config


def test_cross_references_are_nitpicky_without_command_line_flags():
    docs_root = Path(__file__).resolve().parents[1]

    assert Config.read(str(docs_root)).nitpicky
