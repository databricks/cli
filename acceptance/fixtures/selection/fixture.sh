# The test selection command, so a test can run it the way a developer does. Built here
# rather than run with "go run" from a test: tests run with a sandboxed HOME, which has
# no module cache, so building inside one fails to resolve imports.
source ../lib.sh
cd "$TESTROOT"
go_build "$FIXTURE_CACHE_DIR/selection$EXE" ./internal/selection/cmd
echo "SELECTION=$FIXTURE_CACHE_DIR/selection$EXE" >> "$FIXTURE_ENV"
