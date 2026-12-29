from databricks.bundles.core import Resources


def load_resources() -> Resources:
    resources = Resources()

    # In YAML: "Secret value must be a variable reference".
    resources.add_secret(
        "plain_text",
        {
            "catalog_name": "main",
            "schema_name": "default",
            "name": "plain_text",
            "value": "plain-text-secret",
        },
    )

    # In YAML: "Variable used for secret value must not have a default value".
    resources.add_secret(
        "variable_with_default",
        {
            "catalog_name": "main",
            "schema_name": "default",
            "name": "variable_with_default",
            "value": "${var.with_default}",
        },
    )

    return resources
