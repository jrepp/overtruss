//! The audited Python tree: every `.py` source under the root, its AST facts,
//! its resolved internal module edges, and any `pyproject.toml` dependency
//! declarations. This module reads the file system; the rules in `checks` read
//! only what it returns.

use crate::config::{Config, PYPROJECT_NAME, under};
use crate::facts::{self, FileFacts, Import, ImportKind};
use serde::Deserialize;
use std::collections::{BTreeMap, BTreeSet};
use std::fs;
use std::path::Path;

/// Directories never read: virtual environments, caches, build artifacts and tool state.
const SKIP: [&str; 17] = [
    ".git",
    ".overtruss",
    ".venv",
    "venv",
    "__pycache__",
    ".tox",
    ".nox",
    ".mypy_cache",
    ".ruff_cache",
    ".pytest_cache",
    "build",
    "dist",
    ".eggs",
    "site-packages",
    "node_modules",
    "vendor",
    "target",
];

/// One import resolved to an audited `.py` file of the tree.
#[derive(Clone, Debug, PartialEq, Eq)]
pub struct Edge {
    pub specifier: String,
    pub target: String,
    pub line: u32,
    pub kind: ImportKind,
}

/// One declared dependency from a `pyproject.toml` manifest.
#[derive(Clone, Debug, PartialEq, Eq)]
pub struct DependencyDecl {
    /// Root-relative path to the `pyproject.toml` file.
    pub manifest: String,
    /// Table section (`project.dependencies`, `project.optional-dependencies.dev`, `dependency-groups.dev`).
    pub section: String,
    /// Normalized package name.
    pub package: String,
    /// Raw requirement string as written.
    pub raw: String,
    /// 1-based line number in `pyproject.toml`.
    pub line: u32,
    /// Why the requirement is unconstrained, when it is.
    pub unconstrained_reason: Option<String>,
}

#[derive(Debug, Default)]
pub struct Tree {
    /// Root-relative, forward-slash path to the facts of that `.py` file.
    pub files: BTreeMap<String, FileFacts>,
    /// Each file's imports that resolve to another audited `.py` file.
    pub edges: BTreeMap<String, Vec<Edge>>,
    /// Root-relative `pyproject.toml` manifests discovered in the root or workspace.
    pub manifests: Vec<String>,
    /// Dependencies declared across discovered `pyproject.toml` manifests.
    pub dependencies: Vec<DependencyDecl>,
    /// Project display name from the root `pyproject.toml`, if present.
    pub project_name: Option<String>,
    /// Files or manifests that could not be read or parsed.
    pub errors: Vec<String>,
}

/// Package search roots used to resolve absolute Python module names.
#[derive(Debug, Default)]
struct Resolver {
    /// Root-relative directories that act as Python import roots (`.` and any `src` or workspace roots).
    search_roots: BTreeSet<String>,
}

pub fn load(root: &Path, config: &Config) -> Result<Tree, String> {
    let mut paths = Vec::new();
    let mut manifests = Vec::new();
    walk(root, root, config, &mut paths, &mut manifests)
        .map_err(|error| format!("{}: {error}", root.display()))?;
    paths.sort();
    manifests.sort();

    let parsed = parse_all(root, &paths);
    let mut tree = Tree {
        manifests: manifests.clone(),
        ..Tree::default()
    };
    for (path, outcome) in parsed {
        match outcome {
            Ok(found) => {
                tree.files.insert(path, found);
            }
            Err(error) => tree.errors.push(error),
        }
    }

    let mut resolver = Resolver::default();
    resolver.search_roots.insert(String::new());
    if tree.files.keys().any(|p| p.starts_with("src/")) {
        resolver.search_roots.insert("src".to_owned());
    }

    for manifest in &manifests {
        match inspect_pyproject(root, manifest) {
            Ok(info) => {
                if manifest == PYPROJECT_NAME && info.project_name.is_some() {
                    tree.project_name = info.project_name;
                }
                for search_root in info.search_roots {
                    resolver.search_roots.insert(search_root);
                }
                tree.dependencies.extend(info.dependencies);
            }
            Err(error) => tree.errors.push(error),
        }
    }

    let known: BTreeSet<&str> = tree.files.keys().map(String::as_str).collect();
    let mut edges = BTreeMap::new();
    for (path, found) in &tree.files {
        let mut resolved = Vec::new();
        for import in &found.imports {
            for target in resolve_import(path, import, &known, &resolver) {
                if target != *path {
                    resolved.push(Edge {
                        specifier: import.specifier.clone(),
                        target,
                        line: import.line,
                        kind: import.kind,
                    });
                }
            }
        }
        edges.insert(path.clone(), resolved);
    }
    tree.edges = edges;
    Ok(tree)
}

