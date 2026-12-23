//! The Python structural rules. Each reads the loaded tree and configuration,
//! and returns findings in a stable order: by file, then line. No rule touches
//! the file system or an AST.

use crate::catalog::Truss;
use crate::config::{Config, matches_pattern, under};
use crate::facts::ImportKind;
use crate::tree::{Tree, directory, is_test};
use overtruss_core::catalog::Finding;
use std::collections::{BTreeMap, BTreeSet, VecDeque};

/// Why a truss does not apply to this root, when it does not.
pub fn excluded(truss: Truss, tree: &Tree, config: &Config) -> Option<String> {
    match truss {
        Truss::LayeredImports if config.forbid_imports.is_none() => Some(
            "no boundary is declared; add forbid-imports to [tool.overtruss] or overtruss-python.json"
                .to_owned(),
        ),
        Truss::ReadAtEntrypoints if config.entrypoints.is_none() => Some(
            "no entrypoints are declared; add entrypoints to [tool.overtruss] or overtruss-python.json"
                .to_owned(),
        ),
        Truss::RestrictedNamedImports if config.restricted_imports.is_none() => Some(
            "no restricted imports are declared; add restricted-imports to [tool.overtruss] or overtruss-python.json"
                .to_owned(),
        ),
        Truss::DependenciesHaveVersionConstraints if tree.manifests.is_empty() => {
            Some("no pyproject.toml manifest is present under the audit root".to_owned())
        }
        _ => None,
    }
}

pub fn run(truss: Truss, tree: &Tree, config: &Config) -> Vec<Finding> {
    let mut findings = match truss {
        Truss::AcyclicModules => acyclic_modules(tree),
        Truss::FileSizeLimit => file_size_limit(tree, config),
        Truss::LayeredImports => layered_imports(tree, config),
        Truss::RestrictedNamedImports => restricted_named_imports(tree, config),
        Truss::ParameterLimit => parameter_limit(tree, config),
        Truss::OwnedTasks => owned_tasks(tree),
        Truss::ReadAtEntrypoints => read_at_entrypoints(tree, config),
        Truss::ValidatedBoundaryPayload => validated_boundary_payload(tree),
        Truss::InjectedClock => injected_clock(tree, config),
        Truss::EmptyCatch => empty_catch(tree, config),
        Truss::DependenciesHaveVersionConstraints => dependencies_have_version_constraints(tree),
    };
    findings.sort();
    findings
}

fn finding(file: &str, line: u32, message: String) -> Finding {
    let dir = directory(file).to_owned();
    Finding {
        file: Some(file.to_owned()),
        line,
        text: format!("{file}:{line}: {message}"),
        module: Some(dir.clone()),
        key: Some(dir),
    }
}

fn file_size_limit(tree: &Tree, config: &Config) -> Vec<Finding> {
    tree.files
        .iter()
        .filter(|(_, facts)| facts.lines > config.file_lines)
        .map(|(file, facts)| {
            finding(
                file,
                1,
                format!(
                    "{} lines, over the limit of {}",
                    facts.lines, config.file_lines
                ),
            )
        })
        .collect()
}

fn parameter_limit(tree: &Tree, config: &Config) -> Vec<Finding> {
    let mut out = Vec::new();
    for (file, facts) in &tree.files {
        for params in facts
            .parameters
            .iter()
            .filter(|p| p.count > config.max_parameters)
        {
            out.push(finding(
                file,
                params.line,
                format!(
                    "function `{}` declares {} parameters, over the limit of {}",
                    params.name, params.count, config.max_parameters
                ),
            ));
        }
    }
    out
}

fn empty_catch(tree: &Tree, config: &Config) -> Vec<Finding> {
    let mut out = Vec::new();
    for (file, facts) in &tree.files {
        for catch in &facts.empty_catches {
            if catch.commented && config.catch_comment_explains {
                continue;
            }
            let message = if catch.commented {
                "except handler holds only pass/... with a comment"
            } else {
                "except handler swallows exception silently"
            };
            out.push(finding(file, catch.line, message.to_owned()));
        }
    }
    out
}

fn read_at_entrypoints(tree: &Tree, config: &Config) -> Vec<Finding> {
    let entrypoints = config.entrypoints.as_deref().unwrap_or_default();
    let mut out = Vec::new();
    for (file, facts) in &tree.files {
        if is_test(file) || entrypoints.iter().any(|prefix| under(file, prefix)) {
            continue;
        }
        for env_read in &facts.env_reads {
            out.push(finding(
                file,
                env_read.line,
                format!("reads {} outside the declared entrypoints", env_read.symbol),
            ));
        }
    }
    out
}

fn injected_clock(tree: &Tree, config: &Config) -> Vec<Finding> {
    let entrypoints = config.entrypoints.as_deref().unwrap_or_default();
    let mut out = Vec::new();
    for (file, facts) in &tree.files {
        if is_test(file) || entrypoints.iter().any(|prefix| under(file, prefix)) {
            continue;
        }
        for clock in &facts.clock_reads {
            out.push(finding(
                file,
                clock.line,
                format!(
                    "calls {} directly; inject a clock or timestamp instead",
                    clock.call
                ),
            ));
        }
    }
    out
}

