#!/usr/bin/env bash
# Decide what the current commit releases, from the version Cargo reports.
#
# Usage: release_plan.sh [VERSION]
#
# Prints `tag=vX.Y.Z[-rc.N]` and `prerelease=true|false` when the version is
# an unreleased candidate or release, and an empty `tag=` when there is nothing
# to release. Exits 2 when the version breaks a release rule:
#   - a release needs a candidate tag of the same X.Y.Z, and
#   - a release may differ from its latest candidate only in the version files.
set -euo pipefail

version="${1:-}"
if [[ -z "$version" ]]; then
  id=$(cargo pkgid --locked --offline -p overtruss-rust)
  version="${id##*[#@]}"
fi

if [[ ! "$version" =~ ^([0-9]+\.[0-9]+\.[0-9]+)(-rc\.[1-9][0-9]*)?$ ]]; then
  echo "release-plan: $version is a development version; nothing to release" >&2
  echo "tag="
  exit 0
fi
base="${BASH_REMATCH[1]}"
tag="v$version"

if git rev-parse --quiet --verify "refs/tags/$tag" >/dev/null; then
  echo "release-plan: $tag is already tagged; nothing to release" >&2
  echo "tag="
  exit 0
fi

if [[ "$version" == "$base" ]]; then
  candidate=$(git tag --list "v$base-rc.*" --sort=-version:refname | head -1)
  if [[ -z "$candidate" ]]; then
    echo "release-plan: $tag needs a previewed candidate; set the version to $base-rc.1 first" >&2
    exit 2
  fi
  changed=$(git diff --name-only "$candidate" HEAD -- . ':(exclude)Cargo.toml' ':(exclude)Cargo.lock')
  if [[ -n "$changed" ]]; then
    echo "release-plan: $tag differs from $candidate beyond the version; cut another candidate. Changed:" >&2
    echo "$changed" >&2
    exit 2
  fi
  echo "tag=$tag"
  echo "prerelease=false"
else
  echo "tag=$tag"
  echo "prerelease=true"
fi
