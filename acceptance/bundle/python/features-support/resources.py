from databricks.bundles.core import Resources
from databricks.bundles.features import (
    AggregationFunction,
    DataSource,
    DeltaTableSource,
    Feature,
    Function,
    LastFunction,
    RollingWindow,
    SawtoothWindow,
    StreamSource,
    SumFunction,
    TimeWindow,
)


def load_resources() -> Resources:
    resources = Resources()

    resources.add_feature(
        "my_feature_2",
        {
            "full_name": "main.default.my_feature_2",
            "description": "My Feature (2)",
            "source": {
                "delta_table_source": {"full_name": "main.default.my_source_2"},
            },
            "function": {
                "aggregation_function": {
                    "count_function": {"input": "value"},
                    "time_window": {
                        "sliding": {
                            "window_duration": "604800s",
                            "slide_duration": "86400s",
                        },
                    },
                },
            },
        },
    )

    resources.add_feature(
        "python_lifetime_rolling",
        Feature(
            full_name="main.default.python_lifetime_rolling",
            description="Lifetime rolling",
            source=DataSource(
                delta_table_source=DeltaTableSource(full_name="main.default.my_source_2"),
            ),
            function=Function(
                aggregation_function=AggregationFunction(
                    last=LastFunction(input="value"),
                    time_window=TimeWindow(rolling=RollingWindow()),
                ),
            ),
        ),
    )

    resources.add_feature(
        "python_lifetime_sawtooth",
        Feature(
            full_name="main.default.python_lifetime_sawtooth",
            description="Lifetime sawtooth",
            source=DataSource(
                stream_source=StreamSource(full_name="main.default.my_stream"),
            ),
            function=Function(
                aggregation_function=AggregationFunction(
                    sum=SumFunction(input="value"),
                    time_window=TimeWindow(sawtooth=SawtoothWindow()),
                ),
            ),
        ),
    )

    return resources
