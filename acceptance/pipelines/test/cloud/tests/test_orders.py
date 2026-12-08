from pyspark.pipelines.testing import TestPipeline, test_spark

test_pipeline = TestPipeline.active()


def test_daily_totals(test_spark):
    test_spark.sql("""
        CREATE TABLE main.orders_fixture.raw_orders AS
        SELECT * FROM VALUES
            ('2026-01-01', 100),
            ('2026-01-01', 250)
        AS t(order_date, amount)
    """)

    status = test_pipeline.run(test_spark, {"main.orders_fixture.daily_totals"})
    assert status.is_success

    rows = test_spark.table("main.orders_fixture.daily_totals").collect()
    assert len(rows) == 1
    assert rows[0]["total"] == 350
