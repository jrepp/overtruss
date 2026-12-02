#!/bin/bash
# Check the staged copy of overtruss, its registry and its input files.
set -euo pipefail

repo=$(git rev-parse --show-toplevel)
cd "$repo"
if git diff --cached --quiet --no-renames -- '*.go' truss/ go/acceptance.yml .golangci.yml go.mod go.sum go.work go.work.sum; then
  exit 0
fi

base=$(git rev-parse HEAD)
tree=$(git write-tree)
snapshot=$(git commit-tree "$tree" -p "$base" -m "overtruss: staged tree")

# Commit hooks can inherit a temporary index from Git. The detached checkout
# must use its own index, including when Git is committing selected paths.
while IFS= read -r variable; do unset "$variable"; done < <(git rev-parse --local-env-vars)
scratch=$(mktemp -d)
checkout="$scratch/staged"
cleanup() {
  if [ -e "$checkout/.git" ]; then
    git worktree remove --force "$checkout"
  fi
  rmdir "$scratch"
}
trap cleanup EXIT
git -c core.hooksPath=/dev/null worktree add --quiet --detach "$checkout" "$snapshot"

echo "overtruss: checking staged changes (point pre-commit, strict)"
if ! (cd "$checkout" && go run ./cmd/overtruss check -base "$base" -point pre-commit -strict -out "$repo/.overtruss/result.json"); then
  cat <<'MSG'
overtruss: the staged change does not pass at point "pre-commit".
Inspect the named truss with overtruss findings CODE. Fix the code for a
blocking rule. See docs/dev/trusses.md for reviewed allowance changes.
MSG
  exit 1
fi
