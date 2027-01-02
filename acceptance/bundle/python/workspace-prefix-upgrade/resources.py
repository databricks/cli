from databricks.bundles.core import Resources


def load_resources() -> Resources:
    resources = Resources()

    # The same monitor as from_yaml in databricks.yml.
    resources.add_data_quality_monitor(
        "from_python",
        {
            "object_type": "table",
            "object_id": "11111111-2222-3333-4444-555555555556",
            "data_profiling_config": {
                "assets_dir": "/Workspace${workspace.root_path}/assets_python",
                "output_schema_id": "66666666-7777-8888-9999-000000000000",
                "snapshot": {},
            },
        },
    )

    return resources
