build:
    go build -o bin/overtruss ./cmd/overtruss
    go build -o bin/gomove ./cmd/gomove

format-catalog:
    node site/scripts/catalog-format.mjs

# Install every OverTruss CLI from this checkout into ~/.local/bin.
install: install-go install-rust install-web install-node install-python

# Install the Go CLIs (overtruss and gomove) from this checkout into ~/.local/bin.
install-go:
    GOBIN="$HOME/.local/bin" go install ./cmd/overtruss ./cmd/gomove

# Install a tagged version (e.g. v1.2.3-rc.1) into ~/.local/bin for preview.
install-at version:
    GOBIN="$HOME/.local/bin" go install github.com/jrepp/overtruss/cmd/overtruss@{{version}}
    GOBIN="$HOME/.local/bin" go install github.com/jrepp/overtruss/cmd/gomove@{{version}}

# Install a candidate and preview it against a target repository root.
preview version root:
    @just install-at {{version}}
    overtruss check --strict --point ci {{root}}
    overtruss map --root {{root}}

# Validate a version against the Go module conventions.
version-check version:
    go run ./cmd/versioncheck {{version}}

# Install the experimental Rust CLI into ~/.local/bin.
install-rust:
    cargo install --force --locked --target-dir target --path rust --root "$HOME/.local"

# Install the experimental web CLI into ~/.local/bin.
install-web:
    cargo install --force --locked --target-dir target --path rust/web --root "$HOME/.local"

# Install the experimental Node.js CLI into ~/.local/bin.
install-node:
    cargo install --force --locked --target-dir target --path rust/node --root "$HOME/.local"

# Install the experimental Python CLI into ~/.local/bin.
install-python:
    cargo install --force --locked --target-dir target --path rust/python --root "$HOME/.local"

# Install released or candidate Rust CLI binaries (e.g. v1.2.3-rc.1) for this host.
#
# A Linux host prefers the release's static musl build, which runs on any glibc
# version, and falls back to the glibc build when the release predates it.
install-rust-at version:
    #!/usr/bin/env bash
    set -euo pipefail
    host="$(rustc -vV | sed -n 's/^host: //p')"
    triple="$host"
    if [[ "$host" == *-unknown-linux-gnu ]]; then
      musl="${host%-gnu}-musl"
      assets="$(gh release view {{version}} --repo jrepp/overtruss --json assets --jq '.assets[].name')"
      if grep -qxF "overtruss-rust-$musl.tar.gz" <<<"$assets"; then
        triple="$musl"
      fi
    fi
    work=$(mktemp -d); trap 'rm -rf "$work"' EXIT
    gh release download {{version}} --repo jrepp/overtruss --dir "$work" --pattern "overtruss-*-$triple.tar.gz" --pattern SHA256SUMS
    test -f "$work/overtruss-rust-$triple.tar.gz"
    (cd "$work" && shasum -a 256 --ignore-missing --check SHA256SUMS)
    mkdir -p "$HOME/.local/bin"
    for bin in overtruss-rust overtruss-web overtruss-node overtruss-python; do
      archive="$work/$bin-$triple.tar.gz"
      if [[ -f "$archive" ]]; then
        tar -xzf "$archive" -C "$HOME/.local/bin" "$bin"
        "$HOME/.local/bin/$bin" version
      fi
    done

# Install a Rust candidate and run every native check against a Cargo workspace.
preview-rust version manifest:
    @just install-rust-at {{version}}
    overtruss-rust list | while read -r code _; do overtruss-rust check "$code" --manifest-path {{manifest}} || true; done

