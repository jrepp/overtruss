# Working with trusses

A truss names a structural claim about a codebase. Its control can read a lint finding, traverse the package graph, analyze typed code, inspect coverage evidence, or evaluate a review verdict. For example, go.architecture.declared-import-edges records every internal package import edge. A new edge changes a dependency boundary even if both packages pass lint. go.reachability.unreachable-code uses call-graph reachability to identify functions with no path from the selected roots.

## Using the CLI

Run `overtruss` in a Go repository to see its registry status. Run `overtruss init` to generate a project-owned registry from the built-in catalog. Mechanical checks start in observe mode, review checks stay review checks, OverTruss-specific path scopes and baselines are omitted, and existing policy is never overwritten. Run `overtruss audit --root DIR` for a whole-module inventory or `overtruss findings go.architecture.declared-import-edges` from the module root for individual dependency edges. An audit without a project registry can use the embedded catalog. The report identifies controls that need repository-specific evidence or configuration. The current Go analysis operates on one module at a time.

`overtruss map` runs `go test -coverprofile` for the whole module when the default profile is missing. It uses a temporary profile only if the tests succeed, identifies generated coverage in the report and audit JSON, and removes the temporary file afterward. Run with `--generate-coverage=false` to skip test execution, or pass `--coverage FILE` to use an existing profile. Failed tests leave coverage unmeasured and appear in the report. An existing profile is never replaced.

When a project input is missing, the map can show an uncurated preview of observed import edges or suppressions, or a whole-module scan in place of the built-in registry's repository-specific scan scope. These observations are not approved allowances, findings against a layer policy, or audit outcomes. Configure project policy and rerun the audit to obtain curated evidence. In particular, observed import edges cannot establish intended architectural layers; `go.architecture.layered-imports` requires its named depguard rule.

For import edges and suppression waivers, an audit compares the observed keys and counts with the repository’s allowlist. The JSON field `recorded_count` counts allowed occurrences. Additional occurrences appear as findings. Whole-module audits also report stale allowlist rows. An unreadable allowlist leaves that check unmeasured. Ordinary debt ratchets report all measured debt in the audit, including debt within their baselines.

To adopt enforcement, run `overtruss init`, select the trusses for that repository, and configure named golangci-lint rules in your project’s lint configuration. For example, `go.architecture.layered-imports` requires the `layered-imports` list under `linters.settings.depguard.rules`. Until that list exists, the audit marks the truss as not run, the plan omits its promotion, and strict enforcement holds if the truss is active. Use block mode for zero tolerance. When adopting a rule with existing debt, run `overtruss baseline CODE` to measure the initial allowance and configure its baseline path. The older `overtruss freeze CODE` name remains an alias. Saved plan artifacts retain the `freeze-CODE` phase key for compatibility; the action records a baseline. A configured baseline must exist and parse. Commit reviewed allowances with the registry. Flags such as `--grow-reason` may come before or after the truss codes; `--` ends the flags.

### Sharing policies across languages

From an OverTruss checkout, `just capabilities` prints the matrix of declared implementations. A dash
marks a missing binding, and `n/a` marks a language outside the rule's scope.
Run `just capabilities --missing` for the gaps grouped by language. Add
`--language java` to focus on Java or `--json` to export the gap report.
The report counts controls in the shared catalog. Individual language catalogs
also contain checks that have yet to be proposed as shared controls.
Use `just capabilities --json` to get the
versioned catalog, including each native rule code, scope and portable settings.
Language-specific checks can ship independently. [Shared policies](../../truss/shared-policies.yml)
and [format schema](../../truss/schema/shared-policies-v1.schema.json).

Use `just capabilities --yaml` for the exact shipped source. Edit the
YAML catalog, then run `just format-catalog` (install its dependencies
with `npm --prefix site ci` on a fresh checkout). Languages, rule IDs, option
names and language bindings sort lexically. Each entry uses a fixed field
order, with one setting or binding per block. CI checks the committed format.

