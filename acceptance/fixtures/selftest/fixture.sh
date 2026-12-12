# Exercises every kind of export for acceptance/selftest/fixtures. Files are written next to
# their final name and moved into place, since another go test process may read them.
echo "$SELFTEST_VARIANT" > "$FIXTURE_OUT/variant.txt.$$"
mv -f "$FIXTURE_OUT/variant.txt.$$" "$FIXTURE_OUT/variant.txt"
echo "SELFTEST_FILE=$FIXTURE_OUT/variant.txt" >> "$FIXTURE_ENV"
# Not a path, so not replaced in the output.
echo "SELFTEST_PLAIN=plain value" >> "$FIXTURE_ENV"

mkdir -p "$FIXTURE_OUT/bin"
printf '#!/bin/bash\necho "tool from fixture"\n' > "$FIXTURE_OUT/bin/selftest-fixture-tool.$$"
chmod +x "$FIXTURE_OUT/bin/selftest-fixture-tool.$$"
mv -f "$FIXTURE_OUT/bin/selftest-fixture-tool.$$" "$FIXTURE_OUT/bin/selftest-fixture-tool"
echo "$FIXTURE_OUT/bin" >> "$FIXTURE_PATH"

add_repl.py "literal-from-fixture" FIXTURE_LITERAL