# Set the version in the root Cargo.toml, e.g. 1.2.3-rc.1, then 1.2.3 to release it.
release-version version:
    sed -i.bak '/^\[workspace.package\]/,/^\[/s/^version = ".*"/version = "{{version}}"/' Cargo.toml && rm Cargo.toml.bak
    cargo update --workspace --offline
    bash scripts/release_plan.sh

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
      rust.*) cargo test --locked -p overtruss-rust --test acceptance -- acceptance_index_covers_every_truss truss_acceptance ;;
      java.*|kotlin.*) just jvm-acceptance "$1" ;;
      css.*|html.*) just web-acceptance "$1" ;;
      javascript.*|typescript.*) cargo test --locked -p overtruss-node --test fixtures ;;
      python.*) just python-acceptance "$1" ;;
      contract.*) go test -count=1 -v ./cmd/overtruss -run '^TestAPIContractWorkedAcceptance$' ;;
      *) echo "expected a Go, Rust, Java, Kotlin, CSS, HTML, JavaScript, TypeScript, Python or Contract truss code" >&2; exit 2 ;;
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
    go run ./cmd/overtruss architecture validate
    python3 -B -m unittest discover -s test-support -p test_pr_allowances.py
    python3 -B -m unittest discover -s test-support -p test_pr_preflight.py
    python3 -B -m unittest discover -s examples/import-impact
    bash test-support/release-plan.sh
    result=$(mktemp); trap 'rm -f "$result"' EXIT; go run ./cmd/overtruss check --strict --point ci --out "$result" .
    go run ./cmd/overtruss llms | cmp - truss/llms.txt

journeys:
    bash test-support/overtruss-journeys.sh

rust-test:
    cargo fmt --all --check
    OVERTRUSS_REGRESSION_CODE= cargo test --workspace --locked
    cargo run --quiet --locked -p overtruss-rust -- check --all
    cargo run --quiet --locked -p overtruss-rust -- llms | cmp - truss/llms.txt
    cargo run --quiet --locked -p overtruss-web -- llms | cmp - truss/llms.txt
    cargo run --quiet --locked -p overtruss-node -- llms | cmp - truss/llms.txt
    cargo run --quiet --locked -p overtruss-node -- check --all .
    cargo run --quiet --locked -p overtruss-python -- llms | cmp - truss/llms.txt
    cargo run --quiet --locked -p overtruss-python -- check --all .

jvm-tools:
    mvn -q -f java/pom.xml package

# Build the native web checker the acceptance lane replays its fixtures with.
web-tools:
    cargo build --locked -p overtruss-web

# Build the native Node.js checker the shared-conformance lane replays with.
node-tools:
    cargo build --locked -p overtruss-node

# Build the native Python checker the shared-conformance lane replays with.
python-tools:
    cargo build --locked -p overtruss-python

[positional-arguments]
jvm-acceptance code="": jvm-tools
    OVERTRUSS_JVM_ACCEPTANCE=1 OVERTRUSS_REGRESSION_CODE="$1" go test -count=1 -v ./cmd/overtruss -run '^TestJVMAcceptance$'

# Replay the web acceptance matrix, or one truss with `just web-acceptance CODE`.
[positional-arguments]
web-acceptance code="": web-tools
    OVERTRUSS_WEB_ACCEPTANCE=1 OVERTRUSS_REGRESSION_CODE="$1" go test -count=1 -v ./cmd/overtruss -run '^TestWebAcceptance$'

# Replay the Python acceptance matrix and engine producer audit, or one truss with `just python-acceptance CODE`.
[positional-arguments]
python-acceptance code="": python-tools
    OVERTRUSS_REGRESSION_CODE="$1" cargo test --locked -p overtruss-python --test fixtures
    OVERTRUSS_PYTHON_ACCEPTANCE=1 OVERTRUSS_REGRESSION_CODE="$1" go test -count=1 -v ./cmd/overtruss -run '^Test(PythonAcceptance|PythonProducerWorkerAndPolyglotAudit)$'

import-tools: jvm-tools
    npm --prefix typescript ci --ignore-scripts --no-audit --no-fund

[positional-arguments]
capabilities *args:
    go run scripts/capabilities.go "$@"

# Checkout-only acceptance authoring, coverage audit, replay and guidance.
[positional-arguments]
maintainer *args:
    go run scripts/maintainer.go scripts/maintainer_acceptance.go "$@"

[positional-arguments]
maintainer-test:
    go test scripts/maintainer.go scripts/maintainer_acceptance.go scripts/maintainer_test.go

