# Truss code migration

Use the readable code in reports, registries and new commands. The Go findings and baseline commands accept the previous numbered codes. The former `freeze` spelling remains an alias. The native Rust check accepts its previous code.

| Previous OverTruss code | Canonical code | Check |
| --- | --- | --- |
| TR-GO-ARC-001 | go.architecture.layered-imports | Layered imports |
| TR-GO-ARC-002 | go.architecture.declared-import-edges | Declared import surface |
| TR-GO-ARC-003 | go.architecture.package-file-limit | No god packages |
| TR-GO-ARC-004 | go.architecture.typed-store-access | One typed repository per kind of thing |
| TR-GO-ARC-005 | go.architecture.owned-api-types | Package APIs speak their own types |
| TR-GO-ARC-006 | go.types.named-data-shapes | Known shapes are typed |
| TR-GO-ARC-007 | go.types.named-identifiers | Identifiers have defined types |
| TR-GO-ARC-008 | go.types.named-map-keys | Known keys are typed |
| TR-GO-ARC-009 | go.types.generic-round-trips | Type parameters, not any round trips |
| TR-GO-ARC-010 | go.architecture.package-cohesion | One concern per package |
| TR-GO-ARC-011 | go.architecture.type-size-limits | No god types |
| TR-GO-ARC-012 | go.architecture.file-size-limit | Bounded files |
| TR-GO-ARC-013 | go.architecture.no-reexports | One path to each name |
| TR-GO-ARC-014 | go.architecture.package-contracts | Packages state their contract |
| TR-GO-CTX-001 | go.context.roots-at-entrypoints | Context roots only at lifecycle roots |
| TR-GO-CTX-002 | go.context.propagate-caller-context | Context threading |
| TR-GO-CTX-003 | go.context.requests-carry-context | Outbound requests carry context |
| TR-GO-CTX-004 | go.context.pass-context-as-argument | Context is passed, not stored |
| TR-GO-CTX-005 | go.context.no-context-growth-in-loops | No context growth in loops |
| TR-GO-ERR-001 | go.errors.wrap-at-boundaries | Wrap with %w at boundaries |
| TR-GO-ERR-002 | go.errors.check-returned-errors | Errors are checked |
| TR-GO-ERR-003 | go.errors.no-panic-control-flow | No panic as control flow |
| TR-GO-ERR-004 | go.errors.preserve-error-identity | Error identity preserved |
| TR-GO-ERR-005 | go.errors.no-swallowed-errors | No nil returns after non-nil checks |
| TR-GO-ERR-006 | go.errors.consistent-error-returns | Errors are named and never doubly nil |
| TR-GO-CON-001 | go.concurrency.owned-goroutines | Whoever starts a goroutine owns its stop |
| TR-GO-CON-002 | go.lifecycle.exit-only-from-main | Only func main ends the process |
| TR-GO-CON-003 | go.state.no-mutable-package-globals | No mutable package globals |
| TR-GO-CON-004 | go.concurrency.no-redundant-loop-copies | No loop-variable copies |
| TR-GO-CON-005 | go.state.no-foreign-variable-reassignment | No reassigning another package's variables |
| TR-GO-DET-001 | go.determinism.injected-clock | Injected clock |
| TR-GO-DET-002 | go.configuration.read-at-entrypoints | Config read at the composition root |
| TR-GO-DET-003 | go.testing.cover-exported-api | Public API is tested |
| TR-GO-DET-004 | go.testing.package-coverage-target | Packages meet the coverage target |
| TR-GO-RES-001 | go.correctness.vet-diagnostics | Vet correctness and lock discipline |
| TR-GO-RES-002 | go.security.justified-exclusions | Security scanning with justified exclusions |
| TR-GO-RES-003 | go.resources.close-on-all-paths | Resources discharge on all paths |
| TR-GO-RES-004 | go.security.unambiguous-source-text | Source is what it appears to be |
| TR-GO-RES-005 | go.output.use-assigned-streams | The harness owns the interactive terminal |
| TR-GO-CPL-001 | go.complexity.function-budgets | Complexity budgets |
| TR-GO-CPL-002 | go.readability.explicit-long-function-returns | No naked returns on long functions |
| TR-GO-CPL-003 | go.maintenance.resolve-debt-markers | Debt markers are resolved |
| TR-GO-COR-001 | go.correctness.staticcheck-diagnostics | Staticcheck correctness and idiom |
| TR-GO-COR-002 | go.correctness.duration-arithmetic | Duration arithmetic |
| TR-GO-COR-003 | go.correctness.compiles | Code compiles |
| TR-GO-COR-004 | go.correctness.safe-slice-and-address-construction | No slice and address construction traps |
| TR-GO-COR-005 | go.correctness.exhaustive-switches | Exhaustive enum switches |
| TR-GO-COR-006 | go.types.checked-type-assertions | Checked type assertions |
| TR-GO-GOV-001 | go.governance.record-suppressions | Suppressions are recorded waivers |
| TR-GO-GOV-002 | go.governance.explain-suppressions | Suppressions are specific and explained |
| TR-GO-CRAFT-001 | go.reachability.unused-declarations | No dead code |
| TR-GO-CRAFT-002 | go.correctness.no-wasted-assignments | No wasted assignments |
| TR-GO-CRAFT-003 | go.maintenance.no-duplicate-code | No copy-paste clones |
| TR-GO-CRAFT-004 | go.documentation.comment-quality | Comment hygiene |
| TR-GO-CRAFT-005 | go.documentation.spelling | No misspellings |
| TR-GO-CRAFT-006 | go.readability.name-repeated-literals | No magic strings or numbers |
| TR-GO-CRAFT-007 | go.style.avoid-needless-conversions | No needless conversion or formatting |
| TR-GO-CRAFT-008 | go.testing.test-conventions | Test hygiene |
| TR-GO-CRAFT-009 | go.style.idiomatic-code | Idiomatic style |
| TR-GO-CRAFT-010 | go.style.consistent-loop-expressions | Uniform loop and expression form |
| TR-GO-CRAFT-011 | go.reachability.unused-parameters-and-results | No unused parameters or results |
| TR-GO-CRAFT-012 | go.reachability.unreachable-code | No unreachable code |
| TR-GO-CRAFT-013 | go.testing.table-driven-cases | Repeated cases are a table |
| TR-GO-CRAFT-014 | go.documentation.declaration-comments | Comments are container doc comments |
| TR-GO-REVIEW-001 | go.review.generation-residue | No unreviewed generation residue |
| TR-GO-GOV-003 | go.review.shared-design-patterns | Gallery review for shared design patterns |
| TR-RUST-ARC-015 | rust.workspace.path-dependencies-are-members | Workspace path dependencies |
