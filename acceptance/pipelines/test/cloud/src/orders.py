from pyspark import pipelines as dp
from pyspark.sql import functions as F


# The script substitutes UNIQUE_NAME, so the tables live in the bundle-managed schema.
@dp.table(name="daily_totals")
def daily_totals():
    return (
        spark.read.table("main.pipeline_test_${UNIQUE_NAME}.raw_orders")
        .groupBy("order_date")
        .agg(F.sum("amount").alias("total"))
    )
