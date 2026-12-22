from dataclasses import replace

from databricks.bundles.clusters import Cluster
from databricks.bundles.core import (
    cluster_mutator,
    instance_pool_mutator,
    job_mutator,
    mlflow_model_mutator,
    pipeline_mutator,
    sql_warehouse_mutator,
    volume_mutator,
)
from databricks.bundles.instance_pools import InstancePool
from databricks.bundles.jobs import Job
from databricks.bundles.models import MlflowModel
from databricks.bundles.pipelines import Pipeline
from databricks.bundles.sql_warehouses import SqlWarehouse
from databricks.bundles.volumes import Volume


@job_mutator
def job(j: Job) -> Job:
    trigger = replace(j.trigger, pause_status=None)
    return replace(j, name="job by python", tags={"owner": "python"}, queue=None, run_as=None, trigger=trigger)


@pipeline_mutator
def pipeline(p: Pipeline) -> Pipeline:
    return replace(p, name="pipeline by python", edition=None, channel=None, continuous=True, run_as=None)


@cluster_mutator
def cluster(c: Cluster) -> Cluster:
    return replace(c, cluster_name="cluster by python", custom_tags={"owner": "python"}, autotermination_minutes=None)


@sql_warehouse_mutator
def warehouse(w: SqlWarehouse) -> SqlWarehouse:
    return replace(w, name="warehouse by python", auto_stop_mins=None, enable_photon=None, tags=None)


@volume_mutator
def volume(v: Volume) -> Volume:
    return replace(v, volume_type=None)


@mlflow_model_mutator
def model(m: MlflowModel) -> MlflowModel:
    return replace(m, name="model by python", tags=[{"key": "owner", "value": "python"}])


@instance_pool_mutator
def pool(ip: InstancePool) -> InstancePool:
    return replace(ip, instance_pool_name="pool by python", custom_tags={"owner": "python"})
