#!/usr/bin/env bash
# User-journey validation for the overtruss CLI.
#
# Walks the enforcement and remediation journeys end to end with exit-code
# and output assertions. The journeys are documented in docs/dev/trusses.md
# ("User journeys"); this script is their executable form.
# Run: bash test-support/overtruss-journeys.sh
#
# The script is hermetic. It writes nothing into the source tree: every
# artifact goes to a temp directory, violations come from the checked-in
# acceptance fixtures, and scope inference runs in a throwaway git repository
# built in the temp directory. The result does not depend on whether the
# working tree is clean or dirty. The last journey asserts all of that.
#
# Not covered here: a compile error in scope. A broken package has to sit
# inside the module, which would be a tree write; the Go acceptance tests in
# cmd/overtruss own that case.
set -u
cd "$(dirname "$0")/.." || exit 2

tmp="$(mktemp -d)" || exit 2
cleanup() { rm -rf "$tmp"; }
trap cleanup EXIT
trap 'exit 130' HUP INT TERM

# snapshot describes everything this script must leave alone.
snapshot() {
	git status --short
	for f in .overtruss/result.json .overtruss/audit.json; do
		if [ -f "$f" ]; then cksum "$f"; else echo "absent $f"; fi
	done
}
before="$(snapshot)"

bin="$tmp/overtruss"
go build -o "$bin" ./cmd/overtruss || exit 2

fixtures="go/testdata/acceptance/go.errors.check-returned-errors"
good="$fixtures/good"
bad="$fixtures/bad"

pass=0
failed=0
out=""
code=0
# run captures a command's combined output and exit code in $out and $code.
run() {
	out="$("$@" 2>&1)"
	code=$?
}
ok() { echo "ok   $1"; pass=$((pass + 1)); }
fail() {
	echo "FAIL $1"
	printf '%s\n' "$out" | tail -n 15 | sed 's/^/     | /'
	failed=$((failed + 1))
}
expect_exit() {
	if [ "$code" -eq "$2" ]; then ok "$1 (exit $code)"; else fail "$1: exit $code, want $2"; fi
}
expect_grep() {
	if printf '%s\n' "$out" | grep -q -e "$2"; then ok "$1"; else fail "$1: pattern '$2' not found"; fi
}
expect_no_grep() {
	if printf '%s\n' "$out" | grep -q -e "$2"; then fail "$1: pattern '$2' found"; else ok "$1"; fi
}
# expect_order asserts the first line matching $2 comes before the first
# line matching $3.
expect_order() {
	first="$(printf '%s\n' "$out" | grep -n -e "$2" | head -n 1 | cut -d: -f1)"
	second="$(printf '%s\n' "$out" | grep -n -e "$3" | head -n 1 | cut -d: -f1)"
	if [ -n "$first" ] && [ -n "$second" ] && [ "$first" -lt "$second" ]; then
		ok "$1"
	else
		fail "$1: '$2' (line ${first:-none}) is not before '$3' (line ${second:-none})"
	fi
}