fn parse_one(root: &Path, path: &str) -> Result<FileFacts, String> {
    let source = fs::read_to_string(root.join(path)).map_err(|error| format!("{path}: {error}"))?;
    facts::read(&source, path)
}

fn parse_all(root: &Path, paths: &[String]) -> Vec<(String, Result<FileFacts, String>)> {
    const PARALLEL_THRESHOLD: usize = 32;
    let threads = std::thread::available_parallelism()
        .map(std::num::NonZeroUsize::get)
        .unwrap_or(1);
    if paths.len() < PARALLEL_THRESHOLD || threads <= 1 {
        return paths
            .iter()
            .map(|path| (path.clone(), parse_one(root, path)))
            .collect();
    }
    let chunk_size = paths.len().div_ceil(threads);
    std::thread::scope(|scope| {
        let handles: Vec<_> = paths
            .chunks(chunk_size)
            .map(|chunk| {
                scope.spawn(move || {
                    chunk
                        .iter()
                        .map(|path| (path.clone(), parse_one(root, path)))
                        .collect::<Vec<_>>()
                })
            })
            .collect();
        let mut out = Vec::with_capacity(paths.len());
        for handle in handles {
            if let Ok(part) = handle.join() {
                out.extend(part);
            }
        }
        out
    })
}

fn walk(
    root: &Path,
    dir: &Path,
    config: &Config,
    out: &mut Vec<String>,
    manifests: &mut Vec<String>,
) -> std::io::Result<()> {
    for entry in fs::read_dir(dir)? {
        let entry = entry?;
        let kind = entry.file_type()?;
        let name = entry.file_name();
        let Some(name) = name.to_str() else { continue };
        let path = entry.path();
        let Ok(relative) = path.strip_prefix(root) else {
            continue;
        };
        let relative = relative.to_string_lossy().replace('\\', "/");
        if config.exclude.iter().any(|prefix| under(&relative, prefix)) {
            continue;
        }
        if kind.is_dir() {
            if !SKIP.contains(&name) && !name.ends_with(".egg-info") {
                walk(root, &path, config, out, manifests)?;
            }
        } else if kind.is_file() {
            if is_source(name) {
                out.push(relative);
            } else if name == PYPROJECT_NAME {
                manifests.push(relative);
            }
        }
    }
    Ok(())
}

fn is_source(name: &str) -> bool {
    name.ends_with(".py")
}

/// Whether a path is a Python test file (`test_*.py`, `*_test.py`, `conftest.py`,
/// or a file under `test`, `tests`, or `testing`).
pub fn is_test(path: &str) -> bool {
    let name = path.rsplit('/').next().unwrap_or(path);
    name == "conftest.py"
        || name.starts_with("test_")
        || name.ends_with("_test.py")
        || path
            .split('/')
            .rev()
            .skip(1)
            .any(|segment| matches!(segment, "test" | "tests" | "testing"))
}

/// The directory that owns a file: its parent, or `.` at the root.
pub fn directory(path: &str) -> &str {
    path.rsplit_once('/').map_or(".", |(dir, _)| dir)
}

/// Resolves a Python `import` or `from ... import ...` statement against `known`
/// files in the tree, supporting relative levels, `src/` roots, workspace
/// members, `__init__.py` packages, and submodule bindings (`from pkg import sub`).
fn resolve_import(
    from: &str,
    import: &Import,
    known: &BTreeSet<&str>,
    resolver: &Resolver,
) -> Vec<String> {
    let mut targets = BTreeSet::new();
    if import.level > 0 {
        if let Some(base_dir) = relative_base_dir(from, import.level) {
            let module_dir = match &import.module {
                Some(module) => join_dir(&base_dir, &module.replace('.', "/")),
                None => base_dir,
            };
            collect_module_and_submodule_targets(
                &module_dir,
                import.module.is_some(),
                &import.bindings.named,
                known,
                &mut targets,
            );
        }
        return targets.into_iter().collect();
    }

    let Some(module) = &import.module else {
        return Vec::new();
    };
    let rel_module = module.replace('.', "/");
    for search_root in &resolver.search_roots {
        let candidate_base = join_dir(search_root, &rel_module);
        collect_module_and_submodule_targets(
            &candidate_base,
            true,
            &import.bindings.named,
            known,
            &mut targets,
        );
    }
    targets.into_iter().collect()
}

