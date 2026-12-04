//! Projects one audit onto the artifacts every language's CLI shares: the
//! `truss-result/v1` result, the `overtruss/map/v1` bundle the pages read
//! (`truss/schema/map-v1.schema.json`), and the text inventory.

use crate::baseline::{self, Allowance};
use crate::catalog::{Finding, Truss};
use crate::facts::Facts;
use crate::result::{
    Exclusion, Kind, Metrics, Outcome, Point, Producer, RatchetBaseline, Scope, Site, Status,
    TrussResult,
};
use serde::Serialize;
use std::collections::{BTreeMap, BTreeSet, HashMap, HashSet};
use std::fmt::Write;

/// One truss and what its check concluded: findings, or why it did not run.
pub(crate) struct Run {
    pub(crate) truss: Truss,
    pub(crate) outcome: Result<Vec<Finding>, String>,
    /// The truss's baseline, when the workspace records one.
    pub(crate) allowance: Option<Allowance>,
    /// Why the truss does not apply to this workspace, when it does not.
    /// Such a truss stays in the catalog, has no outcome, and is listed as
    /// excluded with this reason.
    pub(crate) excluded: Option<String>,
}

impl Run {
    /// A truss with a recorded baseline is a ratchet; any other is observed.
    fn mode(&self) -> Mode {
        if self.allowance.is_some() {
            Mode::Ratchet
        } else {
            Mode::Observe
        }
    }
}

/// How a truss is enforced. An audit reports and never blocks; `check`
/// holds a ratchet to its baseline.
#[derive(Copy, Clone, Serialize)]
#[serde(rename_all = "kebab-case")]
enum Mode {
    Observe,
    Ratchet,
}

impl Mode {
    fn name(self) -> &'static str {
        match self {
            Self::Observe => "observe",
            Self::Ratchet => "ratchet",
        }
    }
}

/// A truss's recorded baseline and how the measured keys differ from it.
#[derive(Serialize)]
struct EntryAllowance {
    path: String,
    #[serde(skip_serializing_if = "Option::is_none")]
    allowed: Option<usize>,
    #[serde(skip_serializing_if = "Vec::is_empty")]
    growth: Vec<String>,
    #[serde(skip_serializing_if = "Vec::is_empty")]
    stale: Vec<String>,
    #[serde(skip_serializing_if = "Option::is_none")]
    error: Option<String>,
}

impl EntryAllowance {
    fn of(run: &Run) -> Option<Self> {
        let allowance = run.allowance.as_ref()?;
        let mut entry = Self {
            path: allowance.path.clone(),
            allowed: None,
            growth: Vec::new(),
            stale: Vec::new(),
            error: None,
        };
        match (&allowance.baseline, &run.outcome) {
            (Err(error), _) => entry.error = Some(error.clone()),
            (Ok(recorded), Ok(findings)) => {
                let counts = baseline::counts(findings);
                entry.allowed = Some(recorded.total());
                entry.growth = recorded.grown(&counts);
                entry.stale = recorded.stale(&counts);
            }
            (Ok(recorded), Err(_)) => entry.allowed = Some(recorded.total()),
        }
        Some(entry)
    }
}

#[derive(Serialize)]
struct Noun {
    singular: &'static str,
    plural: &'static str,
}

#[derive(Serialize)]
struct Edge {
    singular: &'static str,
    plural: &'static str,
    outgoing: &'static str,
    incoming: &'static str,
}

/// The terms the pages print for the parts of a Cargo workspace.
#[derive(Serialize)]
struct Vocabulary {
    language: &'static str,
    unit: Noun,
    group: Noun,
    edge: Edge,
}

const VOCABULARY: Vocabulary = Vocabulary {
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
};

#[derive(Serialize)]
struct Totals {
    files: usize,
    lines: usize,
}

#[derive(Serialize)]
struct Entry {
    code: &'static str,
    family: &'static str,
    title: &'static str,
    rule: &'static str,
    fix: &'static str,
    mode: Mode,
    points: [Point; 0],
    control: &'static str,
    #[serde(skip_serializing_if = "Option::is_none")]
    allowance: Option<EntryAllowance>,
}

#[derive(Serialize)]
struct Occurrence {
    truss_code: &'static str,
    path: String,
    text: String,
}

#[derive(Serialize)]
struct File {
    path: String,
    lines: usize,
}

