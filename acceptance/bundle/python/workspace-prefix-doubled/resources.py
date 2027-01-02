from databricks.bundles.core import Resources


def load_resources() -> Resources:
    resources = Resources()

    # The same cluster as from_yaml in databricks.yml.
    resources.add_cluster(
        "from_python",
        {
            "cluster_name": "from_python",
            "spark_version": "15.4.x-scala2.12",
            "node_type_id": "i3.xlarge",
            "num_workers": 1,
            "init_scripts": [
                {
                    "workspace": {
                        "destination": "/Workspace${workspace.file_path}/init.sh",
                    },
                },
                {
                    "workspace": {
                        "destination": "/Workspace/${workspace.file_path}/init_slash.sh",
                    },
                },
                {
                    "workspace": {
                        "destination": "/Workspace${var.init_dir}/init_var.sh",
                    },
                },
            ],
        },
    )

    return resources
