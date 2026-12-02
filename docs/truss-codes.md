# Truss code migration

Use the readable code in reports, registries and new commands. The Go findings and baseline commands accept the previous numbered codes and original Policygate IDs. The former `freeze` spelling remains an alias. The native Rust check accepts its previous code.

| Policygate | Previous OverTruss code | Canonical code | Check |
| --- | --- | --- | --- |
| POL-ARC-1 | TR-GO-ARC-001 | go.architecture.layered-imports | Layered imports |
| POL-ARC-2 | TR-GO-ARC-002 | go.architecture.declared-import-edges | Declared import surface |
| POL-ARC-3 | TR-GO-ARC-003 | go.architecture.package-file-limit | No god packages |
| POL-ARC-4 | TR-GO-ARC-004 | go.architecture.typed-store-access | One typed repository per kind of thing |
| POL-ARC-5 | TR-GO-ARC-005 | go.architecture.owned-api-types | Package APIs speak their own types |
| POL-ARC-6 | TR-GO-ARC-006 | go.types.named-data-shapes | Known shapes are typed |
| POL-ARC-7 | TR-GO-ARC-007 | go.types.named-identifiers | Identifiers have defined types |
| POL-ARC-8 | TR-GO-ARC-008 | go.types.named-map-keys | Known keys are typed |
| POL-ARC-9 | TR-GO-ARC-009 | go.types.generic-round-trips | Type parameters, not any round trips |
| POL-ARC-10 | TR-GO-ARC-010 | go.architecture.package-cohesion | One concern per package |
| POL-ARC-11 | TR-GO-ARC-011 | go.architecture.type-size-limits | No god types |
| POL-ARC-12 | TR-GO-ARC-012 | go.architecture.file-size-limit | Bounded files |
| POL-ARC-13 | TR-GO-ARC-013 | go.architecture.no-reexports | One path to each name |
| POL-ARC-14 | TR-GO-ARC-014 | go.architecture.package-contracts | Packages state their contract |
| POL-CTX-1 | TR-GO-CTX-001 | go.context.roots-at-entrypoints | Context roots only at lifecycle roots |
| POL-CTX-2 | TR-GO-CTX-002 | go.context.propagate-caller-context | Context threading |
| POL-CTX-3 | TR-GO-CTX-003 | go.context.requests-carry-context | Outbound requests carry context |
| POL-CTX-4 | TR-GO-CTX-004 | go.context.pass-context-as-argument | Context is passed, not stored |
| POL-CTX-5 | TR-GO-CTX-005 | go.context.no-context-growth-in-loops | No context growth in loops |
| POL-ERR-1 | TR-GO-ERR-001 | go.errors.wrap-at-boundaries | Wrap with %w at boundaries |
| POL-ERR-2 | TR-GO-ERR-002 | go.errors.check-returned-errors | Errors are checked |
| POL-ERR-3 | TR-GO-ERR-003 | go.errors.no-panic-control-flow | No panic as control flow |
| POL-ERR-4 | TR-GO-ERR-004 | go.errors.preserve-error-identity | Error identity preserved |
| POL-ERR-5 | TR-GO-ERR-005 | go.errors.no-swallowed-errors | No nil returns after non-nil checks |
| POL-ERR-6 | TR-GO-ERR-006 | go.errors.consistent-error-returns | Errors are named and never doubly nil |
| POL-CON-1 | TR-GO-CON-001 | go.concurrency.owned-goroutines | Whoever starts a goroutine owns its stop |
| POL-CON-2 | TR-GO-CON-002 | go.lifecycle.exit-only-from-main | Only func main ends the process |
| POL-CON-3 | TR-GO-CON-003 | go.state.no-mutable-package-globals | No mutable package globals |
| POL-CON-4 | TR-GO-CON-004 | go.concurrency.no-redundant-loop-copies | No loop-variable copies |
| POL-CON-5 | TR-GO-CON-005 | go.state.no-foreign-variable-reassignment | No reassigning another package's variables |
| POL-DET-1 | TR-GO-DET-001 | go.determinism.injected-clock | Injected clock |
| POL-DET-2 | TR-GO-DET-002 | go.configuration.read-at-entrypoints | Config read at the composition root |
| POL-DET-3 | TR-GO-DET-003 | go.testing.cover-exported-api | Public API is tested |
| POL-DET-4 | TR-GO-DET-004 | go.testing.package-coverage-target | Packages meet the coverage target |
| POL-RES-1 | TR-GO-RES-001 | go.correctness.vet-diagnostics | Vet correctness and lock discipline |
| POL-RES-2 | TR-GO-RES-002 | go.security.justified-exclusions | Security scanning with justified exclusions |
| POL-RES-3 | TR-GO-RES-003 | go.resources.close-on-all-paths | Resources discharge on all paths |
| POL-RES-4 | TR-GO-RES-004 | go.security.unambiguous-source-text | Source is what it appears to be |
| POL-RES-5 | TR-GO-RES-005 | go.output.use-assigned-streams | The harness owns the interactive terminal |
| POL-CPL-1 | TR-GO-CPL-001 | go.complexity.function-budgets | Complexity budgets |
| POL-CPL-2 | TR-GO-CPL-002 | go.readability.explicit-long-function-returns | No naked returns on long functions |
| POL-CPL-3 | TR-GO-CPL-003 | go.maintenance.resolve-debt-markers | Debt markers are resolved |
| POL-COR-1 | TR-GO-COR-001 | go.correctness.staticcheck-diagnostics | Staticcheck correctness and idiom |
| POL-COR-2 | TR-GO-COR-002 | go.correctness.duration-arithmetic | Duration arithmetic |
| POL-COR-3 | TR-GO-COR-003 | go.correctness.compiles | Code compiles |
| POL-COR-4 | TR-GO-COR-004 | go.correctness.safe-slice-and-address-construction | No slice and address construction traps |
| POL-COR-5 | TR-GO-COR-005 | go.correctness.exhaustive-switches | Exhaustive enum switches |
| POL-COR-6 | TR-GO-COR-006 | go.types.checked-type-assertions | Checked type assertions |
| POL-GOV-1 | TR-GO-GOV-001 | go.governance.record-suppressions | Suppressions are recorded waivers |
| POL-GOV-2 | TR-GO-GOV-002 | go.governance.explain-suppressions | Suppressions are specific and explained |
| POL-SLOP-M-1 | TR-GO-CRAFT-001 | go.reachability.unused-declarations | No dead code |
| POL-SLOP-M-2 | TR-GO-CRAFT-002 | go.correctness.no-wasted-assignments | No wasted assignments |
| POL-SLOP-M-3 | TR-GO-CRAFT-003 | go.maintenance.no-duplicate-code | No copy-paste clones |
| POL-SLOP-M-4 | TR-GO-CRAFT-004 | go.documentation.comment-quality | Comment hygiene |
| POL-SLOP-M-5 | TR-GO-CRAFT-005 | go.documentation.spelling | No misspellings |
| POL-SLOP-M-6 | TR-GO-CRAFT-006 | go.readability.name-repeated-literals | No magic strings or numbers |
| POL-SLOP-M-7 | TR-GO-CRAFT-007 | go.style.avoid-needless-conversions | No needless conversion or formatting |
| POL-SLOP-M-8 | TR-GO-CRAFT-008 | go.testing.test-conventions | Test hygiene |
| POL-SLOP-M-9 | TR-GO-CRAFT-009 | go.style.idiomatic-code | Idiomatic style |
| POL-SLOP-M-10 | TR-GO-CRAFT-010 | go.style.consistent-loop-expressions | Uniform loop and expression form |
| POL-SLOP-M-11 | TR-GO-CRAFT-011 | go.reachability.unused-parameters-and-results | No unused parameters or results |
| POL-SLOP-M-12 | TR-GO-CRAFT-012 | go.reachability.unreachable-code | No unreachable code |
| POL-SLOP-M-13 | TR-GO-CRAFT-013 | go.testing.table-driven-cases | Repeated cases are a table |
| POL-SLOP-M-14 | TR-GO-CRAFT-014 | go.documentation.declaration-comments | Comments are container doc comments |
| POL-SLOP-J-1 | TR-GO-REVIEW-001 | go.review.generation-residue | No unreviewed generation residue |
| POL-GOV-3 | TR-GO-GOV-003 | go.review.shared-design-patterns | Gallery review for shared design patterns |
| — | TR-RUST-ARC-015 | rust.workspace.path-dependencies-are-members | Workspace path dependencies |
