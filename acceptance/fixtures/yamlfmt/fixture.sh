# yamlfmt for bin/yamlcheck.py, at the version tools/go.mod pins.
source ../lib.sh
cd "$TESTROOT/../tools"
go_build "$FIXTURE_OUT/yamlfmt$EXE" github.com/google/yamlfmt/cmd/yamlfmt
echo "YAMLFMT=$FIXTURE_OUT/yamlfmt$EXE" >> "$FIXTURE_ENV"
