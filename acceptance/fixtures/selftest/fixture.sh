# Exercises every kind of export for acceptance/selftest/fixtures. Files are written next to
# their final name and moved into place, since another go test process may read them.
echo "$SELFTEST_VARIANT" > "$FIXTURE_CACHE_DIR/variant.txt.$$"
mv -f "$FIXTURE_CACHE_DIR/variant.txt.$$" "$FIXTURE_CACHE_DIR/variant.txt"
echo "SELFTEST_FILE=$FIXTURE_CACHE_DIR/variant.txt" >> "$FIXTURE_ENV"
# Not a path, so not replaced in the output.
echo "SELFTEST_PLAIN=plain value" >> "$FIXTURE_ENV"

mkdir -p "$FIXTURE_CACHE_DIR/bin"
printf '#!/bin/bash\necho "tool from fixture"\n' > "$FIXTURE_CACHE_DIR/bin/selftest-fixture-tool.$$"
chmod +x "$FIXTURE_CACHE_DIR/bin/selftest-fixture-tool.$$"
mv -f "$FIXTURE_CACHE_DIR/bin/selftest-fixture-tool.$$" "$FIXTURE_CACHE_DIR/bin/selftest-fixture-tool"
echo "$FIXTURE_CACHE_DIR/bin" >> "$FIXTURE_PATH"

add_repl.py "literal-from-fixture" FIXTURE_LITERAL
