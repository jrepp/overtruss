//! Golden fixtures: the language-neutral domain types serialize exactly the
//! artifact shapes `truss/schema/*.schema.json` fixes, so the gate, the
//! planner and the pages read every producer's findings unchanged.

use overtruss_core::baseline::Allowance;
use overtruss_core::catalog::{Finding, TrussSpec};
use overtruss_core::map::{
    Bundle, Edge, Entry, EntryAllowance, File, Noun, Occurrence, Totals, Unit, Vocabulary,
};
use overtruss_core::result::{Metrics, TrussResult, Worker, timestamp};
use overtruss_core::run::{self, Run};
use std::collections::BTreeSet;

const GOLDEN_RESULT: &str = include_str!("goldens/truss-result-v1.json");
const GOLDEN_MAP: &str = include_str!("goldens/map-v1.json");

const TIMESTAMP: u64 = 1_796_327_495;

#[derive(Copy, Clone, PartialEq, Eq)]
enum SampleTruss {
    UnsafeBudget,
    WorkspacePathDependencies,
    LayeredImports,
}

impl TrussSpec for SampleTruss {
    fn code(self) -> &'static str {
        match self {
            Self::UnsafeBudget => "rust.security.unsafe-budget",
            Self::WorkspacePathDependencies => "rust.workspace.path-dependencies-are-members",
            Self::LayeredImports => "rust.architecture.layered-imports",
        }
    }

    fn title(self) -> &'static str {
        match self {
            Self::UnsafeBudget => "Unsafe code stays within each crate's recorded budget",
            Self::WorkspacePathDependencies => {
                "Local path dependencies belong to the Cargo workspace"
            }
            Self::LayeredImports => "Inner layers do not depend on outer layers",
        }
    }

    fn rule(self) -> &'static str {
        match self {
            Self::UnsafeBudget => {
                "Production code of a workspace member writes no `unsafe` block, function, implementation or trait beyond what its crate's baseline allows."
            }
            Self::WorkspacePathDependencies => {
                "A local path dependency of a workspace member is itself a workspace member."
            }
            Self::LayeredImports => "A module names no item of a layer outside its own.",
        }
    }

    fn fix(self) -> &'static str {
        match self {
            Self::UnsafeBudget => {
                "Replace the `unsafe` code with a safe abstraction. If the owner accepts it, record the count with `overtruss-rust baseline rust.security.unsafe-budget --grow-reason \"<why, and who decided>\"`."
            }
            Self::WorkspacePathDependencies => {
                "Add the package to the workspace members, or depend on a released version."
            }
            Self::LayeredImports => {
                "Move the item inward, or declare a trait in the inner layer that the outer layer implements."
            }
        }
    }

    fn control(self) -> &'static str {
        match self {
            Self::WorkspacePathDependencies => "cargo-metadata",
            Self::UnsafeBudget | Self::LayeredImports => "program-facts",
        }
    }
}

/// The unit a golden finding belongs to: the audit's one unit, `shop`.
fn unit_label(module: Option<&str>) -> Option<&'static str> {
    module.and_then(|module| (module == "shop").then_some("shop"))
}

fn finding(module: &str, line: u32) -> Finding {
    Finding {
        file: Some("lib.rs".to_owned()),
        line,
        text: format!("lib.rs:{line} unsafe block in {module}::f (unsafe code in crate {module})"),
        module: Some(module.to_owned()),
        key: Some(module.to_owned()),
    }
}

/// The audit the result golden records: one ratchet with debt, one check
/// that could not run, one truss that does not apply here.
fn golden_result() -> TrussResult {
    let runs = [
        Run::from_result(
            SampleTruss::UnsafeBudget,
            Ok(vec![finding("shop", 1), finding("shop", 2)]),
            Some(Allowance {
                path: "truss/baselines/rust.security.unsafe-budget.txt".to_owned(),
                baseline: overtruss_core::baseline::Baseline::parse("# header\n2 shop\n1 cart\n"),
            }),
        ),
        Run::from_result(
            SampleTruss::WorkspacePathDependencies,
            Err("cargo metadata could not be read".to_owned()),
            None,
        ),
        Run::excluded(
            SampleTruss::LayeredImports,
            "no architecture is declared; add [workspace.metadata.overtruss.architecture] to the root manifest"
                .to_owned(),
        ),
    ];
    run::result(
        &runs,
        |finding| unit_label(finding.module.as_deref()),
        "overtruss-rust",
        "0.1.0-rc.2",
        &Metrics {
            started_at: timestamp(TIMESTAMP),
            total_ms: 12,
            workers: vec![
                Worker {
                    kind: "cargo-metadata".to_owned(),
                    ms: 3,
                    trusses: 1,
                },
                Worker {
                    kind: "program-facts".to_owned(),
                    ms: 9,
                    trusses: 1,
                },
            ],
        },
    )
}

