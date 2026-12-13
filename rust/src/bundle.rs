//! Projects one audit onto the artifacts every language's CLI shares: the
//! `truss-result/v1` result, assembled by the core crate, the
//! `overtruss/map/v1` bundle the pages read
//! (`truss/schema/map-v1.schema.json`), and the text inventory.

use crate::baseline;
use crate::catalog::Finding;
use crate::facts::Facts;
use crate::map::{
    Bundle, Edge, Entry, EntryAllowance, File, Noun, Occurrence, Totals, Unit, Vocabulary,
};
use crate::result::{Metrics, Status, TrussResult};
use crate::run::{self, Run};
use std::collections::{BTreeMap, BTreeSet, HashMap, HashSet};
use std::fmt::Write;

/// Resolves a finding to the id of the unit that owns it, for site labels
/// and occurrence paths.
fn unit_of<'m>(graph: &'m Graph) -> impl for<'a> Fn(&'a Finding) -> Option<&'m str> + 'm {
    |finding| graph.unit_of(finding).map(|unit| unit.id.as_str())
}

/// A truss's recorded baseline and how the measured keys differ from it.
fn allowance_of(run: &Run) -> Option<EntryAllowance> {
    let allowance = run.allowance.as_ref()?;
    let mut entry = EntryAllowance {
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

/// The terms the pages print for the parts of a Cargo workspace.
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

/// The `truss-result/v1` artifact of an audit.
pub(crate) fn result(
    runs: &[Run],
    facts: Option<&Facts>,
    version: &str,
    metrics: &Metrics,
) -> TrussResult {
    let graph = Graph::of(facts);
    run::result(runs, unit_of(&graph), "overtruss-rust", version, metrics)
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
    let result = run::result(runs, unit_of(&graph), "overtruss-rust", version, metrics);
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
        schema: Bundle::SCHEMA,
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
                    allowance: allowance_of(run),
                }
            })
            .collect(),
        result,
        occurrences,
        units: graph.units.into_values().collect(),
        coverage_note: "overtruss-rust does not read a coverage profile yet",
        run: None,
    }
}

/// The text inventory of an audit, laid out like the Go CLI's.
pub(crate) fn inventory(root: &str, runs: &[Run], facts: Option<&Facts>) -> String {
    let graph = Graph::of(facts);
    let excluded: Vec<_> = runs.iter().filter(|run| run.excluded.is_some()).collect();
    let runs: Vec<_> = runs.iter().filter(|run| run.excluded.is_none()).collect();
    let unit_of = unit_of(&graph);
    let outcomes: Vec<_> = runs.iter().map(|run| run::outcome(run, &unit_of)).collect();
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