fn owned_tasks(tree: &Tree) -> Vec<Finding> {
    let mut out = Vec::new();
    for (file, facts) in &tree.files {
        if is_test(file) {
            continue;
        }
        for task in &facts.unowned_tasks {
            out.push(finding(
                file,
                task.line,
                format!(
                    "discards task handle returned by {}; keep a reference or use asyncio.TaskGroup",
                    task.call
                ),
            ));
        }
    }
    out
}

fn validated_boundary_payload(tree: &Tree) -> Vec<Finding> {
    let mut out = Vec::new();
    for (file, facts) in &tree.files {
        if is_test(file) {
            continue;
        }
        for payload in &facts.unvalidated_payloads {
            out.push(finding(file, payload.line, payload.detail.clone()));
        }
    }
    out
}

fn dependencies_have_version_constraints(tree: &Tree) -> Vec<Finding> {
    let mut out = Vec::new();
    for dep in &tree.dependencies {
        if let Some(reason) = &dep.unconstrained_reason {
            out.push(finding(
                &dep.manifest,
                dep.line,
                format!("{} dependency `{}` {}", dep.section, dep.raw, reason),
            ));
        }
    }
    out
}

fn restricted_named_imports(tree: &Tree, config: &Config) -> Vec<Finding> {
    let rules = config.restricted_imports.as_deref().unwrap_or_default();
    let mut out = Vec::new();
    for (file, facts) in &tree.files {
        for rule in rules {
            if !rule.files.iter().any(|pat| matches_pattern(file, pat))
                || rule.except.iter().any(|pat| matches_pattern(file, pat))
            {
                continue;
            }
            for import in &facts.imports {
                if import.specifier == rule.module && import.bindings.accesses(&rule.name) {
                    out.push(finding(
                        file,
                        import.line,
                        format!("{}#{} — {}", rule.module, rule.name, rule.reason),
                    ));
                }
            }
            for usage in &facts.qualified_usages {
                if usage.module == rule.module && usage.name == rule.name {
                    out.push(finding(
                        file,
                        usage.line,
                        format!("{}#{} — {}", rule.module, rule.name, rule.reason),
                    ));
                }
            }
        }
    }
    out
}

fn reaches(path: &str, target: &str) -> bool {
    let stem = path.strip_suffix(".py").unwrap_or(path);
    let module = stem.strip_suffix("/__init__").unwrap_or(stem);
    let normalized_target = target.trim_end_matches('/');
    let slash_target = normalized_target.replace('.', "/");
    under(path, normalized_target)
        || under(path, &slash_target)
        || module == normalized_target
        || module == slash_target
}

fn names_package(specifier: &str, target: &str) -> bool {
    let target_dotted = target.trim_matches('/').replace('/', ".");
    specifier == target
        || specifier == target_dotted
        || specifier
            .strip_prefix(&target_dotted)
            .is_some_and(|rest| rest.starts_with('.'))
}

fn matches_boundary(
    level: u32,
    specifier: &str,
    resolved_targets: Option<&[&str]>,
    target: &str,
) -> bool {
    let matched_path =
        resolved_targets.is_some_and(|targets| targets.iter().any(|path| reaches(path, target)));
    if level > 0 {
        matched_path
    } else {
        matched_path || names_package(specifier, target)
    }
}

fn layered_imports(tree: &Tree, config: &Config) -> Vec<Finding> {
    let Some(boundaries) = &config.forbid_imports else {
        return Vec::new();
    };
    let mut out = Vec::new();
    for (file, facts) in &tree.files {
        let mut forbidden: Vec<&str> = Vec::new();
        let mut allowed: Vec<&str> = Vec::new();
        for (source, targets) in boundaries {
            if !under(file, source) {
                continue;
            }
            for target in targets {
                if let Some(exception) = target.strip_prefix('!') {
                    allowed.push(exception);
                } else {
                    forbidden.push(target.as_str());
                }
            }
        }
        if forbidden.is_empty() {
            continue;
        }
        let resolved: BTreeMap<(u32, &str), Vec<&str>> =
            tree.edges.get(file).into_iter().flatten().fold(
                BTreeMap::new(),
                |mut by_site, edge| {
                    by_site
                        .entry((edge.line, edge.specifier.as_str()))
                        .or_default()
                        .push(edge.target.as_str());
                    by_site
                },
            );
        for import in facts
            .imports
            .iter()
            .filter(|i| config.forbid_type_imports || i.kind != ImportKind::TypeOnly)
        {
            let resolved_targets = resolved
                .get(&(import.line, import.specifier.as_str()))
                .map(Vec::as_slice);
            let permitted = allowed.iter().any(|exception| {
                matches_boundary(import.level, &import.specifier, resolved_targets, exception)
            });
            if permitted {
                continue;
            }
            if let Some(rule) = forbidden.iter().find(|target| {
                matches_boundary(import.level, &import.specifier, resolved_targets, target)
            }) {
                out.push(finding(
                    file,
                    import.line,
                    format!(
                        "imports {}, forbidden here by rule {rule}",
                        import.specifier
                    ),
                ));
            }
        }
    }
    out
}

