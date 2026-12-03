build:
    go build -o bin/overtruss ./cmd/overtruss

# Install the Go CLI from this checkout into ~/.local/bin.
install:
    GOBIN="$HOME/.local/bin" go install ./cmd/overtruss

# Install a tagged version (e.g. v1.2.3-rc.1) into ~/.local/bin for preview.
install-at version:
    GOBIN="$HOME/.local/bin" go install github.com/jrepp/overtruss/cmd/overtruss@{{version}}

# Install a candidate and preview it against a target repository root.
preview version root:
    @just install-at {{version}}
    overtruss check --strict --point ci {{root}}
    overtruss map --root {{root}}

# Validate a version against the Go module conventions.
version-check version:
    go run ./cmd/versioncheck {{version}}

# Install the experimental Rust CLI into the same directory.
install-rust:
    cargo install --locked --path rust --root "$HOME/.local"

test:
    OVERTRUSS_REGRESSION_CODE= OVERTRUSS_ACCEPTANCE=1 go test -count=1 ./...

[positional-arguments]
map *args:
    go run ./cmd/overtruss map "$@"

[positional-arguments]
regression code:
    #!/usr/bin/env bash
    set -eu
    export OVERTRUSS_REGRESSION_CODE="$1"
    case "$1" in
      go.*) OVERTRUSS_ACCEPTANCE=1 go test -count=1 -v ./cmd/overtruss -run '^Test(TrussAcceptance|AcceptanceIndexCoversEveryTruss)$' ;;
      rust.*) cargo test --locked -p overtruss-rust --test acceptance every_native_truss_runs_against_both_workspaces ;;
      *) echo "expected a Go or Rust truss code" >&2; exit 2 ;;
    esac

[positional-arguments]
allowances base candidate:
    go build -o bin/overtruss ./cmd/overtruss
    bin/overtruss allowances "$1" "$2"

# Check the committed PR candidate against the trusted base, then run CI.
[positional-arguments]
pr-preflight *args:
    python3 scripts/pr_preflight.py "$@"

truss-acceptance:
    OVERTRUSS_REGRESSION_CODE= OVERTRUSS_ACCEPTANCE=1 go test -count=1 ./cmd/overtruss -run '^(TestAcceptanceIndexCoversEveryTruss|TestTrussAcceptance)$'

truss-manual:
    OVERTRUSS_REGRESSION_CODE= OVERTRUSS_ACCEPTANCE=1 OVERTRUSS_MANUAL=update go test -count=1 ./cmd/overtruss -run '^TestTrussAcceptance$/^manual$'

go-unit:
    #!/usr/bin/env bash
    set -euo pipefail
    artifacts=$(mktemp -d)
    trap 'rm -rf "$artifacts"' EXIT
    go test -coverprofile="$artifacts/cover.out" -count=1 -skip '^(TestTrussAcceptance|TestAcceptanceIndexCoversEveryTruss)$' ./...
    go run ./cmd/overtruss audit --coverage "$artifacts/cover.out" --out "$artifacts/audit.json"

self-check:
    python3 -B -m unittest discover -s test-support -p test_pr_allowances.py
    python3 -B -m unittest discover -s test-support -p test_pr_preflight.py
    python3 -B -m unittest discover -s examples/import-impact
    result=$(mktemp); trap 'rm -f "$result"' EXIT; go run ./cmd/overtruss check --strict --point ci --out "$result" .
    go run ./cmd/overtruss llms | cmp - truss/llms.txt

journeys:
    bash test-support/overtruss-journeys.sh

rust-test:
    cargo fmt --all --check
    OVERTRUSS_REGRESSION_CODE= cargo test --workspace --locked
    cargo run --quiet --locked -p overtruss-rust -- check rust.workspace.path-dependencies-are-members
    cargo run --quiet --locked -p overtruss-rust -- check rust.workspace.registry-dependencies-have-version-constraints
    cargo run --quiet --locked -p overtruss-rust -- check rust.workspace.git-dependencies-pin-commits
    cargo run --quiet --locked -p overtruss-rust -- llms | cmp - truss/llms.txt

vendored-consumer:
    bash test-support/vendored-consumer.sh

site-test:
    npm --prefix site ci --no-audit --no-fund
    npm --prefix site test

[parallel]
ci: go-unit truss-acceptance self-check rust-test site-test journeys vendored-consumer
