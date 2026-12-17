//! The rules. Each reads the loaded tree and the config, and returns the
//! findings in a stable order: by file, then line. No rule touches the file
//! system or an AST.

use crate::catalog::Truss;
use crate::config::{Config, matches_pattern, under};
use crate::facts::ImportKind;
use crate::tree::{Tree, directory, is_test};
use overtruss_core::catalog::Finding;
use std::collections::{BTreeMap, BTreeSet, VecDeque};

/// Why a truss does not apply to this root, when it does not.
pub fn excluded(truss: Truss, config: &Config) -> Option<String> {
    match truss {
        Truss::LayeredImports if config.forbid_imports.is_none() => {
            Some("no boundary is declared; add forbid-imports to overtruss-node.json".to_owned())
        }
        Truss::ReadAtEntrypoints if config.entrypoints.is_none() => {
            Some("no entrypoints are declared; add entrypoints to overtruss-node.json".to_owned())
        }
        Truss::RestrictedNamedImports if config.restricted_imports.is_none() => Some(
            "no restricted imports are declared; add restricted-imports to overtruss-node.json"
                .to_owned(),
        ),
        _ => None,
    }
}

pub fn run(truss: Truss, tree: &Tree, config: &Config) -> Vec<Finding> {
    let mut findings = match truss {
        Truss::AcyclicModules => acyclic_modules(tree),
        Truss::FileSizeLimit => file_size_limit(tree, config),
        Truss::LayeredImports => layered_imports(tree, config),
        Truss::ParameterLimit => parameter_limit(tree, config),
        Truss::EmptyCatch => empty_catch(tree, config),
        Truss::ReadAtEntrypoints => read_at_entrypoints(tree, config),
        Truss::RestrictedNamedImports => restricted_named_imports(tree, config),
        Truss::ValidatedResponseParse => validated_response_parse(tree),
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
        for parameters in facts
            .parameters
            .iter()
            .filter(|p| p.count > config.max_parameters)
        {
            out.push(finding(
                file,
                parameters.line,
                format!(
                    "function declares {} parameters, over the limit of {}",
                    parameters.count, config.max_parameters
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
                "catch block holds only a comment"
            } else {
                "catch block is empty"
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
        for line in &facts.env_reads {
            out.push(finding(
                file,
                *line,
                "reads process.env outside the declared entrypoints".to_owned(),
            ));
        }
    }
    out
}

/// Whether a path is a non-production file skipped by API-contract rules
/// (`.test.`, `.spec.`, `.stories.`, or test/storybook directories).
pub fn is_non_prod(path: &str) -> bool {
    is_test(path)
        || path.contains(".stories.")
        || path
            .split('/')
            .rev()
            .skip(1)
            .any(|segment| segment == "storybook")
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
        }
    }
    out
}

fn validated_response_parse(tree: &Tree) -> Vec<Finding> {
    let mut out = Vec::new();
    for (file, facts) in &tree.files {
        if is_non_prod(file) {
            continue;
        }
        for &line in &facts.unvalidated_json_casts {
            out.push(finding(
                file,
                line,
                "response .json() is cast with a type assertion without runtime schema validation; parse with a boundary validator (e.g. schema.parse(await res.json()))".to_owned(),
            ));
        }
    }
    out
}

/// Whether a resolved file is the path prefix `target` or sits beneath it.
/// A target may name a module without its extension, as a specifier does:
/// `server/db` covers `server/db.js` and `server/db/index.ts`.
fn reaches(path: &str, target: &str) -> bool {
    let stem = path.rsplit_once('.').map_or(path, |(stem, _)| stem);
    let module = stem.strip_suffix("/index").unwrap_or(stem);
    under(path, target) || module == target.trim_end_matches('/')
}

/// Whether a package specifier names `target` or a subpath of it.
fn names_package(specifier: &str, target: &str) -> bool {
    let specifier = specifier.strip_prefix("node:").unwrap_or(specifier);
    let target = target.strip_prefix("node:").unwrap_or(target);
    specifier == target
        || specifier
            .strip_prefix(target)
            .is_some_and(|rest| rest.starts_with('/'))
}

fn matches_boundary(specifier: &str, resolved_targets: Option<&[&str]>, target: &str) -> bool {
    let matched_path =
        resolved_targets.is_some_and(|targets| targets.iter().any(|path| reaches(path, target)));
    if specifier.starts_with('.') {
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
            if allowed
                .iter()
                .any(|target| matches_boundary(&import.specifier, resolved_targets, target))
            {
                continue;
            }
            if let Some(target) = forbidden
                .iter()
                .find(|target| matches_boundary(&import.specifier, resolved_targets, target))
            {
                out.push(finding(
                    file,
                    import.line,
                    format!(
                        "imports \"{}\", which forbid-imports keeps out of reach ({target})",
                        import.specifier
                    ),
                ));
            }
        }
    }
    out
}

/// One finding per strongly connected group of production modules: the
/// shortest cycle through the group's first file, in path order.
fn acyclic_modules(tree: &Tree) -> Vec<Finding> {
    let nodes: Vec<&str> = tree
        .files
        .keys()
        .map(String::as_str)
        .filter(|file| !is_test(file))
        .collect();
    let index: BTreeMap<&str, usize> = nodes.iter().enumerate().map(|(i, n)| (*n, i)).collect();
    // Successors with the line of the first import of each target.
    let mut graph: Vec<Vec<(usize, u32)>> = vec![Vec::new(); nodes.len()];
    for (i, file) in nodes.iter().enumerate() {
        let mut seen = BTreeSet::new();
        for edge in tree.edges.get(*file).into_iter().flatten() {
            if edge.kind != ImportKind::Static {
                continue;
            }
            if let Some(&target) = index.get(edge.target.as_str())
                && seen.insert(target)
            {
                graph[i].push((target, edge.line));
            }
        }
    }
    let mut out = Vec::new();
    for component in components(&graph) {
        let members: BTreeSet<usize> = component.iter().copied().collect();
        let start = *members.iter().next().unwrap_or(&0);
        let cyclic = members.len() > 1 || graph[start].iter().any(|(t, _)| *t == start);
        if !cyclic {
            continue;
        }
        let Some(path) = shortest_cycle(&graph, &members, start) else {
            continue;
        };
        let line = graph[start]
            .iter()
            .find(|(target, _)| Some(target) == path.get(1).or(path.first()))
            .map_or(1, |(_, line)| *line);
        let shown: Vec<&str> = path
            .iter()
            .map(|i| nodes[*i])
            .chain([nodes[start]])
            .collect();
        out.push(finding(
            nodes[start],
            line,
            format!(
                "{} modules import each other in a cycle; shortest: {}",
                members.len(),
                shown.join(" -> ")
            ),
        ));
    }
    out
}

/// Breadth-first from `start` inside `members`, back to `start`: the node
/// order of one shortest cycle, starting at `start`.
fn shortest_cycle(
    graph: &[Vec<(usize, u32)>],
    members: &BTreeSet<usize>,
    start: usize,
) -> Option<Vec<usize>> {
    let mut parent: BTreeMap<usize, usize> = BTreeMap::new();
    let mut queue = VecDeque::from([start]);
    while let Some(node) = queue.pop_front() {
        for &(next, _) in &graph[node] {
            if next == start {
                let mut path = vec![node];
                let mut at = node;
                while at != start {
                    at = parent[&at];
                    path.push(at);
                }
                path.reverse();
                return Some(path);
            }
            if members.contains(&next) && !parent.contains_key(&next) && next != start {
                parent.insert(next, node);
                queue.push_back(next);
            }
        }
    }
    None
}

/// Tarjan's strongly connected components, iterative so a deep import chain
/// cannot overflow the stack.
fn components(graph: &[Vec<(usize, u32)>]) -> Vec<Vec<usize>> {
    let count = graph.len();
    let mut index = vec![usize::MAX; count];
    let mut low = vec![0; count];
    let mut on_stack = vec![false; count];
    let mut stack = Vec::new();
    let mut next = 0;
    let mut out = Vec::new();
    for root in 0..count {
        if index[root] != usize::MAX {
            continue;
        }
        let mut work = vec![(root, 0usize)];
        while let Some(&mut (node, ref mut child)) = work.last_mut() {
            if *child == 0 {
                index[node] = next;
                low[node] = next;
                next += 1;
                stack.push(node);
                on_stack[node] = true;
            }
            if let Some(&(target, _)) = graph[node].get(*child) {
                *child += 1;
                if index[target] == usize::MAX {
                    work.push((target, 0));
                } else if on_stack[target] {
                    low[node] = low[node].min(index[target]);
                }
                continue;
            }
            work.pop();
            if let Some(&(parent, _)) = work.last() {
                low[parent] = low[parent].min(low[node]);
            }
            if low[node] == index[node] {
                let mut component = Vec::new();
                while let Some(member) = stack.pop() {
                    on_stack[member] = false;
                    component.push(member);
                    if member == node {
                        break;
                    }
                }
                out.push(component);
            }
        }
    }
    out
}

#[cfg(test)]
mod tests {
    use super::*;
    use crate::facts;
    use crate::tree::Edge;

    fn tree(sources: &[(&str, &str)]) -> Tree {
        let mut tree = Tree::default();
        for (path, source) in sources {
            tree.files.insert(
                (*path).to_owned(),
                facts::read(source, path).expect("parses"),
            );
        }
        let known: BTreeSet<&str> = tree.files.keys().map(String::as_str).collect();
        for (path, found) in &tree.files {
            let edges = found
                .imports
                .iter()
                .filter_map(|i| {
                    Some(Edge {
                        specifier: i.specifier.clone(),
                        target: crate::tree::resolve(path, &i.specifier, &known)?,
                        line: i.line,
                        kind: i.kind,
                    })
                })
                .collect();
            tree.edges.insert(path.clone(), edges);
        }
        tree
    }

    fn texts(findings: &[Finding]) -> Vec<&str> {
        findings.iter().map(|f| f.text.as_str()).collect()
    }

    #[test]
    fn a_cycle_is_one_finding_and_type_dynamic_and_test_edges_are_not_edges() {
        let found = tree(&[
            ("src/a.js", "import './b.js';\n"),
            ("src/b.js", "\nimport './c.js';\n"),
            ("src/c.js", "import './a.js';\n"),
            ("src/d.ts", "import type { A } from './e';\n"),
            ("src/e.ts", "import './d';\nawait import('./f.js');\n"),
            ("src/f.js", "import './e.ts';\n"),
            ("src/g.test.js", "import './h.js';\n"),
            ("src/h.js", "import './g.test.js';\n"),
        ]);
        assert_eq!(
            texts(&run(Truss::AcyclicModules, &found, &Config::default())),
            [
                "src/a.js:1: 3 modules import each other in a cycle; shortest: src/a.js -> src/b.js -> src/c.js -> src/a.js"
            ]
        );
    }

    #[test]
    fn a_self_import_is_a_cycle() {
        let found = tree(&[("a.js", "import './a.js';\n")]);
        assert_eq!(
            texts(&run(Truss::AcyclicModules, &found, &Config::default())),
            ["a.js:1: 1 modules import each other in a cycle; shortest: a.js -> a.js"]
        );
    }

    #[test]
    fn limits_count_above_the_threshold_only() {
        let found = tree(&[(
            "x.js",
            "function f(a,b,c,d,e,f,g) {}\nfunction h(a,b,c,d,e,f,g,i) {}\n",
        )]);
        let config = Config {
            file_lines: 1,
            ..Config::default()
        };
        assert_eq!(
            texts(&run(Truss::ParameterLimit, &found, &config)),
            ["x.js:2: function declares 8 parameters, over the limit of 7"]
        );
        assert_eq!(
            texts(&run(Truss::FileSizeLimit, &found, &config)),
            ["x.js:1: 2 lines, over the limit of 1"]
        );
    }

    #[test]
    fn env_reads_count_outside_entrypoints_and_tests() {
        let found = tree(&[
            ("src/server.js", "process.env.PORT;\n"),
            ("src/lib/db.js", "process.env.DB;\n"),
            ("src/lib/db.test.js", "process.env.DB;\n"),
        ]);
        let config = Config {
            entrypoints: Some(vec!["src/server.js".to_owned()]),
            ..Config::default()
        };
        assert_eq!(
            texts(&run(Truss::ReadAtEntrypoints, &found, &config)),
            ["src/lib/db.js:1: reads process.env outside the declared entrypoints"]
        );
        assert!(excluded(Truss::ReadAtEntrypoints, &Config::default()).is_some());
    }

    #[test]
    fn boundaries_match_paths_and_packages() {
        let found = tree(&[
            (
                "server/a.ts",
                "import '../web/ui.js';\nimport React from 'react';\nimport 'react-dom/client';\nimport type { T } from '../web/ui.js';\nimport fs from 'node:fs';\n",
            ),
            ("web/ui.js", "import 'fs';\n"),
        ]);
        let config = Config::parse(
            r#"{"forbid-imports": {"server": ["web", "react"], "web": ["node:fs"]}}"#,
        )
        .unwrap();
        assert_eq!(
            texts(&run(Truss::LayeredImports, &found, &config)),
            [
                "server/a.ts:1: imports \"../web/ui.js\", which forbid-imports keeps out of reach (web)",
                "server/a.ts:2: imports \"react\", which forbid-imports keeps out of reach (react)",
                "web/ui.js:1: imports \"fs\", which forbid-imports keeps out of reach (node:fs)",
            ]
        );
    }

    #[test]
    fn same_line_imports_do_not_cross_contaminate_and_forbid_type_imports_works() {
        let found = tree(&[
            (
                "web/a.ts",
                "const ok = require('./ok.js'); const bad = require('../server/db.js');\nimport type { Row } from '../server/db.js';\n",
            ),
            ("web/ok.js", "export const x = 1;\n"),
            ("server/db.js", "export const db = 1;\n"),
        ]);
        let config = Config::parse(r#"{"forbid-imports": {"web": ["server"]}}"#).unwrap();
        assert_eq!(
            texts(&run(Truss::LayeredImports, &found, &config)),
            [
                "web/a.ts:1: imports \"../server/db.js\", which forbid-imports keeps out of reach (server)"
            ]
        );
        let strict = Config::parse(
            r#"{"forbid-type-imports": true, "forbid-imports": {"web": ["server"]}}"#,
        )
        .unwrap();
        assert_eq!(
            texts(&run(Truss::LayeredImports, &found, &strict)),
            [
                "web/a.ts:1: imports \"../server/db.js\", which forbid-imports keeps out of reach (server)",
                "web/a.ts:2: imports \"../server/db.js\", which forbid-imports keeps out of reach (server)",
            ]
        );
    }

    #[test]
    fn forbid_imports_supports_negated_exceptions_for_paths_packages_and_child_prefixes() {
        let found = tree(&[
            (
                "web/app.ts",
                "import '../src/shared/util.js';\nimport '../src/server/db.js';\nimport 'node:fs/promises';\nimport 'node:fs';\n",
            ),
            ("web/legacy/bridge.ts", "import '../../src/legacy.js';\n"),
            ("src/shared/util.js", "export const u = 1;\n"),
            ("src/server/db.js", "export const db = 1;\n"),
            ("src/legacy.js", "export const l = 1;\n"),
        ]);
        let config = Config::parse(
            r#"{
              "forbid-imports": {
                "web": ["src", "!src/shared", "node:fs", "!node:fs/promises"],
                "web/legacy": ["!src/legacy"]
              }
            }"#,
        )
        .unwrap();
        assert_eq!(
            texts(&run(Truss::LayeredImports, &found, &config)),
            [
                "web/app.ts:2: imports \"../src/server/db.js\", which forbid-imports keeps out of reach (src)",
                "web/app.ts:4: imports \"node:fs\", which forbid-imports keeps out of reach (node:fs)",
            ]
        );
    }

    #[test]
    fn negated_exceptions_keep_whole_segments_and_source_scope() {
        let found = tree(&[
            (
                "web/app.ts",
                "import '../src/shared/util.js';\nimport '../src/shared-secret/db.js';\nimport 'node:fs/promises/nested';\nimport 'node:fs/promises-extra';\n",
            ),
            ("server/worker.ts", "import '../src/shared/util.js';\n"),
            ("src/shared/util.js", "export const u = 1;\n"),
            ("src/shared-secret/db.js", "export const db = 1;\n"),
        ]);
        let config = Config::parse(
            r#"{
              "forbid-imports": {
                "web": ["src", "!src/shared", "node:fs", "!node:fs/promises"],
                "server": ["src"]
              }
            }"#,
        )
        .unwrap();
        assert_eq!(
            texts(&run(Truss::LayeredImports, &found, &config)),
            [
                "server/worker.ts:1: imports \"../src/shared/util.js\", which forbid-imports keeps out of reach (src)",
                "web/app.ts:2: imports \"../src/shared-secret/db.js\", which forbid-imports keeps out of reach (src)",
                "web/app.ts:4: imports \"node:fs/promises-extra\", which forbid-imports keeps out of reach (node:fs)",
            ]
        );
    }

    #[test]
    fn empty_catches_are_reported() {
        let found = tree(&[("x.js", "try {} catch {}\n")]);
        assert_eq!(
            texts(&run(Truss::EmptyCatch, &found, &Config::default())),
            ["x.js:1: catch block is empty"]
        );
    }
}