fn collect_module_and_submodule_targets(
    base: &str,
    has_explicit_module: bool,
    named_bindings: &[String],
    known: &BTreeSet<&str>,
    out: &mut BTreeSet<String>,
) {
    let mut matched_all_named_as_submodules = !named_bindings.is_empty();
    for name in named_bindings {
        let sub_base = join_dir(base, name);
        if let Some(found) = find_module_file(&sub_base, known) {
            out.insert(found);
        } else {
            matched_all_named_as_submodules = false;
        }
    }
    if has_explicit_module && (named_bindings.is_empty() || !matched_all_named_as_submodules) {
        if let Some(found) = find_module_file(base, known) {
            out.insert(found);
        }
    }
}

fn find_module_file(base: &str, known: &BTreeSet<&str>) -> Option<String> {
    if base.is_empty() {
        return known
            .contains("__init__.py")
            .then(|| "__init__.py".to_owned());
    }
    let file_candidate = format!("{base}.py");
    if known.contains(file_candidate.as_str()) {
        return Some(file_candidate);
    }
    let pkg_candidate = format!("{base}/__init__.py");
    if known.contains(pkg_candidate.as_str()) {
        return Some(pkg_candidate);
    }
    None
}

/// Computes the package directory for a relative import of `level` dots from `from`.
/// In Python, `level = 1` (`.`) means the directory owning `from` (whether `from`
/// is `pkg/mod.py` or `pkg/__init__.py`). `level = 2` (`..`) ascends one parent.
fn relative_base_dir(from: &str, level: u32) -> Option<String> {
    let dir = directory(from);
    let mut segments: Vec<&str> = if dir == "." {
        Vec::new()
    } else {
        dir.split('/').collect()
    };
    let ascend = level.saturating_sub(1) as usize;
    if ascend > segments.len() {
        return None;
    }
    segments.truncate(segments.len() - ascend);
    Some(segments.join("/"))
}

fn join_dir(prefix: &str, suffix: &str) -> String {
    if prefix.is_empty() || prefix == "." {
        suffix.trim_matches('/').to_owned()
    } else if suffix.is_empty() {
        prefix.trim_matches('/').to_owned()
    } else {
        format!("{}/{}", prefix.trim_matches('/'), suffix.trim_matches('/'))
    }
}

struct PyprojectInfo {
    project_name: Option<String>,
    search_roots: Vec<String>,
    dependencies: Vec<DependencyDecl>,
}

#[derive(Deserialize)]
struct PyprojectManifest {
    project: Option<ManifestProject>,
    #[serde(rename = "dependency-groups")]
    dependency_groups: Option<BTreeMap<String, Vec<DependencyGroupItem>>>,
    tool: Option<ManifestTool>,
}

#[derive(Deserialize)]
struct ManifestProject {
    name: Option<String>,
    dependencies: Option<Vec<String>>,
    #[serde(rename = "optional-dependencies")]
    optional_dependencies: Option<BTreeMap<String, Vec<String>>>,
}

#[derive(Deserialize)]
#[serde(untagged)]
enum DependencyGroupItem {
    Requirement(String),
    IncludeGroup {
        #[serde(rename = "include-group")]
        _include_group: String,
    },
}

#[derive(Deserialize)]
struct ManifestTool {
    uv: Option<ManifestUv>,
}

#[derive(Deserialize)]
struct ManifestUv {
    #[serde(rename = "dev-dependencies")]
    dev_dependencies: Option<Vec<String>>,
    sources: Option<BTreeMap<String, ManifestUvSource>>,
}

#[derive(Deserialize)]
struct ManifestUvSource {
    workspace: Option<bool>,
    path: Option<String>,
}

