#!/bin/bash

$CLI schemas create "qm_inv_$UNIQUE_NAME" main -o json
create_table.py "main.qm_inv_$UNIQUE_NAME.test_table"
