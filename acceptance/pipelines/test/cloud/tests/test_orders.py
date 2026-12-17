from pyspark.pipelines.testing import TestPipeline, test_spark

test_pipeline = TestPipeline.active()

# The script substitutes UNIQUE_NAME, so the tables live in the bundle-managed schema.
SCHEMA = "main.pipeline_test_${UNIQUE_NAME}"


def test_daily_totals(test_spark):
    test_spark.sql(f"""
        CREATE TABLE {SCHEMA}.raw_orders AS
        SELECT * FROM VALUES
            ('2026-01-01', 100),
            ('2026-01-01', 250)
        AS t(order_date, amount)
    """)

    status = test_pipeline.run(test_spark, {f"{SCHEMA}.daily_totals"})
    assert status.is_success

    rows = test_spark.table(f"{SCHEMA}.daily_totals").collect()
    assert len(rows) == 1
    assert rows[0]["total"] == 350
