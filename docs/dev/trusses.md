# Working with trusses

A truss names a structural claim about a codebase. Its control can read a lint finding, traverse the package graph, analyze typed code, inspect coverage evidence, or evaluate a review verdict. For example, go.architecture.declared-import-edges records every internal package import edge. A new edge changes a dependency boundary even if both packages pass lint. go.reachability.unreachable-code uses call-graph reachability to identify functions with no path from the selected roots.

## Using the CLI

Run `overtruss` in a Go repository to see its registry status. Run `overtruss audit --root DIR` for a whole-module inventory or `overtruss findings go.architecture.declared-import-edges` from the module root for individual dependency edges. An audit can use the embedded registry. The report identifies controls that need repository-specific evidence or configuration. The current Go analysis operates on one module at a time.

For import edges and suppression waivers, an audit compares the observed keys and counts with the repository’s allowlist. The JSON field `recorded_count` counts allowed occurrences. Additional occurrences appear as findings. Whole-module audits also report stale allowlist rows. An unreadable allowlist leaves that check unmeasured. Ordinary debt ratchets report all measured debt in the audit, including debt within their baselines.

To adopt enforcement, copy truss/registry.yml to the same path in the consuming repository, select the trusses for that repository, and adapt their include paths and named golangci-lint rules. Configure .golangci.yml for those rules. Use block mode for a zero tolerance. When adopting a rule with existing debt, run `overtruss freeze CODE` to measure the initial allowance and configure its baseline path. A configured baseline must exist and parse. Commit reviewed allowances with the registry.

Use `overtruss check -point ci` to gate a change and `overtruss plan` to group remediation from a saved audit. Observe measures debt, ratchet compares measurements against a recorded baseline, block requires a clean result, and review evaluates recorded verdicts at the selected revision. Use `overtruss manual --out manual.html` for the built-in truss catalog with executable examples.

## Adding a truss

1. Add a stable code, rule, control, mode and evidence points to truss/registry.yml. Use language.family.rule-name. Keep the family and rule name when another language implements the same structural claim. Give that implementation its own language segment, controls and acceptance evidence.
2. For the Go catalog, bind the Go implementation and add its case to go/acceptance.yml. Put positive and negative evidence under go/testdata/acceptance, or use the in-tree fixture generator for the package-size threshold. Review checks take verdicts and coverage checks take profiles.
3. Run `just truss-manual`, then `just test`. The acceptance index checks completeness. The acceptance suite runs the production workers against the cases and checks the generated manual.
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

For Rust, put another `bad/` and `good/` workspace pair under `rust/tests/fixtures/CODE/regressions/NAME/`. Record the expected diagnostic lines in `bad/findings.txt`. The Rust acceptance lane discovers each pair, runs the native executable and compares its exit code and output. Try `just regression rust.workspace.git-dependencies-pin-commits`.

### Reviewing allowances

The shipped Go registry stores two inventories. Import keys name the importer and dependency. Suppression keys bind a directive and rule to its source site. A source change that removes a counted occurrence passes without a bookkeeping commit. The unused allowance remains visible in the whole-module audit and may be removed in a later cleanup. Until removed, an identical occurrence can consume it again. Removing a row revokes that allowance.

Run `just allowances BASE_SHA HEAD_SHA` to compare two full local commit IDs. The command reads Git blobs and reports row additions, reductions and changes in enforced policy. Growth or a weakening needs review. Invalid registry or baseline inputs fail the comparison.

On GitHub the **Review allowance changes** workflow loads the comparator from the default branch and reads the PR tree as data. After the ordinary PR workflow completes, a comment shows the comparison and, when needed, its exact approval command. A maintainer with write access, distinct from the PR author, posts that command as a new comment. Approval is bound to both revisions. Editing or deleting an approval triggers another check.

When publishing, require **OverTruss / allowances** on the default branch, require the branch to be up to date before merging, and require pull requests for changes to that branch. Install the trusted workflow on the default branch before making its status required. These repository settings are what make the comparison a merge requirement.

The initial code migration is recorded in [the crosswalk](../truss-codes.md).

The native Rust catalog is exposed by `overtruss-rust list`. See [Rust checks and acceptance](../../rust/README.md).

## Migrating a consuming registry

Use the crosswalk to change each code, its family, and its acceptance-index key together. Move each baseline with its truss and update the registry path while preserving its recorded counts. Keep named linter controls in sync with .golangci.yml. For depguard the new catalog uses the list named layered-imports. New registry content has a new digest; run a new audit before planning. The aliases in each migrated entry keep numbered CLI arguments working.