/// The result type serializes byte-for-byte the shape the schema fixes.
#[test]
fn the_result_serializes_the_schema_shape_exactly() {
    let emitted = serde_json::to_string_pretty(&golden_result()).unwrap();
    assert_eq!(format!("{emitted}\n"), GOLDEN_RESULT);
}

/// The golden reads back into the type and serializes again unchanged: the
/// type round-trips the artifact.
#[test]
fn the_result_golden_round_trips_through_the_type() {
    let read: TrussResult = serde_json::from_str(GOLDEN_RESULT).unwrap();
    assert_eq!(read, golden_result());
    let emitted = serde_json::to_string_pretty(&read).unwrap();
    assert_eq!(format!("{emitted}\n"), GOLDEN_RESULT);
}

/// The bundle the map golden records: one ratchet entry over one unit, one
/// occurrence, and the minimal result of the same audit.
fn golden_bundle() -> Bundle {
    let runs = [Run::from_result(
        SampleTruss::UnsafeBudget,
        Ok(vec![finding("shop", 1)]),
        Some(Allowance {
            path: "truss/baselines/rust.security.unsafe-budget.txt".to_owned(),
            baseline: overtruss_core::baseline::Baseline::parse("# header\n2 shop\n1 cart\n"),
        }),
    )];
    Bundle {
        schema: Bundle::SCHEMA,
        language: "rust",
        project: "shop".to_owned(),
        registry: "built-in catalog",
        vocabulary: Vocabulary {
            language: "Rust",
            unit: Noun {
                singular: "module",
                plural: "modules",
            },
            group: Noun {
                singular: "crate",
                plural: "crates",
            },
            edge: Edge {
                singular: "use",
                plural: "uses",
                outgoing: "Uses",
                incoming: "Used by",
            },
        },
        totals: Totals {
            files: 2,
            lines: 10,
        },
        catalog: vec![Entry {
            allowance: Some(EntryAllowance {
                path: "truss/baselines/rust.security.unsafe-budget.txt".to_owned(),
                allowed: Some(2),
                growth: Vec::new(),
                stale: vec!["shop: now 1, baseline says 2".to_owned()],
                error: None,
            }),
            ..Entry::from_run(&runs[0])
        }],
        result: run::result(
            &runs,
            |finding| unit_label(finding.module.as_deref()),
            "overtruss-rust",
            "0.1.0-rc.2",
            &Metrics {
                started_at: timestamp(TIMESTAMP),
                total_ms: 9,
                workers: vec![Worker {
                    kind: "program-facts".to_owned(),
                    ms: 9,
                    trusses: 1,
                }],
            },
        ),
        occurrences: vec![Occurrence {
            truss_code: SampleTruss::UnsafeBudget.code(),
            path: "lib.rs".to_owned(),
            text: "lib.rs:1 unsafe block in shop::f (unsafe code in crate shop)".to_owned(),
        }],
        units: vec![Unit {
            id: "shop".to_owned(),
            group: "shop".to_owned(),
            depends_on: BTreeSet::new(),
            files: vec![File {
                path: "lib.rs".to_owned(),
                lines: 10,
            }],
        }],
        coverage_note: "overtruss-rust does not read a coverage profile yet",
        run: None,
    }
}

/// The bundle type serializes byte-for-byte the shape the shared pages read.
#[test]
fn the_map_bundle_serializes_the_schema_shape_exactly() {
    let emitted = serde_json::to_string_pretty(&golden_bundle()).unwrap();
    assert_eq!(format!("{emitted}\n"), GOLDEN_MAP);
    let emitted: serde_json::Value = serde_json::from_str(&emitted).unwrap();
    let golden: serde_json::Value = serde_json::from_str(GOLDEN_MAP).unwrap();
    assert_eq!(emitted, golden);
}

#[test]
fn entry_from_run_computes_allowed_and_stale_rows() {
    let run = Run::from_result(
        SampleTruss::UnsafeBudget,
        Ok(vec![finding("shop", 1)]),
        Some(Allowance {
            path: "truss/baselines/rust.security.unsafe-budget.txt".to_owned(),
            baseline: overtruss_core::baseline::Baseline::parse("# header\n2 shop\n1 cart\n"),
        }),
    );
    let entry = Entry::from_run(&run);
    assert_eq!(entry.code, "rust.security.unsafe-budget");
    assert_eq!(entry.family, "security");
    let allowance = entry.allowance.unwrap();
    assert_eq!(allowance.allowed, Some(3));
    assert_eq!(
        allowance.stale,
        [
            "cart: now 0, baseline says 1",
            "shop: now 1, baseline says 2"
        ]
    );
}
