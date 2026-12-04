#!/usr/bin/env bash
# Replays the release rules of scripts/release_plan.sh in a scratch repository.
set -euo pipefail

plan="$(cd "$(dirname "$0")/.." && pwd)/scripts/release_plan.sh"
work=$(mktemp -d); trap 'rm -rf "$work"' EXIT
cd "$work"
git init -q
git config user.name test
git config user.email test@example.invalid
# The scratch repository must not inherit a signing setup from the machine.
git config commit.gpgsign false
git config tag.gpgsign false

commit() { # commit FILE: change FILE and commit it
  date +%s%N >> "$1"
  git add "$1"
  git commit -q -m "change $1"
}

expect() { # expect WANT_STATUS WANT_STDOUT VERSION
  local status=0 out
  out=$(bash "$plan" "$3" 2>/dev/null) || status=$?
  if [[ "$status" != "$1" || "$out" != "$2" ]]; then
    echo "release-plan $3: want exit $1 and '$2', got exit $status and '$out'" >&2
    exit 1
  fi
}

commit Cargo.toml
expect 0 'tag=' 0.1.0-dev
expect 0 'tag=' 0.1.0-rc.0
expect 2 '' 0.1.0
expect 0 $'tag=v0.1.0-rc.1\nprerelease=true' 0.1.0-rc.1

git tag v0.1.0-rc.1
expect 0 'tag=' 0.1.0-rc.1
commit Cargo.toml
commit Cargo.lock
expect 0 $'tag=v0.1.0\nprerelease=false' 0.1.0

commit main.rs
expect 2 '' 0.1.0
expect 0 $'tag=v0.1.0-rc.2\nprerelease=true' 0.1.0-rc.2
git tag v0.1.0-rc.2
git tag v0.1.0-rc.10 v0.1.0-rc.1
expect 2 '' 0.1.0
git tag -d v0.1.0-rc.10 >/dev/null
expect 0 $'tag=v0.1.0\nprerelease=false' 0.1.0

git tag v0.1.0
expect 0 'tag=' 0.1.0
expect 2 '' 0.2.0
echo "release-plan: rules hold"
