# Helpers for fixture scripts, which run from their own directory: source ../lib.sh

EXE=$(go env GOEXE)

# go_build OUTPUT [GO BUILD FLAGS...] PACKAGE builds a Go binary. Run it from the module
# directory the package is relative to. go build replaces OUTPUT only on success.
go_build() {
    local out=$1
    shift
    local flags=()
    if [ "$(go env GOHOSTOS)" = windows ]; then
        # Get this error on my local Windows:
        # error obtaining VCS status: exit status 128
        # Use -buildvcs=false to disable VCS stamping.
        flags+=(-buildvcs=false)
    fi
    # The package path goes last: go build reads anything after it as another package.
    go build -o "$out" "${flags[@]}" "$@"
}