# A throwaway repository: its own module, a copy of the registry and the lint
# config, and one clean committed package. Every truss live at the hook and
# pre-commit points is a lint truss, so checks there need nothing else from
# this repository. Its git runs without the user's configuration.
repo="$tmp/repo"
tgit() {
	GIT_CONFIG_GLOBAL=/dev/null GIT_CONFIG_NOSYSTEM=1 git -C "$repo" \
		-c user.name=journey -c user.email=journey@example.test -c commit.gpgsign=false "$@"
}
mkdir -p "$repo/truss" "$repo/pkg/clean"
cp truss/registry.yml "$repo/truss/registry.yml"
cp .golangci.yml "$repo/.golangci.yml"
cp "$good"/*.go "$repo/pkg/clean/"
printf 'module example.test/journey\n\ngo %s\n' "$(go env GOVERSION | sed 's/^go//')" > "$repo/go.mod"
printf '.overtruss/\n' > "$repo/.gitignore"
tgit init -q -b main && tgit add -A && tgit commit -q -m base || exit 2
base_sha="$(tgit rev-parse --short=12 HEAD)"

echo "== journey 0: status affordance =="
run "$bin"
expect_exit "bare command exits 0" 0
expect_grep "status lists truss counts" "block .* · ratchet .* · review .* · observe"
expect_grep "status names the next actions" "overtruss check"
run "$bin" status extra
expect_exit "status rejects arguments" 2
expect_grep "status says why" "status takes no arguments"

echo "== journey 1: a clean scoped check passes; the artifact lands where asked =="
run "$bin" check --root "$repo" --point pre-commit -out "$tmp/j1.json" pkg/clean
expect_exit "check of the clean fixture exits 0" 0
expect_grep "verdict line cites point and decision" "point=pre-commit decision=pass"
expect_grep "gate metrics count input paths" "gate took .*scope input paths: 1$"
if [ -f "$tmp/j1.json" ]; then ok "artifact written to the -out path"; else fail "artifact written to the -out path"; fi

echo "== journey 2: a violation holds at ci with an affordance =="
run "$bin" check -out "$tmp/j2.json" "$bad"
expect_exit "check exits 1 on violation" 1
expect_grep "go.errors.check-returned-errors holds on its violation" "go.errors.check-returned-errors *block *hold *violations"
expect_grep "affordance cites rule, registry entry and waiver authority" \
	"→ Errors are checked · truss/registry.yml#go.errors.check-returned-errors · waivable only by review"
expect_no_grep "every ci worker ran" "did not run"

mkdir -p "$tmp/oldgo"
cat > "$tmp/oldgo/go" <<EOF
#!/bin/sh
if [ "\${GO111MODULE:-}" = "off" ]; then
	case "\$*" in
		*ReleaseTags*) echo '[go1.1 go1.24 go1.25]'; exit 0 ;;
	esac
fi
exec "$(command -v go)" "\$@"
EOF
chmod +x "$tmp/oldgo/go"
run env PATH="$tmp/oldgo:$PATH" "$bin" check -out "$tmp/j2-oldgo.json" "$bad"
expect_exit "scoped check with older GO111MODULE=off go exits 1 on violation" 1
expect_no_grep "every ci worker still ran under older GO111MODULE=off go" "did not run"

echo "== journey 3: scope inferred from git, in a throwaway repository =="
run "$bin" check --root "$repo" --point pre-commit -out "$tmp/j3.json"
expect_exit "committed, unchanged tree exits 0" 0
expect_grep "nothing to check is said, with the base" "no governed Go change since $base_sha; nothing to check"

echo "notes" > "$repo/NOTES.md"
run "$bin" check --root "$repo" --point pre-commit -out "$tmp/j3.json"
expect_exit "a non-Go change exits 0" 0
expect_grep "a non-Go change is not governed" "nothing to check"

mkdir -p "$repo/pkg/bad"
cp "$bad"/*.go "$repo/pkg/bad/"
run "$bin" check --root "$repo" --point pre-commit -out "$tmp/j3.json"
expect_exit "an uncommitted violating package holds at pre-commit" 1
expect_grep "scope is the one changed package" "scope=1 package(s) changed since $base_sha"
expect_grep "the inferred scope finds the violation" "go.errors.check-returned-errors *block *hold *violations"

# Status reads the artifact a check left at the conventional path. Here
# that path is inside the throwaway repository.
(cd "$repo" && "$bin" check --point hook >/dev/null 2>&1)
run sh -c 'cd "$1" && "$2"' sh "$repo" "$bin"
expect_exit "status after a check exits 0" 0
expect_grep "status preserves the recorded verdict but marks its dirty tree unconfirmed" \
	"last check: recorded-only; current verdict unconfirmed (current working tree has uncommitted changes; recorded run used uncommitted changes"

tgit checkout -q -b change && tgit add -A && tgit commit -q -m change || exit 2
run sh -c 'cd "$1" && "$2"' sh "$repo" "$bin"
expect_grep "status marks the artifact stale once HEAD moves" "last check: STALE, no current verdict"
expect_no_grep "a stale artifact shows no verdict" "last check: hold"

run "$bin" check --root "$repo" --point hook --strict -out "$tmp/j3.json"
expect_exit "after the commit the hook point has nothing to check" 0
expect_grep "hook measures against HEAD" "nothing to check"

run "$bin" check --root "$repo" -out "$tmp/j3.json"
expect_exit "a clean ci checkout still holds the branch's change" 1
expect_grep "ci measures against the merge base with main" "scope=1 package(s) changed since $base_sha"
expect_grep "ci finds the committed violation" "go.errors.check-returned-errors *block *hold *violations"

run "$bin" check --root "$repo" --point ci
expect_exit "a clean same-HEAD check records the ci hold" 1
change_sha="$(tgit rev-parse --short=12 HEAD)"
run sh -c 'cd "$1" && "$2"' sh "$repo" "$bin"
expect_grep "clean same-HEAD status shows the recorded verdict" \
	"last check: hold (point=ci head=$change_sha clean tree)"
echo "later edit" >> "$repo/NOTES.md"
run sh -c 'cd "$1" && "$2"' sh "$repo" "$bin"
expect_grep "a later dirty edit makes the same-HEAD verdict unconfirmed" \
	"last check: recorded-only; current verdict unconfirmed (current working tree has uncommitted changes"
expect_grep "recorded truss result remains available" "recorded hold"

run "$bin" check --root "$repo" --point hook --strict --base main -out "$tmp/j3.json"
expect_exit "an explicit --base widens the hook's view" 1
expect_grep "--base is the diff base" "changed since $base_sha"

run "$bin" check --root "$repo" --point hook --base no-such-ref -out "$tmp/j3.json"
expect_exit "an unresolvable --base cannot decide" 2
expect_grep "the bad base is named" "no-such-ref"

echo "# journey edit" >> "$repo/.golangci.yml"
run "$bin" check --root "$repo" --point hook --strict -out "$tmp/j3.json"
expect_exit "a lint config change is checked and holds" 1
expect_grep "a governing-file change widens scope to the whole module" "scope=whole module"
tgit checkout -q -- .golangci.yml

echo "== journey 4: hook contract is advisory, on a real finding =="
run env OVERTRUSS_POINT=hook "$bin" check -out "$tmp/j4.json" "$bad"
expect_exit "hook point exits 0 on a finding" 0
expect_grep "the finding is still reported as a hold" "go.errors.check-returned-errors *block *hold"
expect_grep "advisory surfaced" "advisory at hook"
run env OVERTRUSS_POINT=hook "$bin" check --strict -out "$tmp/j4.json" "$bad"
expect_exit "--strict makes the hook point enforce" 1

echo "== journey 5: gate fails closed when it cannot run =="
mkdir "$tmp/gitonly" "$tmp/nothing"
ln -s "$(command -v git)" "$tmp/gitonly/git"
run env PATH="$tmp/gitonly" "$bin" check -out "$tmp/j5.json" "$good"
expect_exit "missing lint and go tools hold a clean fixture" 1
expect_grep "not_run fails closed" "check did not run"
expect_grep "not_run surfaces loader cause" "→ cause: worker failed: go list:"
expect_no_grep "not_run omits code deletion fix" "Delete unreachable product code"
run env PATH="$tmp/nothing" "$bin" check --root "$repo" -out "$tmp/j5.json"
expect_exit "no paths and no git cannot decide" 2
expect_no_grep "no git is never 'nothing to check'" "nothing to check"
run env PATH="$tmp/nothing" "$bin" check -out "$tmp/j5.json" "$good"
expect_exit "explicit path and no git cannot decide" 2
expect_grep "the missing git is named" "git rev-parse HEAD: .*not found"

echo "== journey 6: the gate cannot decide, and says so (exit 2) =="
run "$bin" check -out "$tmp/j6.json" cmd/overtruss/no-such-package
expect_exit "a scope path that does not exist" 2
expect_grep "the missing path is named" 'scope path "cmd/overtruss/no-such-package" does not exist'
run "$bin" check --point nightly -out "$tmp/j6.json" "$good"
expect_exit "a point where no truss is live" 2
expect_grep "nothing live is an error, not a pass" "no truss is live"
run "$bin" check --point lunchtime -out "$tmp/j6.json" "$good"
expect_exit "an unknown --point" 2
expect_grep "the unknown point is named" 'unknown point "lunchtime"'
run env OVERTRUSS_POINT=lunchtime "$bin" check -out "$tmp/j6.json" "$good"
expect_exit "an unknown \$OVERTRUSS_POINT" 2
run "$bin" check -out "$tmp/j6.json" "$good" --strict
expect_exit "a flag after a path is a path that does not exist" 2
expect_grep "the misplaced flag is named" 'scope path "--strict" does not exist'
run "$bin" check --no-such-flag "$good"
expect_exit "an unknown flag" 2
run "$bin" frobnicate
expect_exit "an unknown command" 2
if [ -e "$tmp/j6.json" ]; then fail "an undecided check writes no artifact"; else ok "an undecided check writes no artifact"; fi

echo "== journey 7: audit artifact → ordered remediation plan =="
planrepo="$tmp/planrepo"
mkdir -p "$planrepo/truss/baselines" "$planrepo/pkg"
cat > "$planrepo/truss/registry.yml" <<'EOF'
schema: truss-registry/v1
trusses:
  - code: go.jny.case-001
    family: jny
    title: Recorded panic debt
    rule: Panic sites are recorded debt.
    fix: Remove a panic site.
    mode: ratchet
    points: [ci]
    control:
      tool: scan
      check: panics
    baseline: truss/baselines/go.jny.case-001.txt
    promote_when: the baseline is empty.
  - code: go.jny.case-002
    family: jny
    title: Clean goroutine truss
    rule: New goroutine statements are not allowed.
    fix: Remove the goroutine statement.
    mode: observe
    points: [ci]
    control:
      tool: scan
      check: go-statements
    promote_when: the audit is clean.
  - code: go.jny.case-003
    family: jny
    title: Process exit debt
    rule: Production code does not exit the process.
    fix: Return an error to the caller.
    mode: observe
    points: [ci]
    control:
      tool: scan
      check: process-exits
    promote_when: the debt is frozen before burn.
EOF
cat > "$planrepo/go.mod" <<'EOF'
module example.test/planjourney

go 1.24
EOF
cat > "$planrepo/pkg/sample.go" <<'EOF'
package sample

import "os"

func recordedPanic() { panic("recorded") }
func processExit() { os.Exit(1) }
EOF
printf '1 pkg/sample.go\n' > "$planrepo/truss/baselines/go.jny.case-001.txt"
run "$bin" audit --root "$planrepo" --out "$tmp/audit.json"
expect_exit "the minimal registry produces a complete audit artifact" 0
run "$bin" plan --registry "$planrepo/truss/registry.yml" -out "$tmp/plan.json" "$tmp/audit.json"
expect_exit "plan from an explicit audit artifact" 0
expect_grep "an observe truss with no debt is promoted" "promote-go.jny.case-002 *promote"
expect_grep "an observe truss with debt is frozen" "freeze-go.jny.case-003 *freeze *debt=1"
expect_grep "burn depends on its freeze" "burn-go.jny.case-003 *burn .*after=\[freeze-go.jny.case-003\]"
expect_grep "a ratchet burns without a freeze" "burn-go.jny.case-001 *burn *debt=1"
expect_order "promote precedes freeze" "promote-go.jny.case-002" "freeze-go.jny.case-003"
expect_order "freeze precedes burn" "freeze-go.jny.case-003 *freeze" "burn-go.jny.case-003 *burn"
if grep -q '"key": "freeze-go.jny.case-003"' "$tmp/plan.json" 2>/dev/null; then
	ok "plan JSON written to the -out path"
else
	fail "plan JSON written to the -out path"
fi

# Burn the final site and freeze the empty allowance. The plan describes
# this audit snapshot even if the baseline later changes on disk.
printf 'package sample\n' > "$planrepo/pkg/sample.go"
: > "$planrepo/truss/baselines/go.jny.case-001.txt"
run "$bin" audit --root "$planrepo" --out "$tmp/clean-ratchet.json"
expect_exit "audit records a clean ratchet" 0
printf '1 pkg/sample.go\n' > "$planrepo/truss/baselines/go.jny.case-001.txt"
run "$bin" plan --registry "$planrepo/truss/registry.yml" -out "$tmp/clean-ratchet-plan.json" "$tmp/clean-ratchet.json"
expect_exit "the recorded empty baseline plans after the file changes" 0
expect_grep "the plan identifies the clean ratchet and owner criterion" "go.jny.case-001 was clean with an empty baseline at audit time.*the baseline is empty"

sed 's/"kind": "audit"/"kind": "enforce"/' "$tmp/audit.json" > "$tmp/enforce.json"
run "$bin" plan --registry "$planrepo/truss/registry.yml" "$tmp/enforce.json"
expect_exit "an enforce artifact does not plan" 2
expect_grep "plan says it needs an audit" "plan needs an audit result"

sed 's/go.jny.case-002/go.gone.case-001/' "$tmp/audit.json" > "$tmp/partial.json"
run "$bin" plan --registry "$planrepo/truss/registry.yml" -out "$tmp/partial-plan.json" "$tmp/partial.json"
expect_exit "an incomplete plan is not clean" 1
expect_grep "the unplanned outcome is named" "unregistered truss go.gone.case-001"

run "$bin" plan "$tmp/audit.json" "$tmp/enforce.json"
expect_exit "plan takes at most one artifact" 2
run sh -c 'cd "$1" && "$2" plan' sh "$repo" "$bin"
expect_exit "plan with no audit artifact cannot plan" 2
expect_grep "plan says how to produce an audit" "overtruss audit"
expect_no_grep "plan never falls back to the check artifact" "groups)"

echo "== journey 8: a directory with no registry of its own =="
# Not a git repository and no truss/registry.yml: the registry built into
# the binary applies, the working directory is the root, and nothing is
# written there.
foreign="$tmp/foreign"
mkdir -p "$foreign/lib" "$foreign/cmd/tool"
printf 'module example.test/foreign\n\ngo %s\n' "$(go env GOVERSION | sed 's/^go//')" > "$foreign/go.mod"
cat > "$foreign/lib/lib.go" <<'GO'
// Package lib is the audited code.
package lib

import "os"

// Mode reads the environment below func main and panics on a bad value.
func Mode() string {
	mode := os.Getenv("APP_MODE")
	if mode == "bad" {
		panic("bad mode")
	}
	return mode
}
GO
cat > "$foreign/cmd/tool/main.go" <<'GO'
// Command tool prints the mode.
package main

import (
	"fmt"

	"example.test/foreign/lib"
)

func main() { fmt.Println(lib.Mode()) }
GO
foreign_before="$(cd "$foreign" && find . | sort)"
run sh -c 'cd "$1" && "$2"' sh "$foreign" "$bin"
expect_exit "status in a directory with no registry exits 0" 0
expect_grep "status names the built-in registry" "trusses in built-in default"
expect_grep "status says what applies here" "has no truss/registry.yml"

run sh -c 'cd "$1" && "$2" audit' sh "$foreign" "$bin"
expect_exit "an audit of the working directory exits 0" 0
expect_grep "the report names what was audited" "truss audit: .*foreign"
expect_grep "the report names the registry" "registry  built-in default"
expect_grep "a scan truss counts in a repository that never adopted it" "^ *1  *go.errors.no-panic-control-flow  *block"
expect_grep "a typed truss counts there too" "^ *1  *go.configuration.read-at-entrypoints  *observe"
expect_grep "the finding names its site" "lib/lib.go:8 os.Getenv reads the environment"
expect_grep "trusses bound to the owning repository are listed, not dropped" "NOT AVAILABLE HERE"
expect_grep "a missing commit is said, not fatal" "no git commit to bind the audit to"
expect_no_grep "no truss silently failed to run" "NOT RUN"
if [ "$(cd "$foreign" && find . | sort)" = "$foreign_before" ]; then
	ok "the audit wrote nothing into the audited directory"
else
	fail "the audit wrote nothing into the audited directory"
fi

run sh -c 'cd "$1" && "$2" audit --json 2>/dev/null' sh "$foreign" "$bin"
expect_grep "--json prints the artifact" '"schema": "truss-result/v1"'
expect_no_grep "--json prints no report" "truss audit:"

run sh -c 'cd "$1" && "$2" findings go.configuration.read-at-entrypoints' sh "$foreign" "$bin"
expect_exit "findings lists one truss's findings" 0
expect_grep "each finding is a line with its site" "^lib/lib.go:8 os.Getenv reads the environment"
canonical_findings="$out"
for legacy in TR-GO-DET-002 TR-DET-002; do
    run sh -c 'cd "$1" && "$2" findings "$3"' sh "$foreign" "$bin" "$legacy"
    expect_exit "legacy $legacy resolves" 0
    if [ "$out" = "$canonical_findings" ]; then ok "$legacy prints canonical findings"; else fail "$legacy changed the findings"; fi
done
expect_grep "findings states the rule" "rule:    Environment"
expect_grep "findings says how to fix it" "fix:     Read the environment in func main"
expect_grep "findings says what the gate does" "gate:    Nothing fails yet"
expect_grep "findings points at the worked example" "section #go.configuration.read-at-entrypoints"
run sh -c 'cd "$1" && "$2" findings go.errors.no-panic-control-flow' sh "$foreign" "$bin"
expect_grep "a scan finding has a line too" "^lib/lib.go:10 panic"
run sh -c 'cd "$1" && "$2" manual' sh "$foreign" "$bin"
expect_exit "the manual is carried by the binary" 0
expect_grep "the manual has the truss's section" '<section id="go.configuration.read-at-entrypoints">'
run sh -c 'cd "$1" && "$2" findings go.configuration.read-at-entrypoints cmd' sh "$foreign" "$bin"
expect_no_grep "a path keeps only the findings under it" "lib/lib.go"
run sh -c 'cd "$1" && "$2" findings go.none.case-001' sh "$foreign" "$bin"
expect_exit "an unknown truss cannot be listed" 2

run sh -c 'cd "$1" && "$2" check' sh "$foreign" "$bin"
expect_exit "a gate needs controls the repository owns" 2
expect_grep "check says why and what does run" "only .overtruss audit. runs against the built-in registry"

echo "== journey 9a: coverage is read from the profile a test run wrote =="
run sh -c 'cd "$1" && "$2" findings go.testing.package-coverage-target' sh "$foreign" "$bin"
expect_exit "no profile cannot be listed" 2
expect_grep "the missing profile names the command that writes one" "go test -coverprofile=.overtruss/cover.out"
run sh -c 'cd "$1" && "$2" audit' sh "$foreign" "$bin"
expect_exit "an audit without a profile still completes" 0
expect_grep "the audit says why coverage is left out" "it needs a coverage profile"
cat > "$foreign/lib/lib_test.go" <<'GO'
package lib

import "testing"

func TestMode(t *testing.T) {
	t.Setenv("APP_MODE", "ok")
	if Mode() != "ok" {
		t.Fatal("Mode")
	}
}
GO
(cd "$foreign" && go test -coverprofile="$tmp/cover.out" ./... >/dev/null 2>&1)
run sh -c 'cd "$1" && "$2" findings --coverage "$3" go.testing.package-coverage-target' sh "$foreign" "$bin" "$tmp/cover.out"
expect_exit "a profile is read" 0
expect_grep "an untested command is below the target" "cmd/tool: 0% of 1 statements covered, target 70%"
expect_no_grep "a package at the target is not listed" "^lib:"
run sh -c 'cd "$1" && "$2" audit --coverage "$3"' sh "$foreign" "$bin" "$tmp/cover.out"
expect_grep "with a profile the audit counts coverage" "go.testing.package-coverage-target *observe"
rm "$foreign/lib/lib_test.go"

echo "== journey 9: a change is checked with the packages that import it =="
mkdir -p "$repo/pkg/lib" "$repo/pkg/user"
cat > "$repo/pkg/lib/lib.go" <<'GO'
// Package lib is imported by pkg/user.
package lib

// Name returns a name.
func Name() string { return "lib" }
GO
cat > "$repo/pkg/user/user.go" <<'GO'
// Package user calls pkg/lib.
package user

import "example.test/journey/pkg/lib"

// Greeting uses the name.
func Greeting() string { return "hello " + lib.Name() }
GO
# The dependency graph reads tracked and staged source.
tgit add pkg/lib/lib.go pkg/user/user.go || exit 2
run "$bin" check --root "$repo" --point hook --strict -out "$tmp/j9.json" ./pkg/lib
expect_grep "the scope says it grew" "1 path(s) given, plus 1 package(s) that import them"
expect_grep "an intact caller compiles" "go.correctness.compiles *block *pass"

sed -i.bak 's/func Name()/func Renamed()/' "$repo/pkg/lib/lib.go" && rm "$repo/pkg/lib/lib.go.bak"
run "$bin" check --root "$repo" --point hook --strict -out "$tmp/j9.json" ./pkg/lib
expect_exit "a caller broken by the change holds" 1
expect_grep "the break is found in the importer" "go.correctness.compiles *block *hold"
run "$bin" check --root "$repo" --point hook --strict --dependents=false -out "$tmp/j9.json" ./pkg/lib
expect_grep "without dependents the changed package alone compiles" "go.correctness.compiles *block *pass"

sed -i.bak 's/func Renamed()/func Name()/' "$repo/pkg/lib/lib.go" && rm "$repo/pkg/lib/lib.go.bak"
tgit add pkg/lib/lib.go pkg/user/user.go && tgit commit -q -m "add imported package" || exit 2
tgit rm -q pkg/lib/lib.go || exit 2
run "$bin" check --root "$repo" --point hook --strict -out "$tmp/j9-deleted.json"
expect_exit "removing an imported package holds" 1
expect_grep "a removed package widens the inferred scope" "scope=whole module"
expect_grep "the surviving importer fails its compile check" "go.correctness.compiles *block *hold"

echo "== journey 9b: map runs are kept and compared, for a bundle of any language =="
rustbundle="$PWD/truss/schema/testdata/map-v1.rust.json"
mine="$tmp/map-mine"
theirs="$tmp/map-theirs"
mkdir -p "$mine" "$theirs" || exit 2
run "$bin" map --root "$theirs" --bundle "$rustbundle"
expect_exit "a bundle another language's CLI wrote maps with no Go module" 0
expect_grep "the run is kept with its profile" "run kept in .*/map-theirs/.overtruss/maps/unversioned"
run "$bin" map --root "$mine" --bundle "$rustbundle" --compare "$theirs"
expect_grep "another repository's latest run is laid over this one" "compared with shop (rust)"
run "$bin" map --root "$mine" --bundle "$rustbundle" --family architecture
expect_grep "a family-limited run is kept apart" "maps/unversioned-architecture"
run "$bin" map --root "$mine" --bundle "$rustbundle" --family naming
expect_exit "an unknown family is refused" 2
expect_grep "the refusal names the families" "families are"

