---
name: truss-author
description: Implement or revise an OverTruss structural check and establish language-specific acceptance evidence.
---

State the observable claim and choose the language, family and rule name. Check the existing catalogs for a matching concern. Keep an existing code stable when refining its implementation preserves the claim.

When correcting a false positive, keep the reported shape as a clean regression case. Pair it with the smallest change that should still trigger the rule. For reachability, exercise both a shared helper imported by another package’s test and an abandoned internal package exercised only by its own tests.

Define what one finding counts. For an allowlist, test the same observed key against an empty list, a matching entry, a stale entry and an unreadable list. If the rule promises per-site approval, replace an approved occurrence with another at the same file count and assert that the replacement is detected. If the rule promises reviewed growth, exercise the gate with the baseline changed in the candidate as well as the code. Keep recorded occurrences visible in the report. For a debt ratchet, the audit still counts existing debt.

For Go, bind the worker in truss/registry.yml and add a case to go/acceptance.yml. Exercise the same worker the CLI runs. Put a violation and its closest clean counterpart under go/testdata/acceptance/CODE. Use `just truss-manual` to regenerate the worked example and `just truss-acceptance` to exercise the whole catalog.

For Rust, register the code in the native tool, add the corresponding workspace pair to rust/tests/fixtures, add its case to `rust/acceptance.yml`, and run `cargo test --workspace --locked`. Cover the rule's edge cases with in-memory programs beside the rule in `rust/src/checks.rs` or `rust/src/workspace.rs`. Make the negative assertion identify the dependency that caused the finding.

Record new counterexamples under the truss’s `regressions/NAME/` fixtures. Add the exact count in `go/acceptance.yml` or `rust/acceptance.yml`; a Rust pair also records its expected diagnostics in `bad/findings.txt`. Run `just regression TRUSS_CODE` before and after the fix. See [the fixture formats](../../../docs/dev/trusses.md#recording-a-regression).