fn inspect_pyproject(root: &Path, manifest_rel: &str) -> Result<PyprojectInfo, String> {
    let text = fs::read_to_string(root.join(manifest_rel))
        .map_err(|error| format!("{manifest_rel}: {error}"))?;
    let parsed: PyprojectManifest =
        toml::from_str(&text).map_err(|error| format!("{manifest_rel}: {error}"))?;

    let manifest_dir = directory(manifest_rel);
    let mut search_roots = Vec::new();
    if manifest_dir != "." {
        search_roots.push(manifest_dir.to_owned());
        let src_sub = format!("{manifest_dir}/src");
        if root.join(&src_sub).is_dir() {
            search_roots.push(src_sub);
        }
    }

    let mut local_sources = BTreeSet::new();
    if let Some(sources) = parsed
        .tool
        .as_ref()
        .and_then(|t| t.uv.as_ref())
        .and_then(|u| u.sources.as_ref())
    {
        for (pkg, src) in sources {
            if src.workspace == Some(true) || src.path.is_some() {
                local_sources.insert(normalize_package_name(pkg));
            }
        }
    }

    let mut dependencies = Vec::new();
    let mut push_reqs = |section: &str, items: &[String]| {
        for raw in items {
            let line = find_requirement_line(&text, raw);
            let (pkg, reason) = evaluate_requirement(raw, &local_sources);
            dependencies.push(DependencyDecl {
                manifest: manifest_rel.to_owned(),
                section: section.to_owned(),
                package: pkg,
                raw: raw.clone(),
                line,
                unconstrained_reason: reason,
            });
        }
    };

    if let Some(project) = &parsed.project {
        if let Some(deps) = &project.dependencies {
            push_reqs("project.dependencies", deps);
        }
        if let Some(opt) = &project.optional_dependencies {
            for (extra, deps) in opt {
                push_reqs(&format!("project.optional-dependencies.{extra}"), deps);
            }
        }
    }
    if let Some(groups) = &parsed.dependency_groups {
        for (group, items) in groups {
            let strings: Vec<String> = items
                .iter()
                .filter_map(|item| match item {
                    DependencyGroupItem::Requirement(req) => Some(req.clone()),
                    DependencyGroupItem::IncludeGroup { .. } => None,
                })
                .collect();
            push_reqs(&format!("dependency-groups.{group}"), &strings);
        }
    }
    if let Some(uv_dev) = parsed
        .tool
        .as_ref()
        .and_then(|t| t.uv.as_ref())
        .and_then(|u| u.dev_dependencies.as_ref())
    {
        push_reqs("tool.uv.dev-dependencies", uv_dev);
    }

    Ok(PyprojectInfo {
        project_name: parsed
            .project
            .and_then(|p| p.name)
            .map(|n| n.trim().to_owned())
            .filter(|n| !n.is_empty()),
        search_roots,
        dependencies,
    })
}

fn find_requirement_line(manifest_text: &str, raw: &str) -> u32 {
    for (idx, line) in manifest_text.lines().enumerate() {
        if line.contains(raw) {
            return u32::try_from(idx + 1).unwrap_or(1);
        }
    }
    1
}

/// Normalizes a PEP 503 Python distribution name (`My_Pkg.Name` -> `my-pkg-name`).
fn normalize_package_name(name: &str) -> String {
    let mut out = String::with_capacity(name.len());
    let mut prev_sep = false;
    for ch in name.trim().chars() {
        if matches!(ch, '-' | '_' | '.') {
            if !prev_sep {
                out.push('-');
                prev_sep = true;
            }
        } else {
            out.push(ch.to_ascii_lowercase());
            prev_sep = false;
        }
    }
    out
}

