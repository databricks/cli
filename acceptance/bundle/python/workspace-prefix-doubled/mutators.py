from dataclasses import replace

from databricks.bundles.clusters import Cluster, InitScriptInfo, WorkspaceStorageInfo
from databricks.bundles.core import cluster_mutator


@cluster_mutator
def add_init_script(cluster: Cluster) -> Cluster:
    # from_yaml and from_python already set the init script themselves.
    if cluster.cluster_name != "from_mutator":
        return cluster

    return replace(
        cluster,
        init_scripts=[
            InitScriptInfo(
                workspace=WorkspaceStorageInfo(
                    destination="/Workspace${workspace.file_path}/init.sh",
                ),
            ),
            InitScriptInfo(
                workspace=WorkspaceStorageInfo(
                    destination="/Workspace/${workspace.file_path}/init_slash.sh",
                ),
            ),
            InitScriptInfo(
                workspace=WorkspaceStorageInfo(
                    destination="/Workspace${var.init_dir}/init_var.sh",
                ),
            ),
        ],
    )
