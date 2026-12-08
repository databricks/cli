export SCHEMA_NAME=schema-$UNIQUE_NAME
trace envsubst < $TESTDIR/../databricks.yml.tmpl > databricks.yml
trap "trace '$CLI' schemas delete main.$SCHEMA_NAME" EXIT
# Only the name matters here; the full schema response gains backend-controlled fields over time.
trace $CLI schemas create $SCHEMA_NAME main | jq '{full_name}'
trace musterr $CLI bundle deploy