Start with the code reviewers care about. For example, Go's
`owned-goroutines` and Rust's `owned-tasks` both ask who owns spawned work.
The base control, `concurrency.owned-tasks`, states that once in `usage`.
Its Go binding describes bare goroutines and its Rust binding describes
discarded task handles. Each engine keeps its own fixtures and enforcement.

#### Maintainer commands

Run `just maintainer` for checkout-only tools written in Go. Run
`just maintainer docs` to read this guide in the terminal. These commands use
the shared YAML catalog as their database of control IDs and native bindings.

| Task | Command |
| --- | --- |
| Audit bindings and acceptance links | `just maintainer audit` |
| Export links, fixture paths and broken evidence | `just maintainer audit --json` |
| Focus the audit on one language | `just maintainer audit --language rust` |
| Start a Rust acceptance pair for a missing control | `just maintainer init-test --language rust --kind program determinism.injected-clock` |
| Replay a shared control in every bound language | `just maintainer test concurrency.owned-tasks` |
| Replay that control in Rust only | `just maintainer test --language rust concurrency.owned-tasks` |
| Replay every registered shared binding | `just maintainer test` |
| Verify the maintainer tooling | `just maintainer-test` |

Put options before the policy ID. The audit labels each language/control pair
as `linked`, `missing`, `n/a` or `broken`. A linked entry has exactly one native
acceptance case and existing positive and negative inputs, or a supported
fixture generator. This is a structural audit: use `test` to establish whether
the checker passes its evidence. Missing bindings are expected development
work; broken links make the audit fail. The JSON includes the native code,
acceptance index and fixture paths so maintainers can follow the evidence.

The test command resolves codes from the bindings rather than assuming every
language uses the shared ID as its native name. It runs each selected native
acceptance pair and its named regressions through `just regression`, continues
after a failure, and fails if any replay fails. Selecting no bindings is an
error. Run `just capabilities --missing` alongside it to see unimplemented
controls; replaying implemented controls does not close those gaps.

#### Building acceptance evidence

Start from a shared control's `usage`, portable `config`, and existing native
examples. Describe the native scope: what code is measured, what one finding
counts, and which cases are excluded. Choose the acceptance kind that runs the
production worker, then initialize a pair with `just maintainer init-test`.
Use `--code` when the native name differs from `LANGUAGE.POLICY`.

| Language | Acceptance index | Fixture root | Kinds |
| --- | --- | --- | --- |
| Go | [go/acceptance.yml](../../go/acceptance.yml) | `go/testdata/acceptance/CODE/` | `lint`, `scan`, `typed`, `coverage`, `review` |
| Rust | [rust/acceptance.yml](../../rust/acceptance.yml) | `rust/tests/fixtures/CODE/` | `manifest`, `program` |
| Java | [java/acceptance.yml](../../java/acceptance.yml) | `java/tests/fixtures/CODE/` | `syntax`, `typed` |
| Kotlin | [kotlin/acceptance.yml](../../kotlin/acceptance.yml) | `kotlin/tests/fixtures/CODE/` | `syntax`, `typed` |
| JavaScript / TypeScript | [rust/node/acceptance.yml](../../rust/node/acceptance.yml) | `rust/node/tests/fixtures/CODE/` | `ratchet`, `structural` |
| Python | [rust/python/acceptance.yml](../../rust/python/acceptance.yml) | `rust/python/tests/fixtures/CODE/` | `ratchet`, `structural` |
| CSS / HTML | [rust/web/acceptance.yml](../../rust/web/acceptance.yml) | `rust/web/tests/fixtures/CODE/` | `ratchet`, `structural` |

