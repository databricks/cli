# The databricks-bundles wheel, for the Python support tests: built from python/, or the
# one -wheelpath selects.
if [ -n "$ACC_WHEELPATH" ]; then
    echo "DATABRICKS_BUNDLES_WHEEL=$ACC_WHEELPATH" >> "$FIXTURE_ENV"
    exit 0
fi
# Built into a new directory and moved into place, so a run in parallel never sees a partial one.
tmp="$FIXTURE_CACHE_DIR/tmp.$$"
rm -rf "$tmp"
(cd "$TESTROOT/../python" && uv build -q --wheel --no-index --out-dir "$tmp")
wheels=("$tmp"/*.whl)
name=$(basename "${wheels[0]}")
mv -f "$tmp/$name" "$FIXTURE_CACHE_DIR/$name"
rm -rf "$tmp"
echo "DATABRICKS_BUNDLES_WHEEL=$FIXTURE_CACHE_DIR/$name" >> "$FIXTURE_ENV"
