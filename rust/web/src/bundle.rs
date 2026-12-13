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
    Bundle, Edge, Entry, EntryAllowance, File, MapRun, Noun, Occurrence, Totals, Unit, Vocabulary,
};
use overtruss_core::result::Metrics;
use std::collections::{BTreeMap, BTreeSet};
use std::path::Path;
use std::process::Command;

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
        singular: "dependency",
        plural: "dependencies",
        outgoing: "Depends on",
        incoming: "Used by",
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

/// Normalize a POSIX-style relative path without touching the filesystem.
fn normalize_rel(base_dir: &str, spec: &str) -> String {
    let mut parts: Vec<&str> = if base_dir == "." || base_dir.is_empty() {
        Vec::new()
    } else {
        base_dir.split('/').filter(|p| !p.is_empty()).collect()
    };
    for seg in spec.split('/') {
        match seg {
            "" | "." => {}
            ".." => {
                parts.pop();
            }
            other => parts.push(other),
        }
    }
    parts.join("/")
}

/// Extract relative specifiers from CSS `@import "..."` and JS/TS/Astro
/// `import ... from "..."` / `import "..."` statements.
fn relative_imports(source: &str) -> Vec<String> {
    let mut out = Vec::new();
    for line in source.lines() {
        let trimmed = line.trim();
        let rest = if let Some(r) = trimmed.strip_prefix("@import") {
            r.trim_start()
        } else if trimmed.starts_with("import ") || trimmed.starts_with("export ") {
            if let Some((_, after_from)) = trimmed.split_once(" from ") {
                after_from.trim_start()
            } else if let Some(r) = trimmed.strip_prefix("import ") {
                r.trim_start()
            } else {
                continue;
            }
        } else {
            continue;
        };
        let rest = rest
            .strip_prefix("url(")
            .map(str::trim_start)
            .unwrap_or(rest);
        let quote = match rest.as_bytes().first() {
            Some(b'"') => '"',
            Some(b'\'') => '\'',
            _ => continue,
        };
        let inner = &rest[1..];
        if let Some(end) = inner.find(quote) {
            let spec = &inner[..end];
            if spec.starts_with('.') {
                out.push(spec.to_owned());
            }
        }
    }
    out
}

/// The bundle's units: one per measured file, grouped by its directory,
/// with resolved relative import edges between audited files.
fn units(root: &Path, measured: &BTreeMap<String, usize>) -> Vec<Unit> {
    measured
        .iter()
        .map(|(path, lines)| {
            let mut depends_on = BTreeSet::new();
            let base_dir = directory_of(path);
            if let Ok(source) = std::fs::read_to_string(root.join(path)) {
                for spec in relative_imports(&source) {
                    let normalized = normalize_rel(&base_dir, &spec);
                    for candidate in [
                        normalized.clone(),
                        format!("{normalized}.ts"),
                        format!("{normalized}.tsx"),
                        format!("{normalized}.js"),
                        format!("{normalized}.jsx"),
                        format!("{normalized}.astro"),
                        format!("{normalized}.css"),
                    ] {
                        if candidate != *path && measured.contains_key(&candidate) {
                            depends_on.insert(candidate);
                            break;
                        }
                    }
                }
            }
            Unit {
                id: path.clone(),
                group: base_dir,
                depends_on,
                files: vec![File {
                    path: path.clone(),
                    lines: *lines,
                }],
            }
        })
        .collect()
}

struct GitMeta {
    head_commit: String,
    committed: String,
    tree_dirty: bool,
}

fn git_meta(root: &Path) -> Option<GitMeta> {
    let head = Command::new("git")
        .args(["rev-parse", "HEAD"])
        .current_dir(root)
        .output()
        .ok()
        .filter(|o| o.status.success())
        .map(|o| String::from_utf8_lossy(&o.stdout).trim().to_owned())
        .filter(|s| !s.is_empty())?;
    let committed = Command::new("git")
        .args(["show", "-s", "--format=%cI", "HEAD"])
        .current_dir(root)
        .output()
        .ok()
        .filter(|o| o.status.success())
        .map(|o| String::from_utf8_lossy(&o.stdout).trim().to_owned())
        .filter(|s| !s.is_empty())?;
    let tree_dirty = Command::new("git")
        .args(["status", "--porcelain"])
        .current_dir(root)
        .output()
        .ok()
        .filter(|o| o.status.success())
        .map(|o| !String::from_utf8_lossy(&o.stdout).trim().is_empty())
        .unwrap_or(false);
    Some(GitMeta {
        head_commit: head,
        committed,
        tree_dirty,
    })
}

/// The `overtruss/map/v1` bundle of an audit: the same runs and result the
/// audit emits, the catalog with each ratchet's recorded allowance, one
/// occurrence per finding, and one unit per measured file.
pub(crate) fn bundle(
    root: &Path,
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
    let mut result = crate::audit::result(runs, skipped, version, metrics);
    let run = if let Some(git) = git_meta(root) {
        result.head_commit = Some(git.head_commit);
        result.tree_dirty = Some(git.tree_dirty);
        Some(MapRun {
            family: None,
            committed: Some(git.committed),
        })
    } else {
        None
    };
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
        result,
        occurrences,
        units: units(root, measured),
        coverage_note: "overtruss-web does not read a coverage profile yet",
        run,
    }
}
