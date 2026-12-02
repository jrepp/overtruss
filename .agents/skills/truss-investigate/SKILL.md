---
name: truss-investigate
description: Diagnose a specific OverTruss finding, held change, missing evidence or stale baseline.
---

Start with the full truss code, language and scope from the report. For Go, run `overtruss findings CODE` at the module root and compare its evidence with the worked example in `overtruss manual`. Check whether the gate evaluated changed packages or the whole module. A scoped run cannot establish whole-module debt reduction.

For a ratchet, compare the reported key with its recorded baseline. A reduction passes immediately. Retire unused allowances when appropriate and use `overtruss allowances BASE_SHA HEAD_SHA` to inspect changes. When a finding misstates the rule, capture the counterexample in that language's acceptance suite. For Rust, reproduce with `overtruss-rust check CODE --manifest-path PATH` and inspect the named crate's local path dependencies and workspace membership.

To verify whole-module closure, generate fresh coverage and inspect the audit counts for findings, checks that did not run, and exclusions. Check the strict CI verdict separately. The audit can exit successfully with findings, and the strict gate evaluates only the trusses enforced at CI.