The initializer creates starter inputs and `acceptance.draft.yml` under the
native fixture root. The draft records `shared_policy`, `language`, the proposed
binding and the native acceptance case. It refuses existing fixture paths,
existing bindings, reused native codes and controls outside the language's scope.
It leaves the acceptance index and shared catalog unchanged while the pair is
unfinished. Both starter inputs need editing; an empty diagnostics file is not
an expected failing result.

1. Write the smallest violation and its closest clean counterpart. Assert the
   exact negative measurement and zero positive findings. Rust and JVM cases
   record exact negative CLI lines in `bad/findings.txt`. Go uses the worker's
   acceptance assertions; review and coverage checks need verdicts and profiles
   rather than source directories.
2. Cover the native scope and exclusions. For portable thresholds, test exactly
   at and one unit above the default and an override, plus invalid settings.
   Pair a false-positive regression with a nearby real violation. Keep named
   counterexamples under `regressions/NAME/` as described below.
3. Implement and register the native checker, then copy the draft's `case` into
   the language's acceptance index. Run `just regression CODE` and verify both
   inputs through the production worker. For Go, also run `just truss-manual`
   and `just truss-acceptance`; for Rust, run `just rust-test`; for Python, run
   `just python-acceptance` and `just python-check`; for Web, run
   `just web-acceptance`; for Java or Kotlin, run `just jvm-acceptance`.
4. Replace the draft scope with the actual measurement contract. Copy its
   `binding` to `rules.SHARED_ID.implementations.LANGUAGE` in
   [the shared catalog](../../truss/shared-policies.yml). The binding's `code`
   must equal the acceptance case's `truss`. For example,
   `concurrency.owned-tasks` joins to `go.concurrency.owned-goroutines` in
   `go/acceptance.yml` and `rust.concurrency.owned-tasks` in
   `rust/acceptance.yml`. Keep purpose and portable defaults on the shared
   control; keep native details in its scope, checker and fixtures.
5. Remove `acceptance.draft.yml` after registration. Run `just format-catalog`,
   `just maintainer audit`, and `just maintainer test SHARED_ID`. Add or extend
   the shared workload when the claim has portable settings or boundary
   behavior, then run `just shared-conformance` and `just ci`.

The link is the native truss code, as specified by
[ADR-001](../../docs-cms/adr/adr-001-truss-identity.md). The shared catalog
references the acceptance index instead of duplicating fixture paths. CI runs
the structural audit and verifies catalog bindings against native indexes;
native acceptance lanes execute the evidence. Shared conformance workloads
exercise the portable contract across languages and complement those native
cases. A catalog entry alone does not prove behavior.

To add another implementation, add its acceptance case and one
`implementations.<language>` entry with the native `code` and a `scope`
describing what the engine measures. CI verifies that the code exists in
the language's acceptance index. To introduce a new shared claim, give it a
`family.rule` ID and put portable options in `config`. Omit `applies_to`
for portable claims. List languages only for a real applicability constraint,
such as the JDK import rule. Missing bindings are derived automatically.

The catalog supplies portable option names, ranges and defaults. Maven copies
it into the JVM runtime resources. After changing a shared Go option, run
`python3 scripts/shared_defaults.py --write` to refresh the constants used by
the analyzer. The conformance lane checks the generated file for drift. Projects
can override `file_lines` in the Go rule's `control.limits` or the Java
frontend's `overtruss-java.properties`. Go also supports path-specific
overrides. An empty `config` object means that the policy declares no portable
options. Layer descriptions, for example, still use native configuration.

Run `just shared-conformance` to replay the bounded workloads, or append one
measured policy ID such as `architecture.file-size-limit`. Each timed
invocation launches a built CLI, runs an audit and returns JSON. The file-size
workload tests files at and one line over both the default and an override.
The import workload compares safe and restricted imports. Each checks the
affected files and counts. The budget is an absolute timeout per invocation,
including process startup and project loading. Build and fixture setup time
are outside the budget. An omitted `performance` entry means timing coverage
has yet to be declared for that policy.

### Project thresholds

