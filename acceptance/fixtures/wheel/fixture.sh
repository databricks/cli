# The databricks-bundles wheel, for the Python support tests.
# Built into a new directory and moved into place, so a run in parallel never sees a partial one.
tmp="$FIXTURE_OUT/tmp.$$"
rm -rf "$tmp"
(cd "$TESTROOT/../python" && uv build -q --wheel --no-index --out-dir "$tmp")
wheels=("$tmp"/*.whl)
name=$(basename "${wheels[0]}")
mv -f "$tmp/$name" "$FIXTURE_OUT/$name"
rm -rf "$tmp"
echo "DATABRICKS_BUNDLES_WHEEL=$FIXTURE_OUT/$name" >> "$FIXTURE_ENV"
