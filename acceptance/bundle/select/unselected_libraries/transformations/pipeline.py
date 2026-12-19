# Databricks notebook source
import dlt


@dlt.table
def t():
    return spark.range(1)