Each rule’s **Default configuration** in the [manual](https://jrepp.github.io/overtruss/manual.html) shows the settings generated by `overtruss init`. Set project thresholds under that rule’s `control.limits` in `truss/registry.yml`. Omitted thresholds use the checker’s defaults. Set golangci-lint complexity budgets in the project’s lint configuration.

For example, in `go.architecture.file-size-limit`:

```yaml
control:
  tool: go-analysis
  check: large-file
  limits:
    file_lines: 1000
    paths:
      - path: internal/generated/
        file_lines: 2000
```

Path entries use repository-relative paths. For a package check, `internal/demo/` covers that package and its descendants. For a file check, it covers files anywhere under that directory. Use `./` for the module root and its descendants. Each threshold takes its value from the most specific matching entry that sets it. An exact path takes precedence over a directory prefix naming the same package. Duplicate paths are rejected. A threshold override changes the measurement boundary. A baseline records existing findings and remains a separate, shrink-only allowance.

Use `overtruss check -point ci` to gate a change and `overtruss plan` to group remediation from a saved audit. Observe measures debt, ratchet compares measurements against a recorded baseline, block requires a clean result, and review evaluates recorded verdicts at the selected revision. Use `overtruss manual --out manual.html` for the built-in truss catalog with executable examples.

## Adding a truss

1. Add a stable code, rule, control, mode and evidence points to truss/registry.yml. Use language.family.rule-name. Keep the family and rule name when another language implements the same structural claim. Give that implementation its own language segment, controls and acceptance evidence.
2. For the Go catalog, bind the Go implementation and add its case to go/acceptance.yml. Put positive and negative evidence under go/testdata/acceptance, or use the in-tree fixture generator for the package-size threshold. Review checks take verdicts and coverage checks take profiles.
3. Run `just truss-manual`, then `just test`. The manual generates its family navigation and configuration examples from the catalog and project defaults. The acceptance index checks completeness. The acceptance suite runs the production workers against the cases and checks the generated manual.
4. Select block mode when the required measurement is zero. Reserve a ratchet for an explicit inventory or a measured allowance for existing debt.

### Recording a regression

Start with a minimal input that exposes the problem and its closest passing counterpart. Run the case against the current checker, fix the checker, then rerun the same case. Canonical acceptance still covers every registered truss.

For Go, add the pair under `go/testdata/acceptance/CODE/regressions/NAME/` and append a record to the truss in `go/acceptance.yml`. For example, the context-root check records an adapter that swaps its caller’s arguments:

```yaml
    regressions:
      - name: swapped-forwarding-arguments
        count: 1
```

Use `bad/` and `good/` for source checks, `bad.out` and `good.out` for coverage profiles, or `bad.json` and `good.json` for review verdicts. The count is the exact number of units the negative fixture contributes to the truss. The positive measurement must be zero. Review pairs assert one hold and one pass. CI checks record names against fixture directories and fails for an unregistered pair, a missing input or an unexpected measurement. Run `just regression go.context.roots-at-entrypoints` to reproduce that truss locally.

For Rust, put another `bad/` and `good/` workspace pair under `rust/tests/fixtures/CODE/regressions/NAME/` and append the same record to the truss in `rust/acceptance.yml`, which uses the schema of the Go index. Record the expected diagnostic lines in `bad/findings.txt`; the count is the number of those lines. The Rust acceptance lane fails for an unregistered pair, a record without its pair, a missing workspace or an unexpected measurement. Try `just regression rust.workspace.git-dependencies-pin-commits`.

Java and Kotlin use the same acceptance index format in `java/acceptance.yml` and
`kotlin/acceptance.yml`. Each syntax rule has a `bad/` and `good/` source tree.
Record the exact CLI finding lines in `bad/findings.txt`. A named regression
adds another pair under `CODE/regressions/NAME/` and a count in its language's
index. The runner checks the JVM catalog against both indexes and compares the
source locations and counts from `check` and `audit --json`.

Run both matrices with `just jvm-acceptance`. To replay a single rule, run
`just regression java.hygiene.internal-jdk-imports` or
`just regression kotlin.hygiene.internal-jdk-imports`.

Python and Web follow the same `truss-acceptance/v1` index and regression
layout in `rust/python/acceptance.yml` and `rust/web/acceptance.yml`: canonical
cases use `bad/` (recording exact CLI output in `bad/findings.txt`) and
`clean/`, while named regressions live under `CODE/regressions/NAME/{bad,good}`
with their finding count registered under `regressions:`. Replay the full
Python matrix through both the native binary and the Go engine consumer with
`just python-acceptance`, or replay a single truss with
`just regression python.concurrency.owned-tasks`.

### Reviewing allowances

The shipped Go registry stores two inventories. Import keys name the importer and dependency. Suppression keys bind a directive and rule to its source site. A source change that removes a counted occurrence passes without a bookkeeping commit. The unused allowance remains visible in the whole-module audit and may be removed in a later cleanup. Until removed, an identical occurrence can consume it again. Removing a row revokes that allowance.

### Refused inputs

`check` and `baseline` (and its `freeze` alias) refuse to run when the registry, any recorded baseline or `truss/architecture.yml` holds a merge-conflict marker (`<<<<<<<`, `|||||||`, `=======` or `>>>>>>>` at the start of a line). The refusal is one line that names the file and line, such as `truss/baselines/go.x.txt:12 holds a merge-conflict marker; resolve the conflict, then run overtruss again`, and the run exits 2 at every point. A truss reads its baseline only at the points that run it, so without this a conflicted baseline passes pre-commit and fails later in CI.

`baseline` also refuses when the tree holds untracked Go files or Go files deleted without staging the deletion. The scan reads tracked and staged files, so recording then writes counts the next commit will not hold. Stage the change with `git add -A` and run it again. `check` still tolerates stray untracked source files, so a local scratch file cannot fail a run that CI would pass.

Run `just allowances BASE_SHA HEAD_SHA` to compare two full local commit IDs. The command reads Git blobs and reports row additions, reductions and changes in enforced policy. Growth or a weakening needs review. Invalid registry or baseline inputs fail the comparison.

Before pushing a committed PR branch, run `just pr-preflight` (or `just pr-preflight BASE_REF`). It compares HEAD to `origin/main` by default, builds the comparator from that trusted base, checks its workflow's declared permissions, then runs the format, vet, build, latest-tag version and `just ci` lanes. Fetch the base first. A dirty tree, invalid comparison, allowance growth or missing workflow permission is reported rather than silently passed. The permission check inspects workflow declarations; the actual Actions token and GitHub API access can only be confirmed by an Actions run.

On GitHub the **Review allowance changes** workflow loads the comparator from the default branch and reads the PR tree as data. After the ordinary PR workflow completes, a comment shows the comparison and, when needed, its exact approval command. A maintainer with write access, distinct from the PR author, posts that command as a new comment. Approval is bound to both revisions. Editing or deleting an approval triggers another check.

When publishing, require **OverTruss / allowances** on the default branch, require the branch to be up to date before merging, and require pull requests for changes to that branch. Install the trusted workflow on the default branch before making its status required. These repository settings are what make the comparison a merge requirement.

The initial code migration is recorded in [the crosswalk](../truss-codes.md).

The native Rust catalog is exposed by `overtruss-rust list`. See [Rust checks and acceptance](../../rust/README.md).

## Migrating a consuming registry

Use the crosswalk to change each code, its family, and its acceptance-index key together. Move each baseline with its truss and update the registry path while preserving its recorded counts. Keep named linter controls in sync with .golangci.yml. For depguard the new catalog uses the list named layered-imports. New registry content has a new digest; run a new audit before planning. The aliases in each migrated entry keep numbered CLI arguments working.