/// A module that is the root of a file. Modules declared inline belong to
/// the nearest ancestor that is one.
#[derive(Serialize)]
struct Unit {
    id: String,
    group: String,
    depends_on: BTreeSet<String>,
    files: Vec<File>,
}

#[derive(Serialize)]
pub(crate) struct Bundle {
    schema: &'static str,
    language: &'static str,
    project: String,
    registry: &'static str,
    vocabulary: Vocabulary,
    totals: Totals,
    catalog: Vec<Entry>,
    result: TrussResult,
    occurrences: Vec<Occurrence>,
    units: Vec<Unit>,
    coverage_note: &'static str,
}

/// The production units of a workspace and which unit owns each module.
struct Graph {
    units: BTreeMap<String, Unit>,
    /// The owning unit of each module path; absent for test-only modules.
    owners: HashMap<String, String>,
    totals: Totals,
}

impl Graph {
    fn of(facts: Option<&Facts>) -> Self {
        let mut graph = Self {
            units: BTreeMap::new(),
            owners: HashMap::new(),
            totals: Totals { files: 0, lines: 0 },
        };
        let Some(facts) = facts else {
            return graph;
        };
        let owner = |mut index: usize| {
            if facts.modules[index].test_only {
                return None;
            }
            while facts.modules[index].file.is_none() {
                index = facts.modules[index].parent?.0;
            }
            Some(index)
        };
        let mut seen = HashSet::new();
        for (index, module) in facts.modules.iter().enumerate() {
            let file = module.file.as_ref().filter(|file| seen.insert(*file));
            if file.is_some() {
                graph.totals.files += 1;
                graph.totals.lines += module.lines;
            }
            let Some(owned_by) = owner(index).map(|owner| &facts.modules[owner]) else {
                continue;
            };
            graph
                .owners
                .entry(module.path.clone())
                .or_insert_with(|| owned_by.path.clone());
            let (Some(path), true) = (file, owner(index) == Some(index)) else {
                continue;
            };
            let group = module.path.split("::").next().unwrap_or_default();
            let unit = graph.units.entry(module.path.clone()).or_insert(Unit {
                id: module.path.clone(),
                group: group.to_owned(),
                depends_on: BTreeSet::new(),
                files: Vec::new(),
            });
            unit.files.push(File {
                path: path.clone(),
                lines: module.lines,
            });
        }
        for edge in facts.uses.iter().filter(|edge| !edge.test) {
            let (Some(from), Some(to)) = (owner(edge.from.0), owner(edge.to.0)) else {
                continue;
            };
            let (from, to) = (&facts.modules[from].path, &facts.modules[to].path);
            if from == to || !graph.units.contains_key(to) {
                continue;
            }
            if let Some(unit) = graph.units.get_mut(from) {
                unit.depends_on.insert(to.clone());
            }
        }
        graph
    }

    fn unit_of(&self, finding: &Finding) -> Option<&Unit> {
        let owner = self.owners.get(finding.module.as_ref()?)?;
        self.units.get(owner)
    }
}