/// Checks a PEP 508 dependency specifier for an explicit version constraint or
/// pinned commit revision, returning `(package_name, Option<unconstrained_reason>)`.
fn evaluate_requirement(raw: &str, local_sources: &BTreeSet<String>) -> (String, Option<String>) {
    let before_marker = raw.split(';').next().unwrap_or(raw).trim();
    let name_end = before_marker
        .find(|c: char| !c.is_ascii_alphanumeric() && !matches!(c, '-' | '_' | '.'))
        .unwrap_or(before_marker.len());
    let name = before_marker[..name_end].trim();
    let normalized = normalize_package_name(name);
    let mut rest = before_marker[name_end..].trim();

    // Skip optional PEP 508 extras: `pkg[extra1, extra2] >= 1.0`.
    if let Some(after_open) = rest.strip_prefix('[') {
        if let Some(close_idx) = after_open.find(']') {
            rest = after_open[close_idx + 1..].trim();
        }
    }

    if local_sources.contains(&normalized) {
        return (name.to_owned(), None);
    }

    if let Some(url_part) = rest.strip_prefix('@') {
        let url = url_part.trim();
        if url.starts_with("git+") || url.contains(".git@") || url.ends_with(".git") {
            let pinned = url
                .rsplit_once('@')
                .map(|(_, rev)| rev.len() == 40 && rev.chars().all(|c| c.is_ascii_hexdigit()))
                .unwrap_or(false);
            if !pinned {
                return (
                    name.to_owned(),
                    Some("Git URL dependency does not pin a full 40-digit commit hash".to_owned()),
                );
            }
        }
        return (name.to_owned(), None);
    }

    if rest.is_empty() {
        return (
            name.to_owned(),
            Some("declares no version constraint".to_owned()),
        );
    }

    let compact: String = rest.chars().filter(|c| !c.is_whitespace()).collect();
    if compact == "*" || compact == "==*" || compact == "===*" {
        return (
            name.to_owned(),
            Some("uses an unconstrained `*` wildcard".to_owned()),
        );
    }

    let has_bound = ["===", "==", "~=", ">=", "<=", ">", "<"]
        .iter()
        .any(|op| rest.contains(op));
    if !has_bound {
        return (
            name.to_owned(),
            Some("declares no bounding version constraint".to_owned()),
        );
    }

    (name.to_owned(), None)
}

#[cfg(test)]
mod tests {
    use super::*;

    #[test]
    fn pep508_requirements_check_constraints_and_git_pins() {
        let local = BTreeSet::from(["internal-pkg".to_owned()]);
        assert_eq!(evaluate_requirement("requests>=2.32,<3", &local).1, None);
        assert_eq!(
            evaluate_requirement("fastapi[standard]~=0.115.0", &local).1,
            None
        );
        assert_eq!(evaluate_requirement("internal_pkg", &local).1, None);
        assert!(evaluate_requirement("requests", &local).1.is_some());
        assert!(
            evaluate_requirement("tomli; python_version < '3.11'", &local)
                .1
                .is_some()
        );
        assert!(evaluate_requirement("requests == *", &local).1.is_some());
        assert!(evaluate_requirement("requests != 2.0", &local).1.is_some());
        assert!(
            evaluate_requirement("pkg @ git+https://github.com/org/pkg.git@main", &local)
                .1
                .is_some()
        );
        assert_eq!(
            evaluate_requirement(
                "pkg @ git+https://github.com/org/pkg.git@0123456789abcdef0123456789abcdef01234567",
                &local
            )
            .1,
            None
        );
    }

    #[test]
    fn relative_and_submodule_imports_resolve_cleanly() {
        let known = BTreeSet::from([
            "pkg/__init__.py",
            "pkg/a.py",
            "pkg/b.py",
            "pkg/sub/__init__.py",
            "pkg/sub/leaf.py",
        ]);
        let mut resolver = Resolver::default();
        resolver.search_roots.insert(String::new());
        let rel = Import {
            level: 1,
            module: None,
            specifier: ".".to_owned(),
            line: 1,
            kind: ImportKind::Static,
            bindings: facts::ImportedBindings {
                named: vec!["b".to_owned()],
                ..Default::default()
            },
        };
        assert_eq!(
            resolve_import("pkg/a.py", &rel, &known, &resolver),
            vec!["pkg/b.py".to_owned()]
        );

        let parent = Import {
            level: 2,
            module: Some("a".to_owned()),
            specifier: "..a".to_owned(),
            line: 1,
            kind: ImportKind::Static,
            bindings: facts::ImportedBindings::default(),
        };
        assert_eq!(
            resolve_import("pkg/sub/leaf.py", &parent, &known, &resolver),
            vec!["pkg/a.py".to_owned()]
        );
    }
}
