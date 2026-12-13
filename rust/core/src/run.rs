//! One truss's run and the `truss-result/v1` its outcomes assemble into, the
//! artifact shape fixed by `truss/schema/truss-result-v1.schema.json`. Every
//! producer assembles the same record, so the gate, the planner and the map
//! read its findings without an adapter.

use crate::baseline::Allowance;
use crate::catalog::{Finding, Truss};
use crate::result::{
    Exclusion, Kind, Metrics, Outcome, Point, Producer, RatchetBaseline, Scope, Site, Status,
    TrussResult,
};
use serde::Serialize;
use std::collections::{BTreeMap, BTreeSet};

/// One truss and what its check concluded: findings, or why it did not run.
pub struct Run {
    pub truss: Truss,
    pub outcome: Result<Vec<Finding>, String>,
    /// The truss's baseline, when the workspace records one.
    pub allowance: Option<Allowance>,
    /// Why the truss does not apply to this workspace, when it does not.
    /// Such a truss stays in the catalog, has no outcome, and is listed as
    /// excluded with this reason.
    pub excluded: Option<String>,
}

impl Run {
    /// A truss with a recorded baseline is a ratchet; any other is observed.
    pub fn mode(&self) -> Mode {
        if self.allowance.is_some() {
            Mode::Ratchet
        } else {
            Mode::Observe
        }
    }
}

/// How a truss is enforced. An audit reports and never blocks; `check`
/// holds a truss with a recorded baseline to its ratchet, where only the
/// keys above their rows fail, and reports every finding of a truss
/// without one, failing on them.
#[derive(Copy, Clone, Serialize)]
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
/// site, or why the check could not run. `unit_of` resolves a finding to the
/// id of the unit that owns it, in the producer's own terms; the ids live in
/// the producer's graph, which outlives the call. A finding of no unit
/// belongs to no site.
pub fn outcome<'m>(run: &Run, unit_of: impl for<'a> Fn(&'a Finding) -> Option<&'m str>) -> Outcome {
    let truss_code = run.truss.code();
    let findings = match &run.outcome {
        Ok(findings) => findings,
        Err(reason) => {
            return Outcome {
                truss_code: truss_code.to_owned(),
                status: Status::NotRun,
                existing_count: 0,
                sites: Vec::new(),
                detail: reason.clone(),
                ratchet_baseline: None,
            };
        }
    };
    let mut sites: BTreeMap<&str, (usize, BTreeSet<&str>)> = BTreeMap::new();
    for finding in findings {
        if let Some(label) = unit_of(finding) {
            let site = sites.entry(label).or_default();
            site.0 += 1;
            site.1.extend(finding.file.as_deref());
        }
    }
    Outcome {
        truss_code: truss_code.to_owned(),
        status: if findings.is_empty() {
            Status::Pass
        } else {
            Status::Violation
        },
        existing_count: findings.len(),
        sites: sites
            .into_iter()
            .map(|(label, (count, files))| Site {
                label: label.to_owned(),
                count,
                files: files.into_iter().map(str::to_owned).collect(),
            })
            .collect(),
        detail: String::new(),
        // An audit counts all of a ratchet's debt, as the Go CLI's does, and
        // says which baseline it read.
        ratchet_baseline: run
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
            }),
    }
}

/// The `truss-result/v1` artifact of an audit over `runs`. `tool` names the
/// producing binary, in the artifact's `producer` field.
pub fn result<'m>(
    runs: &[Run],
    unit_of: impl for<'a> Fn(&'a Finding) -> Option<&'m str>,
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
