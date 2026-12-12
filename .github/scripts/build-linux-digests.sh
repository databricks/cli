#!/usr/bin/env bash
#
# Build the Linux binaries of a release and record their SHA-256, so that the
# goreleaser run that follows can link the digests into the other binaries
# (see "Linux binary digests" in .goreleaser.yaml).
#
# Usage: build-linux-digests.sh <goreleaser build arguments>
#   Pass the arguments that select the config and the snapshot mode exactly
#   as the release run gets them: the version is linked into the binaries, so
#   a different mode gives different bytes.
#
# Writes to $GITHUB_ENV, for the release run:
#   DATABRICKS_CLI_BUILD_TIMESTAMP     - one build time for every step
#   DATABRICKS_CLI_LINUX_ARM64_SHA256  - digest of the linux/arm64 binary
#   DATABRICKS_CLI_LINUX_AMD64_SHA256  - digest of the linux/amd64 binary
#
# Each step leaves the checkout as it found it: goreleaser refuses a dirty
# tree and a non-empty dist, and its before hook fills the skills snapshot
# in the tree (.goreleaser.yaml). Every step runs that hook again, so the
# binaries are built from the same snapshot as long as the hook is given
# DATABRICKS_SKILLS_FALLBACK_VERSION; if the steps do pick up different
# skills releases, check-linux-digest.sh fails the release run.

set -euo pipefail

export DATABRICKS_CLI_BUILD_TIMESTAMP="${DATABRICKS_CLI_BUILD_TIMESTAMP:-$(date +%s)}"

filled_by_before_hook=libs/skills/snapshot

# build_linux ARCH: prints the SHA-256 of the linux/ARCH binary.
build_linux() {
  local arch="$1"
  shift
  goreleaser build --id "linux-$arch" --clean "$@" >&2
  local binary
  binary=$(find dist -type f -name databricks -path "*linux_${arch}*")
  if [[ $(wc -l <<<"$binary") -ne 1 || -z "$binary" ]]; then
    echo "ERROR: expected one linux/$arch binary in dist, found: $binary" >&2
    exit 1
  fi
  sha256sum "$binary" | cut -d' ' -f1
  rm -rf dist
  # An older tag has no snapshot to fill.
  if [[ -d "$filled_by_before_hook" ]]; then
    git checkout -q -- "$filled_by_before_hook"
    git clean -fdq -- "$filled_by_before_hook"
  fi
}

# linux/arm64 carries no digest, linux/amd64 carries the arm64 digest.
DATABRICKS_CLI_LINUX_ARM64_SHA256=$(build_linux arm64 "$@")
export DATABRICKS_CLI_LINUX_ARM64_SHA256
DATABRICKS_CLI_LINUX_AMD64_SHA256=$(build_linux amd64 "$@")
export DATABRICKS_CLI_LINUX_AMD64_SHA256

echo "linux/arm64 $DATABRICKS_CLI_LINUX_ARM64_SHA256"
echo "linux/amd64 $DATABRICKS_CLI_LINUX_AMD64_SHA256"
{
  echo "DATABRICKS_CLI_BUILD_TIMESTAMP=$DATABRICKS_CLI_BUILD_TIMESTAMP"
  echo "DATABRICKS_CLI_LINUX_ARM64_SHA256=$DATABRICKS_CLI_LINUX_ARM64_SHA256"
  echo "DATABRICKS_CLI_LINUX_AMD64_SHA256=$DATABRICKS_CLI_LINUX_AMD64_SHA256"
} >>"${GITHUB_ENV:-/dev/stdout}"
