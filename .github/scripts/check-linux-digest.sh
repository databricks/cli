#!/usr/bin/env bash
#
# Check a built Linux binary against the digest recorded for it.
# Called as a goreleaser post-hook for every built binary.
#
# The release builds the Linux binaries twice: once to record their SHA-256
# (build-linux-digests.sh), and again together with the binaries that carry
# those digests. If the second build differs from the first, the released
# Linux binaries would not match what the other binaries expect, so the
# build fails here, before anything is archived or published.
#
# Skips when:
#   - The binary is not a Linux build
#   - No digest is recorded for its architecture (local builds, and the
#     steps of build-linux-digests.sh that produce the digest)
#
# Environment variables (set by build-linux-digests.sh):
#   DATABRICKS_CLI_LINUX_AMD64_SHA256, DATABRICKS_CLI_LINUX_ARM64_SHA256

set -euo pipefail

binary="$1"
os="$2"
arch="$3"

[[ "$os" == "linux" ]] || exit 0

case "$arch" in
  amd64) want="${DATABRICKS_CLI_LINUX_AMD64_SHA256:-}" ;;
  arm64) want="${DATABRICKS_CLI_LINUX_ARM64_SHA256:-}" ;;
  *) exit 0 ;;
esac
[[ -n "$want" ]] || exit 0

got=$(sha256sum "$binary" | cut -d' ' -f1)
if [[ "$got" != "$want" ]]; then
  echo "ERROR: $binary has SHA-256 $got, but $want was recorded for linux/$arch: the build is not reproducible" >&2
  exit 1
fi
echo "linux/$arch matches the recorded SHA-256 $want"