echo "== journey 9c: polyglot producer gating and discovery =="
poly="$tmp/polyglot"
fakebin="$tmp/fakebin"
mkdir -p "$poly/truss" "$fakebin" || exit 2
cat >"$fakebin/overtruss-node" <<'SH'
#!/bin/sh
if [ "$1" = "audit" ]; then
  printf '{"schema":"truss-result/v1","kind":"audit","point":"nightly","scope":{"whole":true},"producer":{"tool":"overtruss-node","version":"v0.2.0"},"outcomes":[{"truss_code":"javascript.errors.empty-catch","status":"violation","existing_count":1,"sites":[{"label":"src","count":1,"files":["src/a.ts"]}]}]}\n'
  exit 0
fi
if [ "$1" = "check" ]; then
  printf 'javascript.errors.empty-catch src/a.ts:1: catch block is empty\n'
  exit 1
fi
exit 2
SH
chmod +x "$fakebin/overtruss-node" || exit 2
cat >"$poly/go.mod" <<'MOD'
module example.test/poly

go 1.27.0
MOD
cat >"$poly/main.go" <<'GO'
package main

func main() {}
GO
cat >"$poly/package.json" <<'JSON'
{"name": "poly"}
JSON
cat >"$poly/truss/registry.yml" <<'YAML'
schema: truss-registry/v1
trusses:
  - code: javascript.errors.empty-catch
    family: errors
    title: Caught errors are handled
    rule: Catch blocks hold at least one statement.
    fix: Handle or rethrow the error.
    mode: block
    points: [ci]
    waiver_role: review
    control:
      tool: producer
      check: overtruss-node