/// Reports one shortest cycle per strongly connected production module group.
/// Imports under `if TYPE_CHECKING:`, function-local deferred imports,
/// package `__init__.py` containment edges to own submodules when asymmetric,
/// and test files are left out.
fn acyclic_modules(tree: &Tree) -> Vec<Finding> {
    let mut graph: BTreeMap<&str, BTreeSet<&str>> = BTreeMap::new();
    let mut line_of: BTreeMap<(&str, &str), u32> = BTreeMap::new();
    for (file, edges) in &tree.edges {
        if is_test(file) {
            continue;
        }
        let targets = graph.entry(file.as_str()).or_default();
        for edge in edges.iter().filter(|e| e.kind == ImportKind::Static) {
            if is_test(&edge.target) || edge.target == *file {
                continue;
            }
            targets.insert(edge.target.as_str());
            line_of
                .entry((file.as_str(), edge.target.as_str()))
                .or_insert(edge.line);
        }
    }

    let mut state = Tarjan::default();
    let nodes: Vec<&str> = graph.keys().copied().collect();
    for node in nodes {
        if !state.indices.contains_key(node) {
            strong_connect(node, &graph, &mut state);
        }
    }

    let mut out = Vec::new();
    for component in state.components {
        if component.len() < 2 {
            continue;
        }
        let members: BTreeSet<&str> = component.into_iter().collect();
        let cycle = shortest_cycle(&members, &graph);
        if let [first, second, ..] = cycle.as_slice() {
            let line = line_of.get(&(*first, *second)).copied().unwrap_or(1);
            out.push(finding(
                first,
                line,
                format!("import cycle: {}", cycle.join(" -> ")),
            ));
        }
    }
    out
}

#[derive(Default)]
struct Tarjan<'a> {
    index: usize,
    indices: BTreeMap<&'a str, usize>,
    lowlink: BTreeMap<&'a str, usize>,
    stack: Vec<&'a str>,
    on_stack: BTreeSet<&'a str>,
    components: Vec<Vec<&'a str>>,
}

fn strong_connect<'a>(
    v: &'a str,
    graph: &BTreeMap<&'a str, BTreeSet<&'a str>>,
    state: &mut Tarjan<'a>,
) {
    let idx = state.index;
    state.index += 1;
    state.indices.insert(v, idx);
    state.lowlink.insert(v, idx);
    state.stack.push(v);
    state.on_stack.insert(v);

    if let Some(neighbors) = graph.get(v) {
        for &w in neighbors {
            if !state.indices.contains_key(w) {
                strong_connect(w, graph, state);
                let low_w = state.lowlink[w];
                let low_v = state.lowlink.get_mut(v).unwrap();
                *low_v = (*low_v).min(low_w);
            } else if state.on_stack.contains(w) {
                let idx_w = state.indices[w];
                let low_v = state.lowlink.get_mut(v).unwrap();
                *low_v = (*low_v).min(idx_w);
            }
        }
    }

    if state.lowlink[v] == state.indices[v] {
        let mut component = Vec::new();
        while let Some(w) = state.stack.pop() {
            state.on_stack.remove(w);
            component.push(w);
            if w == v {
                break;
            }
        }
        state.components.push(component);
    }
}

fn shortest_cycle<'a>(
    members: &BTreeSet<&'a str>,
    graph: &BTreeMap<&'a str, BTreeSet<&'a str>>,
) -> Vec<&'a str> {
    let mut best: Option<Vec<&'a str>> = None;
    for &start in members {
        let mut queue: VecDeque<Vec<&'a str>> = VecDeque::new();
        let mut visited: BTreeSet<&'a str> = BTreeSet::new();
        if let Some(neighbors) = graph.get(start) {
            for &next in neighbors {
                if members.contains(next) {
                    queue.push_back(vec![start, next]);
                    visited.insert(next);
                }
            }
        }
        while let Some(path) = queue.pop_front() {
            if best.as_ref().is_some_and(|b| path.len() + 1 >= b.len()) {
                continue;
            }
            let last = *path.last().unwrap();
            if let Some(neighbors) = graph.get(last) {
                if neighbors.contains(start) {
                    let mut cycle = path;
                    cycle.push(start);
                    best = Some(cycle);
                    break;
                }
                for &next in neighbors {
                    if members.contains(next) && visited.insert(next) {
                        let mut extended = path.clone();
                        extended.push(next);
                        queue.push_back(extended);
                    }
                }
            }
        }
    }
    best.unwrap_or_default()
}
