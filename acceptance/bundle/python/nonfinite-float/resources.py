from databricks.bundles.core import Resources


def load_resources() -> Resources:
    resources = Resources()
    # json.dump writes float("inf") as Infinity, which the CLI reads as +Inf.
    resources.add_job(
        "j",
        {
            "name": "job",
            "job_clusters": [
                {
                    "job_cluster_key": "c",
                    "new_cluster": {
                        "spark_version": "15.4.x-scala2.12",
                        "node_type_id": "Standard_DS3_v2",
                        "num_workers": 1,
                        "azure_attributes": {"spot_bid_max_price": float("inf")},
                    },
                }
            ],
        },
    )
    return resources
