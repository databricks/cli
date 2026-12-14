# Databricks notebook source
# Without dbutils.notebook.exit, a notebook task's output is empty: the Jobs API has no logs for it.
print("printed without exit")
