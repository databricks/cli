# yamlfmt for bin/yamlcheck.py, at the version tools/go.mod pins.
source ../lib.sh
cd "$TESTROOT/../tools"
go_build "$FIXTURE_CACHE_DIR/yamlfmt$EXE" github.com/google/yamlfmt/cmd/yamlfmt
echo "YAMLFMT=$FIXTURE_CACHE_DIR/yamlfmt$EXE" >> "$FIXTURE_ENV"
