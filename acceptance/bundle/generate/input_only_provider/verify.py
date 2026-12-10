#!/usr/bin/env python3

import json
from pathlib import Path

inputs = json.loads(Path("inputs.json").read_text())
generated = json.loads(Path("LOG.config").read_text())["resources"]["model_provider_services"]["generated_provider"]
assert (
    generated["config"]["openai"]["direct"]["api_key"]["plaintext"] == inputs["config.openai.direct.api_key.plaintext"]
)
assert generated["parent"] == "schemas/main.default"
assert generated["model_provider_service_id"] == "input-only-provider"
print("Generated provider preserves its identity and the actual authored credential.")
