-- Orders of the last week.
SELECT o_orderkey, o_totalprice
FROM ${var.source_table}
WHERE o_orderdate >= current_date() - INTERVAL 7 DAYS;
