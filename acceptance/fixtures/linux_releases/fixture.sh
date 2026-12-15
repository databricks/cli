# Linux release archives of the CLI, which the cloud ssh tunnel tests install on a cluster.
# Locally, and for a released CLI (-useversion), there is nothing to build.
source ../lib.sh
if [ -z "${CLOUD_ENV:-}" ] || [ -n "$ACC_USEVERSION" ]; then
    exit 0
fi
cd "$TESTROOT/.."
# arm64 first: by the time amd64 builds, the cli fixture has compiled its objects on a linux/amd64 host.
for arch in arm64 amd64; do
    GOOS=linux GOARCH=$arch go_build "$FIXTURE_CACHE_DIR/$arch/databricks" ${CLI_GOCOVERDIR:+-cover} .
    zip_file.py "$FIXTURE_CACHE_DIR/databricks_cli_linux_$arch.zip" "$FIXTURE_CACHE_DIR/$arch/databricks" databricks
done
echo "CLI_RELEASES_DIR=$FIXTURE_CACHE_DIR" >> "$FIXTURE_ENV"