YAML
git -C "$poly" init -q && git -C "$poly" config user.email test@example.com && git -C "$poly" config user.name test || exit 2
git -C "$poly" add . && git -C "$poly" commit -q -m "init polyglot" || exit 2
out="$(PATH="$fakebin:$PATH" "$bin" check --root "$poly" --point ci --strict --out "$tmp/poly-result.json" . 2>&1)"
rc=$?
[ "$rc" -eq 1 ] && ok "producer block truss holds on violation (exit 1)" || fail "producer block truss holds on violation (got $rc)"
expect_grep "producer verdict cites javascript truss" "javascript.errors.empty-catch *block *hold"
out="$(PATH="$fakebin:$PATH" "$bin" audit --polyglot --root "$poly" 2>&1)"
rc=$?
[ "$rc" -eq 0 ] && ok "polyglot audit discovers go and node inputs (exit 0)" || fail "polyglot audit discovers go and node inputs (got $rc)"
expect_grep "polyglot audit combines both producers" "OverTruss audit report · 2 inputs"

echo "== journey 9d: init and architecture init seed a Cargo workspace =="
cargows="$tmp/cargows"
mkdir -p "$cargows/crates/shop-core/src" || exit 2
cat >"$cargows/Cargo.toml" <<'TOML'
[workspace]
members = ["crates/*"]
resolver = "3"
TOML
cat >"$cargows/crates/shop-core/Cargo.toml" <<'TOML'
[package]
name = "shop-core"
version = "0.1.0"
TOML
cat >"$cargows/crates/shop-core/src/lib.rs" <<'RS'
pub fn total() -> u32 { 0 }
RS
run "$bin" init --root "$cargows"
expect_exit "init seeds a Cargo workspace" 0
expect_grep "init names overtruss-rust next step" "overtruss-rust"
run "$bin" architecture init --root "$cargows"
expect_exit "architecture init seeds Cargo.toml layers" 0
expect_grep "architecture init reports Cargo.toml layer seed" "seeded \[\[workspace.metadata.overtruss.architecture.layers\]\] in Cargo.toml"
if grep -q 'units = \["shop_core"\]' "$cargows/Cargo.toml"; then ok "Cargo.toml lists normalized workspace unit"; else fail "Cargo.toml lists normalized workspace unit"; fi

