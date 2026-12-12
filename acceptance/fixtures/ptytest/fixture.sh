# ptytest drives the programs of the terminal tests (see acceptance/internal/ptytest/README.md).
# It builds on every platform: on Windows the binary fails at start, which is a clearer
# error than a missing binary.
source ../lib.sh
cd "$TESTROOT"
go_build "$FIXTURE_CACHE_DIR/ptytest$EXE" ./internal/ptytest
echo "$FIXTURE_CACHE_DIR" >> "$FIXTURE_PATH"
