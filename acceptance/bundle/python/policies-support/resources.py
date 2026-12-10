from databricks.bundles.core import Resources


def load_resources() -> Resources:
    resources = Resources()

    resources.add_policy(
        "my_policy_2",
        {
            "name": "my_policy_2",
            "on_securable_type": "SCHEMA",
            "on_securable_fullname": "main.default",
            "for_securable_type": "MODEL_SERVICE",
            "policy_type": "POLICY_TYPE_SERVICE",
            "to_principals": ["account users"],
            "comment": "My policy (2)",
            "service": {
                "mode": "ENFORCE",
                "phases": ["POST_CALL"],
                "builtin": {
                    "llm_judge": {
                        "guardrail": "JAILBREAK",
                        "model_service_name": "model-services/main.default.judge",
                    },
                },
            },
        },
    )

    return resources
