from databricks.bundles.core import Resources


def load_resources() -> Resources:
    resources = Resources()

    # interface{} field authored as a serialized YAML string
    resources.add_metric_view(
        "my_metric_view_2",
        {
            "catalog_name": "main",
            "schema_name": "default",
            "name": "my_metric_view_2",
            "warehouse_id": "abc123",
            "comment": "My metric view (2)",
            "spec": 'version: "1.1"\nsource: main.default.orders\nmeasures:\n  - name: total\n    expr: COUNT(1)\n',
        },
    )

    # interface{} field authored as an inline dict
    resources.add_metric_view(
        "my_metric_view_3",
        {
            "catalog_name": "main",
            "schema_name": "default",
            "name": "my_metric_view_3",
            "warehouse_id": "abc123",
            "comment": "My metric view (3)",
            "spec": {
                "version": "1.1",
                "source": "main.default.orders",
                "measures": [
                    {
                        "name": "total",
                        "expr": "COUNT(1)",
                    },
                ],
            },
        },
    )

    return resources
