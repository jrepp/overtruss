//! The `overtruss/map/v1` bundle the shared pages read, in the shape fixed
//! by `truss/schema/map-v1.schema.json`: the audit's own result, catalog and
//! occurrences. The unit is the audited file, which is where findings live;
//! its directory is the group. The scanners resolve no imports, so the
//! graph holds no edges, and the edge nouns say so where the schema
//! requires them.

use crate::audit::Run;
use crate::config::CONFIG_NAME;
use overtruss_core::baseline;
use overtruss_core::map::{
    Bundle, Edge, Entry, EntryAllowance, File, Noun, Occurrence, Totals, Unit, Vocabulary,
};
use overtruss_core::result::Metrics;
use std::collections::{BTreeMap, BTreeSet};

/// The terms the pages print for the parts of an audit root, in the audit's
/// own words.
const VOCABULARY: Vocabulary = Vocabulary {
    language: "css",
    unit: Noun {
        singular: "file",
        plural: "files",
    },
    group: Noun {
        singular: "directory",
        plural: "directories",
    },
    edge: Edge {
        singular: "none (no dependency graph)",
        plural: "none (no dependency graph)",
        outgoing: "None (no dependency graph)",
        incoming: "None (no dependency graph)",
    },
};

/// The mechanism behind every truss, for display: the css measurement the
/// audit's metrics record.
const CONTROL: &str = "css";

/// A truss's recorded baseline and how the measured keys differ from it. A
/// run that could not run says only what the baseline allows: its partial
/// count would misstate the difference.
fn allowance_of(run: &Run) -> Option<EntryAllowance> {
    let allowance = run.allowance.as_ref()?;
    let mut entry = EntryAllowance {
        path: allowance.path.clone(),
        allowed: None,
        growth: Vec::new(),
        stale: Vec::new(),
        error: None,
    };
    let counts = baseline::counts(&run.findings);
    match (&allowance.baseline, &run.error) {
        (Err(error), _) => entry.error = Some(error.clone()),
        (Ok(recorded), None) => {
            entry.allowed = Some(recorded.total());
            entry.growth = recorded.grown(&counts);
            entry.stale = recorded.stale(&counts);
        }
        (Ok(recorded), Some(_)) => entry.allowed = Some(recorded.total()),
    }
    Some(entry)
}

/// The directory that holds a path, the label a result site carries: "."
/// for a root-level file.
fn directory_of(path: &str) -> String {
    match path.rsplit_once('/') {
        Some((directory, _)) => directory.to_owned(),
        None => ".".to_owned(),
    }
}

/// The bundle's units: one per measured file, grouped by its directory,
/// with no edges.
fn units(measured: &BTreeMap<String, usize>) -> Vec<Unit> {
    measured
        .iter()
        .map(|(path, lines)| Unit {
            id: path.clone(),
            group: directory_of(path),
            depends_on: BTreeSet::new(),
            files: vec![File {
                path: path.clone(),
                lines: *lines,
            }],
        })
        .collect()
}

/// The `overtruss/map/v1` bundle of an audit: the same runs and result the
/// audit emits, the catalog with each ratchet's recorded allowance, one
/// occurrence per finding, and one unit per measured file.
pub(crate) fn bundle(
    project: &str,
    runs: &[Run],
    skipped: &[String],
    measured: &BTreeMap<String, usize>,
    version: &str,
    metrics: &Metrics,
) -> Bundle {
    let mut occurrences = Vec::new();
    for run in runs {
        for finding in &run.findings {
            occurrences.push(Occurrence {
                truss_code: run.truss.code(),
                // Every web finding names its file; the config is the
                // audit root's anchor when one somehow does not.
                path: finding
                    .file
                    .clone()
                    .unwrap_or_else(|| CONFIG_NAME.to_owned()),
                text: finding.text.clone(),
            });
        }
    }
    Bundle {
        schema: Bundle::SCHEMA,
        language: "css",
        project: project.to_owned(),
        registry: "built-in catalog",
        vocabulary: VOCABULARY,
        totals: Totals {
            files: measured.len(),
            lines: measured.values().sum(),
        },
        catalog: runs
            .iter()
            .map(|run| {
                let truss = run.truss;
                Entry {
                    code: truss.code(),
                    family: truss.family(),
                    title: truss.title(),
                    rule: truss.rule(),
                    fix: truss.fix(),
                    mode: run.mode(),
                    points: [],
                    control: CONTROL,
                    allowance: allowance_of(run),
                }
            })
            .collect(),
        result: crate::audit::result(runs, skipped, version, metrics),
        occurrences,
        units: units(measured),
        coverage_note: "overtruss-web does not read a coverage profile yet",
    }
}