fn outcome(run: &Run, graph: &Graph) -> Outcome {
    let truss_code = run.truss.code();
    let findings = match &run.outcome {
        Ok(findings) => findings,
        Err(reason) => {
            return Outcome {
                truss_code,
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
        if let Some(unit) = graph.unit_of(finding) {
            let site = sites.entry(&unit.id).or_default();
            site.0 += 1;
            site.1.extend(finding.file.as_deref());
        }
    }
    Outcome {
        truss_code,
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

fn result_over(runs: &[Run], graph: &Graph, version: &str, metrics: &Metrics) -> TrussResult {
    TrussResult {
        schema: TrussResult::SCHEMA,
        point: Point::Nightly,
        kind: Kind::Audit,
        scope: Scope { whole: true },
        producer: Producer {
            tool: "overtruss-rust",
            version: version.to_owned(),
        },
        outcomes: runs
            .iter()
            .filter(|run| run.excluded.is_none())
            .map(|run| outcome(run, graph))
            .collect(),
        excluded: runs
            .iter()
            .filter_map(|run| {
                Some(Exclusion {
                    truss_code: run.truss.code(),
                    reason: run.excluded.clone()?,
                })
            })
            .collect(),
        metrics: metrics.clone(),
    }
}

/// The `truss-result/v1` artifact of an audit.
pub(crate) fn result(
    runs: &[Run],
    facts: Option<&Facts>,
    version: &str,
    metrics: &Metrics,
) -> TrussResult {
    result_over(runs, &Graph::of(facts), version, metrics)
}

/// The `overtruss/map/v1` bundle of an audit.
pub(crate) fn bundle(
    project: &str,
    runs: &[Run],
    facts: Option<&Facts>,
    version: &str,
    metrics: &Metrics,
) -> Bundle {
    let graph = Graph::of(facts);
    let result = result_over(runs, &graph, version, metrics);
    let mut occurrences = Vec::new();
    for run in runs {
        for finding in run.outcome.iter().flatten() {
            let path = finding.file.clone().or_else(|| {
                let unit = graph.unit_of(finding)?;
                Some(unit.files.first()?.path.clone())
            });
            occurrences.push(Occurrence {
                truss_code: run.truss.code(),
                path: path.unwrap_or_else(|| "Cargo.toml".to_owned()),
                text: finding.text.clone(),
            });
        }
    }
    Bundle {
        schema: "overtruss/map/v1",
        language: "rust",
        project: project.to_owned(),
        registry: "built-in catalog",
        vocabulary: VOCABULARY,
        totals: graph.totals,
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
                    control: truss.control(),
                    allowance: EntryAllowance::of(run),
                }
            })
            .collect(),
        result,
        occurrences,
        units: graph.units.into_values().collect(),
        coverage_note: "overtruss-rust does not read a coverage profile yet",
    }
}

/// The text inventory of an audit, laid out like the Go CLI's.
pub(crate) fn inventory(root: &str, runs: &[Run], facts: Option<&Facts>) -> String {
    let graph = Graph::of(facts);
    let excluded: Vec<_> = runs.iter().filter(|run| run.excluded.is_some()).collect();
    let runs: Vec<_> = runs.iter().filter(|run| run.excluded.is_none()).collect();
    let outcomes: Vec<_> = runs.iter().map(|run| outcome(run, &graph)).collect();
    let count = |status| outcomes.iter().filter(|o| o.status == status).count();
    let mut out = String::new();
    let _ = writeln!(out, "truss audit: {root}");
    let _ = writeln!(out, "  registry  built-in catalog, {} trusses", runs.len());
    let _ = writeln!(out, "  scope     whole workspace");
    let _ = writeln!(
        out,
        "  result    {} audited: {} with findings, {} clean, {} not run; {} not available here",
        runs.len(),
        count(Status::Violation),
        count(Status::Pass),
        count(Status::NotRun),
        excluded.len()
    );
    let width = runs
        .iter()
        .map(|run| run.truss.code().len())
        .max()
        .unwrap_or(0);
    let mut found: Vec<_> = runs
        .iter()
        .zip(&outcomes)
        .filter(|(_, outcome)| outcome.status == Status::Violation)
        .collect();
    found.sort_by_key(|(_, outcome)| std::cmp::Reverse(outcome.existing_count));
    if !found.is_empty() {
        let _ = writeln!(
            out,
            "\nFINDINGS (mode is how the registry enforces the rule)"
        );
        let _ = writeln!(
            out,
            "  {:<26}  {:<width$} {:<8} RULE",
            "COUNT", "TRUSS", "MODE"
        );
    }
    for (run, outcome) in found {
        let _ = writeln!(
            out,
            "  {:<26}  {:<width$} {:<8} {}",
            outcome.existing_count,
            outcome.truss_code,
            run.mode().name(),
            run.truss.title()
        );
        let sites: Vec<_> = outcome
            .sites
            .iter()
            .map(|site| format!("{} {}", site.label, site.count))
            .collect();
        if !sites.is_empty() {
            let _ = writeln!(out, "            where: {}", sites.join(", "));
        }
        if let Some(first) = run.outcome.iter().flatten().next() {
            let _ = writeln!(out, "            e.g.:  {first}");
        }
    }
    if count(Status::NotRun) > 0 {
        let _ = writeln!(out, "\nNOT RUN");
    }
    for outcome in outcomes.iter().filter(|o| o.status == Status::NotRun) {
        let _ = writeln!(out, "  {:<width$} {}", outcome.truss_code, outcome.detail);
    }
    if !excluded.is_empty() {
        let _ = writeln!(
            out,
            "\nNOT AVAILABLE HERE ({}): left out of this audit, each for the reason given",
            excluded.len()
        );
    }
    for run in excluded {
        let reason = run.excluded.as_deref().unwrap_or_default();
        let _ = writeln!(out, "  {:<width$} {reason}", run.truss.code());
    }
    out
}
