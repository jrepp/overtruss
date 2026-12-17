//! One truss's run and the `truss-result/v1` its outcomes assemble into, the
//! artifact shape fixed by `truss/schema/truss-result-v1.schema.json`. Every
//! producer assembles the same record, so the gate, the planner and the map
//! read its findings without an adapter.

use crate::baseline::Allowance;
use crate::catalog::{Finding, TrussSpec};
use crate::result::{
    Exclusion, Kind, Metrics, Outcome, Point, Producer, RatchetBaseline, Scope, Site, Status,
    TrussResult,
};
use serde::Serialize;
use std::collections::{BTreeMap, BTreeSet};

/// One truss and what its check concluded: findings, optional completion
/// failure (supporting both whole-check and partial-scan errors), baseline
/// allowance, or exclusion reason.
pub struct Run<T> {
    pub truss: T,
    pub findings: Vec<Finding>,
    /// Why the check could not run over the whole target, when it could not.
    /// Any findings gathered before or beside the error remain visible.
    pub error: Option<String>,
    /// Optional configuration key the check needs when the project gave none.
    /// Leaves the outcome `not_run` without failing the audit.
    pub needs_config: Option<String>,
    /// The truss's baseline, when the project records one.
    pub allowance: Option<Allowance>,
    /// Why the truss does not apply here, when it does not. Such a truss stays
    /// in the catalog, has no outcome, and is listed as excluded.
    pub excluded: Option<String>,
}

impl<T> Run<T> {
    /// Builds a run from a fallible check result.
    pub fn from_result(
        truss: T,
        outcome: Result<Vec<Finding>, String>,
        allowance: Option<Allowance>,
    ) -> Self {
        match outcome {
            Ok(findings) => Self {
                truss,
                findings,
                error: None,
                needs_config: None,
                allowance,
                excluded: None,
            },
            Err(reason) => Self {
                truss,
                findings: Vec::new(),
                error: Some(reason),
                needs_config: None,
                allowance,
                excluded: None,
            },
        }
    }

    /// Builds a run for a truss that does not apply to the target project.
    pub fn excluded(truss: T, reason: String) -> Self {
        Self {
            truss,
            findings: Vec::new(),
            error: None,
            needs_config: None,
            allowance: None,
            excluded: Some(reason),
        }
    }

    /// A truss with a recorded baseline is a ratchet; any other is observed.
    pub fn mode(&self) -> Mode {
        if self.allowance.is_some() {
            Mode::Ratchet
        } else {
            Mode::Observe
        }
    }

    pub fn has_error(&self) -> bool {
        self.error.is_some()
    }
}

/// How a truss is enforced in standalone native runs.
#[derive(Copy, Clone, Debug, PartialEq, Eq, Serialize)]
#[serde(rename_all = "kebab-case")]
pub enum Mode {
    Observe,
    Ratchet,
}

impl Mode {
    pub fn name(self) -> &'static str {
        match self {
            Self::Observe => "observe",
            Self::Ratchet => "ratchet",
        }
    }
}

/// The outcome of one run: its findings clustered by the unit that owns each
/// site, or why the check could not run.
pub fn outcome<'a, T: TrussSpec>(
    run: &'a Run<T>,
    unit_of: impl Fn(&'a Finding) -> Option<&'a str>,
) -> Outcome {
    let mut sites: BTreeMap<&str, (usize, BTreeSet<&str>)> = BTreeMap::new();
    for finding in &run.findings {
        if let Some(label) = unit_of(finding) {
            let site = sites.entry(label).or_default();
            site.0 += 1;
            site.1.extend(finding.file.as_deref());
        }
    }
    let ratchet_baseline = run
        .allowance
        .as_ref()
        .map(|allowance| match &allowance.baseline {
            Ok(recorded) => RatchetBaseline {
                entries: Some(recorded.entries()),
                error: None,
            },
            Err(error) => RatchetBaseline {
                entries: None,
                error: Some(error.clone()),
            },
        });
    Outcome {
        truss_code: run.truss.code().to_owned(),
        status: if run.error.is_some() || run.needs_config.is_some() {
            Status::NotRun
        } else if run.findings.is_empty() {
            Status::Pass
        } else {
            Status::Violation
        },
        existing_count: run.findings.len(),
        sites: sites
            .into_iter()
            .map(|(label, (count, files))| Site {
                label: label.to_owned(),
                count,
                files: files.into_iter().map(str::to_owned).collect(),
            })
            .collect(),
        detail: run.error.clone().unwrap_or_else(|| {
            run.needs_config
                .as_ref()
                .map(|key| format!("needs {key}"))
                .unwrap_or_default()
        }),
        ratchet_baseline,
    }
}

/// The `truss-result/v1` artifact of an audit over `runs`.
pub fn result<'a, T: TrussSpec>(
    runs: &'a [Run<T>],
    unit_of: impl Fn(&'a Finding) -> Option<&'a str>,
    tool: &str,
    version: &str,
    metrics: &Metrics,
) -> TrussResult {
    TrussResult {
        schema: TrussResult::SCHEMA.to_owned(),
        registry_digest: None,
        head_commit: None,
        tree_dirty: None,
        point: Point::Nightly,
        kind: Kind::Audit,
        scope: Scope { whole: true },
        producer: Producer {
            tool: tool.to_owned(),
            version: version.to_owned(),
        },
        outcomes: runs
            .iter()
            .filter(|run| run.excluded.is_none())
            .map(|run| outcome(run, &unit_of))
            .collect(),
        excluded: runs
            .iter()
            .filter_map(|run| {
                Some(Exclusion {
                    truss_code: run.truss.code().to_owned(),
                    reason: run.excluded.clone()?,
                })
            })
            .collect(),
        metrics: metrics.clone(),
    }
}
