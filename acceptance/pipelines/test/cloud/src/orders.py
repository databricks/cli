from pyspark import pipelines as dp
from pyspark.sql import functions as F


@dp.table(name="main.orders_fixture.daily_totals")
def daily_totals():
    return spark.read.table("main.orders_fixture.raw_orders").groupBy("order_date").agg(F.sum("amount").alias("total"))
