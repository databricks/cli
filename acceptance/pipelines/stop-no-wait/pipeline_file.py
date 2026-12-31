import dlt
from pyspark.sql import SparkSession

spark = SparkSession.builder.getOrCreate()


@dlt.table
def my_table():
    return spark.range(10)
