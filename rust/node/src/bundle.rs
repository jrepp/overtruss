//! The `overtruss/map/v1` bundle the shared map pages read, in the shape fixed
//! by `truss/schema/map-v1.schema.json`. This module stays pure (no fs, clock,
//! or process effects) so it belongs in the `rules` layer alongside `checks`.

use crate::catalog::Truss;
use crate::checks::is_non_prod;
use crate::config::CONFIG_NAME;
use crate::tree::{Tree, directory};
use overtruss_core::map::{
    Bundle, Edge, Entry, File, MapRun, Noun, Occurrence, Totals, Unit, Vocabulary,
};
use overtruss_core::result::TrussResult;
use overtruss_core::run::Run;
use serde::Serialize;
use std::collections::{BTreeMap, BTreeSet};

#[derive(Serialize)]
pub struct ContractBundle {
    pub schema: &'static str,
    pub observations: Vec<ContractObservation>,
}

#[derive(Serialize)]
pub struct ContractObservation {
    pub language: &'static str,
    pub file: String,
    pub line: u32,
    #[serde(skip_serializing_if = "Option::is_none")]
    pub service: Option<String>,
    pub transport: String,
    pub method: String,
    pub path: String,
    #[serde(skip_serializing_if = "std::ops::Not::not")]
    pub dynamic: bool,
}

/// Extracts `overtruss/api-contract/v1` caller observations from the tree,
/// skipping test, spec, and storybook files.
pub fn contract_observations(tree: &Tree, service: Option<&str>) -> ContractBundle {
    let svc = service
        .map(str::trim)
        .filter(|s| !s.is_empty())
        .map(str::to_owned);
    let mut observations = Vec::new();
    for (file, facts) in &tree.files {
        if is_non_prod(file) {
            continue;
        }
        let language = if file.ends_with(".js")
            || file.ends_with(".mjs")
            || file.ends_with(".cjs")
            || file.ends_with(".jsx")
        {
            "javascript"
        } else {
            "typescript"
        };
        for call in &facts.boundary_calls {
            observations.push(ContractObservation {
                language,
                file: file.clone(),
                line: call.line,
                service: svc.clone(),
                transport: call.transport.clone(),
                method: call.method.clone(),
                path: call.path.clone(),
                dynamic: call.dynamic,
            });
        }
    }
    ContractBundle {
        schema: "overtruss/api-contract/v1",
        observations,
    }
}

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

/// Builds the `overtruss/map/v1` bundle from the loaded tree, audited runs,
/// `truss-result/v1` artifact, and optional git commit timestamp.
pub fn build(
    project: &str,
    tree: &Tree,
    runs: &[Run<Truss>],
    result: TrussResult,
    committed: Option<String>,
) -> Bundle {
    let mut occurrences = Vec::new();
    for run in runs {
        if run.excluded.is_none() && run.error.is_none() {
            for finding in &run.findings {
                occurrences.push(Occurrence {
                    truss_code: run.truss.code(),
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
    let catalog = runs.iter().map(Entry::from_run).collect();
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
