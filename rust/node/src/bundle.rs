//! The `overtruss/map/v1` bundle the shared map pages read, in the shape fixed
//! by `truss/schema/map-v1.schema.json`. This module stays pure (no fs, clock,
//! or process effects) so it belongs in the `rules` layer alongside `checks`.

use crate::catalog::Truss;
use crate::config::CONFIG_NAME;
use crate::tree::{Tree, directory};
use overtruss_core::baseline::{self, Baseline};
use overtruss_core::catalog::Finding;
use overtruss_core::map::{
    Bundle, Edge, Entry, EntryAllowance, File, MapRun, Noun, Occurrence, Totals, Unit, Vocabulary,
};
use overtruss_core::result::TrussResult;
use overtruss_core::run::Mode;
use std::collections::{BTreeMap, BTreeSet};

const VOCABULARY: Vocabulary = Vocabulary {
    language: "javascript",
    unit: Noun {
        singular: "directory",
        plural: "directories",
    },
    group: Noun {
        singular: "area",
        plural: "areas",
    },
    edge: Edge {
        singular: "import",
        plural: "imports",
        outgoing: "Imports",
        incoming: "Imported by",
    },
};

const CONTROL: &str = "module-facts";

/// One audited truss row handed to the bundle builder.
pub struct AuditedRow {
    pub truss: Truss,
    pub findings: Result<Vec<Finding>, String>,
    pub baseline: Option<Result<Baseline, String>>,
}

impl AuditedRow {
    fn mode(&self) -> Mode {
        if self.baseline.is_some() {
            Mode::Ratchet
        } else {
            Mode::Observe
        }
    }

    fn allowance(&self) -> Option<EntryAllowance> {
        let recorded = self.baseline.as_ref()?;
        let path = baseline::path(self.truss.code());
        let mut entry = EntryAllowance {
            path,
            allowed: None,
            growth: Vec::new(),
            stale: Vec::new(),
            error: None,
        };
        match (recorded, &self.findings) {
            (Err(error), _) => entry.error = Some(error.clone()),
            (Ok(base), Ok(findings)) => {
                let counts = baseline::counts(findings);
                entry.allowed = Some(base.total());
                entry.growth = base.grown(&counts);
                entry.stale = base.stale(&counts);
            }
            (Ok(base), Err(_)) => entry.allowed = Some(base.total()),
        }
        Some(entry)
    }
}

/// Builds the `overtruss/map/v1` bundle from the loaded tree, audited rows,
/// `truss-result/v1` artifact, and optional git commit timestamp.
pub fn build(
    project: &str,
    tree: &Tree,
    rows: &[AuditedRow],
    result: TrussResult,
    committed: Option<String>,
) -> Bundle {
    let mut occurrences = Vec::new();
    for row in rows {
        if let Ok(findings) = &row.findings {
            for finding in findings {
                occurrences.push(Occurrence {
                    truss_code: row.truss.code(),
                    path: finding
                        .file
                        .clone()
                        .unwrap_or_else(|| CONFIG_NAME.to_owned()),
                    text: finding.text.clone(),
                });
            }
        }
    }
    let mut by_dir: BTreeMap<String, (Vec<File>, BTreeSet<String>)> = BTreeMap::new();
    for (path, facts) in &tree.files {
        let dir = directory(path).to_owned();
        let entry = by_dir.entry(dir.clone()).or_default();
        entry.0.push(File {
            path: path.clone(),
            lines: facts.lines,
        });
        for edge in tree.edges.get(path).into_iter().flatten() {
            let target_dir = directory(&edge.target).to_owned();
            if target_dir != dir {
                entry.1.insert(target_dir);
            }
        }
    }
    let units: Vec<Unit> = by_dir
        .into_iter()
        .map(|(dir, (files, depends_on))| {
            let group = dir.split('/').next().unwrap_or(".").to_owned();
            Unit {
                id: dir,
                group,
                depends_on,
                files,
            }
        })
        .collect();
    let total_lines: usize = tree.files.values().map(|f| f.lines).sum();
    let run = committed.map(|committed| MapRun {
        family: None,
        committed: Some(committed),
    });
    let catalog = Truss::ALL
        .iter()
        .map(|&truss| {
            let row = rows.iter().find(|r| r.truss == truss);
            Entry {
                code: truss.code(),
                family: truss.family(),
                title: truss.title(),
                rule: truss.rule(),
                fix: truss.fix(),
                mode: row.map_or(Mode::Observe, AuditedRow::mode),
                points: [],
                control: CONTROL,
                allowance: row.and_then(AuditedRow::allowance),
            }
        })
        .collect();
    Bundle {
        schema: Bundle::SCHEMA,
        language: "javascript",
        project: project.to_owned(),
        registry: "built-in catalog",
        vocabulary: VOCABULARY,
        totals: Totals {
            files: tree.files.len(),
            lines: total_lines,
        },
        catalog,
        result,
        occurrences,
        units,
        coverage_note: "overtruss-node does not read a coverage profile yet",
        run,
    }
}
