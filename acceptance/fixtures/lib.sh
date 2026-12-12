# Helpers for fixture scripts, which run from their own directory: source ../lib.sh

EXE=$(go env GOEXE)

# go_build OUTPUT [GO BUILD FLAGS...] PACKAGE builds a Go binary. Run it from the module
# directory the package is relative to. Build into $FIXTURE_CACHE_DIR, in place: when
# OUTPUT from an earlier run is up to date, go build leaves it alone instead of linking
# again (0.3s instead of 2.5s for the CLI).
go_build() {
    local out=$1
    shift
    if [ "$(go env GOHOSTOS)" = windows ]; then
        # Get this error on my local Windows:
        # error obtaining VCS status: exit status 128
        # Use -buildvcs=false to disable VCS stamping.
        # Prepended rather than kept in an array: bash 3.2 (macOS) treats an empty array as unset under -u.
        set -- -buildvcs=false "$@"
    fi
    # The package path goes last: go build reads anything after it as another package.
    go build -o "$out" "$@"
}