echo "== journey 9e: init and polyglot audit on a Python project =="
pyproj="$tmp/pyproj"
mkdir -p "$pyproj/src" || exit 2
cat >"$fakebin/overtruss-python" <<'SH'
#!/bin/sh
if [ "$1" = "audit" ]; then
  printf '{"schema":"truss-result/v1","kind":"audit","point":"nightly","scope":{"whole":true},"producer":{"tool":"overtruss-python","version":"v0.2.2"},"outcomes":[{"truss_code":"python.errors.empty-catch","status":"pass"}]}\n'
  exit 0
fi
if [ "$1" = "check" ]; then
  exit 0
fi
exit 2
SH
chmod +x "$fakebin/overtruss-python" || exit 2
cat >"$pyproj/pyproject.toml" <<'TOML'
[project]
name = "demo-py"
version = "0.1.0"
TOML
cat >"$pyproj/src/app.py" <<'PY'
def run() -> int:
    return 1
PY
run "$bin" init --root "$pyproj"
expect_exit "init seeds a Python project" 0
expect_grep "init names overtruss-python next step" "overtruss-python"
out="$(PATH="$fakebin:$PATH" "$bin" audit --polyglot --root "$pyproj" 2>&1)"
rc=$?
[ "$rc" -eq 0 ] && ok "polyglot audit discovers python input (exit 0)" || fail "polyglot audit discovers python input (got $rc)"
expect_grep "polyglot audit prints python producer report" "OverTruss audit report · 1 input"

echo "== journey 10: the script left the source tree alone =="
out="$(snapshot)"
if [ "$out" = "$before" ]; then
	ok "git status and .overtruss artifacts are unchanged"
else
	out="$(printf 'before:\n%s\nafter:\n%s' "$before" "$out")"
	fail "git status and .overtruss artifacts are unchanged"
fi

echo
echo "overtruss journeys: $pass passed, $failed failed"
[ "$failed" -eq 0 ]
