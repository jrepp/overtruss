//! Golden fixtures: the domain types must serialize exactly the artifact
//! shapes `truss/schema/*.schema.json` fixes, so the gate, the planner and
//! the pages read every producer's findings unchanged.

use overtruss_core::baseline::Allowance;
use overtruss_core::catalog::{Finding, Truss};
use overtruss_core::map::{
    Bundle, Edge, Entry, EntryAllowance, File, Noun, Occurrence, Totals, Unit, Vocabulary,
};
use overtruss_core::result::{Metrics, TrussResult, Worker, timestamp};
use overtruss_core::run::{self, Run};
use std::collections::BTreeSet;

const GOLDEN_RESULT: &str = include_str!("goldens/truss-result-v1.json");
const GOLDEN_MAP: &str = include_str!("goldens/map-v1.json");
const GOLDEN_CATALOG: &str = include_str!("goldens/catalog-v1.json");

const TIMESTAMP: u64 = 1_796_327_495;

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
        Run {
            truss: Truss::UnsafeBudget,
            outcome: Ok(vec![finding("shop", 1), finding("shop", 2)]),
            allowance: Some(Allowance {
                path: "truss/baselines/rust.security.unsafe-budget.txt".to_owned(),
                baseline: overtruss_core::baseline::Baseline::parse("# header\n2 shop\n1 cart\n"),
            }),
            excluded: None,
        },
        Run {
            truss: Truss::WorkspacePathDependencies,
            outcome: Err("cargo metadata could not be read".to_owned()),
            allowance: None,
            excluded: None,
        },
        Run {
            truss: Truss::LayeredImports,
            outcome: Ok(Vec::new()),
            allowance: None,
            excluded: Some(
                "no architecture is declared; add [workspace.metadata.overtruss.architecture] to the root manifest"
                    .to_owned(),
            ),
        },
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
    let runs = [Run {
        truss: Truss::UnsafeBudget,
        outcome: Ok(vec![finding("shop", 1)]),
        allowance: Some(Allowance {
            path: "truss/baselines/rust.security.unsafe-budget.txt".to_owned(),
            baseline: overtruss_core::baseline::Baseline::parse("# header\n2 shop\n1 cart\n"),
        }),
        excluded: None,
    }];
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
            code: Truss::UnsafeBudget.code(),
            family: Truss::UnsafeBudget.family(),
            title: Truss::UnsafeBudget.title(),
            rule: Truss::UnsafeBudget.rule(),
            fix: Truss::UnsafeBudget.fix(),
            mode: run::Mode::Ratchet,
            points: [],
            control: Truss::UnsafeBudget.control(),
            allowance: Some(EntryAllowance {
                path: "truss/baselines/rust.security.unsafe-budget.txt".to_owned(),
                allowed: Some(2),
                growth: Vec::new(),
                stale: vec!["shop: now 1, baseline says 2".to_owned()],
                error: None,
            }),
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
            truss_code: Truss::UnsafeBudget.code(),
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
    // Read back as plain JSON, the same bytes are the golden's structure.
    let emitted: serde_json::Value = serde_json::from_str(&emitted).unwrap();
    let golden: serde_json::Value = serde_json::from_str(GOLDEN_MAP).unwrap();
    assert_eq!(emitted, golden);
}

/// Every catalog row's user-visible text matches the stock producer's, in the
/// declared order. Captured from a stock `overtruss-rust map` bundle, this
/// pins the strings the shared pages render so a mechanical move or a
/// visibility rewrite cannot silently change reported guidance.
#[derive(serde::Serialize)]
struct CatalogText<'a> {
    code: &'a str,
    title: &'a str,
    rule: &'a str,
    fix: &'a str,
}

#[test]
fn every_catalog_row_matches_the_stock_text() {
    let rows: Vec<CatalogText> = Truss::ALL
        .into_iter()
        .map(|truss| CatalogText {
            code: truss.code(),
            title: truss.title(),
            rule: truss.rule(),
            fix: truss.fix(),
        })
        .collect();
    let emitted = serde_json::to_string_pretty(&rows).unwrap();
    assert_eq!(format!("{emitted}\n"), GOLDEN_CATALOG);
}