[positional-arguments]
shared-conformance *policies: build jvm-tools node-tools python-tools
    go test scripts/capabilities.go scripts/capabilities_test.go
    just maintainer-test
    just maintainer audit --json > /dev/null
    python3 -B scripts/shared_defaults.py
    python3 -B test-support/shared_policies.py "$@"

language-imports: import-tools jvm-acceptance shared-conformance
    python3 -B -m unittest discover -s test-support -p test_language_imports.py

# Audit a mixed JVM and JavaScript/TypeScript tree with the checkout's frontends.
[positional-arguments]
audit-imports root policy *options:
    #!/usr/bin/env bash
    set -eu
    work=$(mktemp -d)
    trap 'rm -rf "$work"' EXIT
    go build -o "$work/overtruss" ./cmd/overtruss
    java/overtruss-jvm audit --json "$1" >"$work/jvm.json" || [[ $? == 1 ]]
    node typescript/cli.mjs audit --json "$1" "$2" >"$work/typescript.json" || [[ $? == 1 ]]
    shift 2
    (cd "$work" && ./overtruss report "$@" jvm.json typescript.json)

vendored-consumer:
    bash test-support/vendored-consumer.sh

# Redraw the marks and rewrite the design tokens into the pages that use them.
design:
    node design/marks/generate.mjs
    python3 scripts/design.py

# Fail on a stale generated region or a colour that is not in design/tokens.json.
design-check:
    python3 -B -m unittest discover -s test-support -p test_design.py
    python3 scripts/design.py --check

# Refresh the landing page's figures from both CLIs run on this repository.
site-snapshot:
    #!/usr/bin/env bash
    set -euo pipefail
    work=$(mktemp -d); trap 'rm -rf "$work"' EXIT
    go run ./cmd/overtruss map --out "$work/map.html" --data "$work/go.json" >/dev/null || [[ $? -eq 1 ]]
    rust=$(cargo run --quiet --locked -p overtruss-rust -- list | grep -c '^rust\.')
    python3 scripts/site_snapshot.py "$work/go.json" "$rust" > site/src/data/map-snapshot.json

site-test:
    npm --prefix site ci --no-audit --no-fund
    npm --prefix site test

# Hold each CLI's overtruss/map/v1 bundle to the contract the shared pages read.
# An audit that could not run every check exits 1 and still writes its bundle.
contract-test: site-test
    #!/usr/bin/env bash
    set -euo pipefail
    work=$(mktemp -d); trap 'rm -rf "$work"' EXIT
    go run ./cmd/overtruss map --out "$work/map.html" --data "$work/go.json" >/dev/null || [[ $? -eq 1 ]]
    cargo run --quiet --locked -p overtruss-rust -- map --data "$work/rust.json" >/dev/null || [[ $? -eq 1 ]]
    cargo run --quiet --locked -p overtruss-node -- map --data "$work/node.json" . >/dev/null || [[ $? -eq 1 ]]
    cargo run --quiet --locked -p overtruss-python -- map --data "$work/python.json" . >/dev/null || [[ $? -eq 1 ]]
    cargo run --quiet --locked -p overtruss-web -- map --data "$work/web.json" . >/dev/null || [[ $? -eq 1 ]]
    node site/test/contract.mjs "$work/go.json" "$work/rust.json" "$work/node.json" "$work/python.json" "$work/web.json"

[parallel]
ci: go-unit truss-acceptance self-check rust-test contract-test journeys vendored-consumer design-check language-imports web-check web-acceptance python-check python-acceptance

# Hold this repository's own web surface to the web design and accessibility
# checks: the site, the shared report and manual pages, and the map page.
web-check:
    cargo run --quiet --locked -p overtruss-web -- check --all .

# Hold this repository's own Python scripts and tooling to overtruss-python and
# run the Python validation suite.
python-check: python-tools
    cargo run --quiet --locked -p overtruss-python -- check --all .
    python3 -B -m unittest discover -s test-support -p test_python_validation.py
