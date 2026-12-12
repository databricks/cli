# The CLI under test: built from this checkout, or the one the harness flags select.
source ../lib.sh

if [ -n "${CMD_SERVER_URL:-}" ]; then
    # -inprocess: the test process runs the CLI and this script forwards commands to it.
    # The version comes from the harness: running a command in-process changes the
    # working directory of the test process, which is still discovering tests.
    cli="$TESTROOT/bin/callserver.py"
    version=$ACC_INPROCESS_VERSION
else
    if [ -n "$ACC_CLIPATH" ]; then
        cli=$ACC_CLIPATH
    elif [ -n "$ACC_USEVERSION" ]; then
        cli=$(download_cli.py "$ACC_USEVERSION" "$FIXTURE_CACHE_DIR/$ACC_USEVERSION")
    else
        cli="$FIXTURE_CACHE_DIR/databricks$EXE"
        cd "$TESTROOT/.."
        go_build "$cli" ${CLI_GOCOVERDIR:+-cover} .
    fi
    # Only stdout: a -cover binary warns on stderr when GOCOVERDIR is not set.
    version=$("$cli" version)
    version=${version#Databricks CLI v}
fi
echo "CLI=$cli" >> "$FIXTURE_ENV"

# A dev build is "1.2.0-dev+<git sha>"; the [CLI_VERSION]+sha repl in acceptance/test.toml
# drops the sha, so fixture data that stores the bare version is normalized as well.
add_repl.py "${version%%+*}" CLI_VERSION
