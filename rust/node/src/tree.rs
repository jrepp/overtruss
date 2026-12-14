//! The audited tree: every JavaScript and TypeScript source under the root,
//! its facts, and the relative imports resolved to files of the tree. This
//! module reads the file system; the rules in `checks` read only what it
//! returns.

use crate::config::{Config, under};
use crate::facts::{self, FileFacts, ImportKind};
use std::collections::{BTreeMap, BTreeSet};
use std::fs;
use std::path::Path;

/// Directories never read: dependencies, build output and tool state.
const SKIP: [&str; 9] = [
    ".git",
    "node_modules",
    "dist",
    "build",
    "coverage",
    ".next",
    ".overtruss",
    "vendor",
    "target",
];

/// The extensions read, in the order a bare specifier tries them.
const EXTENSIONS: [&str; 8] = ["js", "mjs", "cjs", "jsx", "ts", "mts", "cts", "tsx"];

/// One import resolved to a file of the tree.
#[derive(Clone, Debug, PartialEq, Eq)]
pub struct Edge {
    pub specifier: String,
    pub target: String,
    pub line: u32,
    pub kind: ImportKind,
}

#[derive(Debug, Default)]
pub struct Tree {
    /// Root-relative, forward-slash path to the facts of that file.
    pub files: BTreeMap<String, FileFacts>,
    /// Each file's imports (relative, tsconfig paths, or workspace packages)
    /// that resolve to another audited file.
    pub edges: BTreeMap<String, Vec<Edge>>,
    /// Files that could not be read or parsed.
    pub errors: Vec<String>,
}

/// Resolution metadata discovered from `tsconfig.json`/`jsconfig.json` and
/// workspace `package.json` manifests at the audit root.
#[derive(Debug, Default)]
pub struct Resolver {
    /// Root-relative `compilerOptions.baseUrl`, if declared.
    pub base_url: Option<String>,
    /// `compilerOptions.paths` mappings (pattern -> target templates).
    pub paths: BTreeMap<String, Vec<String>>,
    /// Workspace package name -> member root and optional entry file.
    pub workspaces: BTreeMap<String, WorkspaceMember>,
}

#[derive(Clone, Debug, PartialEq, Eq)]
pub struct WorkspaceMember {
    /// Root-relative directory of the workspace package.
    pub dir: String,
    /// Root-relative entry path from `exports["."]` / `module` / `main`, if declared.
    pub entry: Option<String>,
}

pub fn load(root: &Path, config: &Config) -> Result<Tree, String> {
    let mut paths = Vec::new();
    walk(root, root, config, &mut paths).map_err(|error| format!("{}: {error}", root.display()))?;
    paths.sort();
    let parsed = parse_all(root, &paths);
    let mut tree = Tree::default();
    for (path, outcome) in parsed {
        match outcome {
            Ok(found) => {
                tree.files.insert(path, found);
            }
            Err(error) => tree.errors.push(error),
        }
    }
    let resolver = Resolver::discover(root);
    let known: BTreeSet<&str> = tree.files.keys().map(String::as_str).collect();
    let mut edges = BTreeMap::new();
    for (path, found) in &tree.files {
        let resolved: Vec<Edge> = found
            .imports
            .iter()
            .filter_map(|import| {
                Some(Edge {
                    specifier: import.specifier.clone(),
                    target: resolve_with(path, &import.specifier, &known, &resolver)?,
                    line: import.line,
                    kind: import.kind,
                })
            })
            .collect();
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

fn walk(root: &Path, dir: &Path, config: &Config, out: &mut Vec<String>) -> std::io::Result<()> {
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
            if !SKIP.contains(&name) {
                walk(root, &path, config, out)?;
            }
        } else if kind.is_file() && is_source(name) {
            out.push(relative);
        }
    }
    Ok(())
}

fn is_source(name: &str) -> bool {
    if name.ends_with(".d.ts") || name.ends_with(".d.mts") || name.ends_with(".d.cts") {
        return false;
    }
    name.rsplit_once('.')
        .is_some_and(|(_, extension)| EXTENSIONS.contains(&extension))
}

/// Whether a path is a test: a `.test.` or `.spec.` file, or a file under a
/// `test`, `tests` or `__tests__` directory.
pub fn is_test(path: &str) -> bool {
    let name = path.rsplit('/').next().unwrap_or(path);
    name.contains(".test.")
        || name.contains(".spec.")
        || path
            .split('/')
            .rev()
            .skip(1)
            .any(|segment| matches!(segment, "test" | "tests" | "__tests__"))
}

/// The directory that owns a file: its parent, or `.` at the root.
pub fn directory(path: &str) -> &str {
    path.rsplit_once('/').map_or(".", |(dir, _)| dir)
}

/// Resolves a relative specifier the way Node and TypeScript's bundler mode
/// find a file: the path as written, then with each extension, then an
/// index file in that directory. A `.js` specifier also finds the `.ts`
/// source TypeScript compiles to it. Package and absolute specifiers
/// resolve to nothing unless handled by `resolve_with`.
#[cfg(test)]
pub fn resolve(from: &str, specifier: &str, known: &BTreeSet<&str>) -> Option<String> {
    resolve_with(from, specifier, known, &Resolver::default())
}

/// Resolves a relative specifier, `tsconfig.json` `paths`/`baseUrl` alias,
/// or workspace package import to an audited file in `known`.
pub fn resolve_with(
    from: &str,
    specifier: &str,
    known: &BTreeSet<&str>,
    resolver: &Resolver,
) -> Option<String> {
    let specifier = specifier.split(['?', '#']).next().unwrap_or(specifier);
    if specifier.starts_with("./")
        || specifier.starts_with("../")
        || specifier == "."
        || specifier == ".."
    {
        let base = normalize(&format!("{}/{specifier}", directory(from)))?;
        return find_candidate(&base, known);
    }
    if specifier.starts_with('/') {
        return None;
    }
    if let Some(found) = resolve_tsconfig_paths(specifier, known, resolver) {
        return Some(found);
    }
    if let Some(base_url) = &resolver.base_url {
        let joined = if base_url.is_empty() || base_url == "." {
            specifier.to_owned()
        } else {
            format!("{base_url}/{specifier}")
        };
        if let Some(base) = normalize(&joined)
            && let Some(found) = find_candidate(&base, known)
        {
            return Some(found);
        }
    }
    resolve_workspace(specifier, known, resolver)
}

fn find_candidate(base: &str, known: &BTreeSet<&str>) -> Option<String> {
    let mut candidates = vec![base.to_owned()];
    for extension in EXTENSIONS {
        candidates.push(format!("{base}.{extension}"));
    }
    for (written, source) in [
        ("js", "ts"),
        ("js", "tsx"),
        ("mjs", "mts"),
        ("cjs", "cts"),
        ("jsx", "tsx"),
    ] {
        if let Some(stem) = base.strip_suffix(&format!(".{written}")) {
            candidates.push(format!("{stem}.{source}"));
        }
    }
    for extension in EXTENSIONS {
        candidates.push(format!("{base}/index.{extension}"));
    }
    candidates
        .into_iter()
        .map(|candidate| candidate.trim_start_matches("./").to_owned())
        .find(|candidate| known.contains(candidate.as_str()))
}

fn resolve_tsconfig_paths(
    specifier: &str,
    known: &BTreeSet<&str>,
    resolver: &Resolver,
) -> Option<String> {
    let base_prefix = resolver
        .base_url
        .as_deref()
        .filter(|b| !b.is_empty() && *b != ".");
    for (pattern, targets) in &resolver.paths {
        let matched = if let Some((prefix, suffix)) = pattern.split_once('*') {
            specifier
                .strip_prefix(prefix)
                .and_then(|rest| rest.strip_suffix(suffix))
                .map(str::to_owned)
        } else if specifier == pattern {
            Some(String::new())
        } else {
            None
        };
        let Some(wildcard) = matched else {
            continue;
        };
        for target in targets {
            let expanded = target.replace('*', &wildcard);
            let joined = match base_prefix {
                Some(prefix) => format!("{prefix}/{expanded}"),
                None => expanded,
            };
            if let Some(base) = normalize(&joined)
                && let Some(found) = find_candidate(&base, known)
            {
                return Some(found);
            }
        }
    }
    None
}

fn resolve_workspace(
    specifier: &str,
    known: &BTreeSet<&str>,
    resolver: &Resolver,
) -> Option<String> {
    for (name, member) in &resolver.workspaces {
        if specifier == name {
            if let Some(entry) = &member.entry
                && let Some(base) = normalize(entry)
                && let Some(found) = find_candidate(&base, known)
            {
                return Some(found);
            }
            for fallback in [
                format!("{}/src/index", member.dir),
                format!("{}/index", member.dir),
            ] {
                if let Some(base) = normalize(&fallback)
                    && let Some(found) = find_candidate(&base, known)
                {
                    return Some(found);
                }
            }
        } else if let Some(subpath) = specifier
            .strip_prefix(name)
            .and_then(|s| s.strip_prefix('/'))
        {
            for candidate in [
                format!("{}/{subpath}", member.dir),
                format!("{}/src/{subpath}", member.dir),
            ] {
                if let Some(base) = normalize(&candidate)
                    && let Some(found) = find_candidate(&base, known)
                {
                    return Some(found);
                }
            }
        }
    }
    None
}

impl Resolver {
    pub fn discover(root: &Path) -> Self {
        let mut resolver = Self::default();
        for name in ["tsconfig.json", "jsconfig.json"] {
            let path = root.join(name);
            if let Ok(text) = fs::read_to_string(&path) {
                resolver.load_tsconfig(&text);
                break;
            }
        }
        resolver.load_workspaces(root);
        resolver
    }

    fn load_tsconfig(&mut self, text: &str) {
        let cleaned = strip_jsonc(text);
        let Ok(value) = serde_json::from_str::<serde_json::Value>(&cleaned) else {
            return;
        };
        let Some(opts) = value.get("compilerOptions").and_then(|v| v.as_object()) else {
            return;
        };
        if let Some(base_url) = opts.get("baseUrl").and_then(|v| v.as_str()) {
            self.base_url = normalize(base_url);
        }
        if let Some(paths) = opts.get("paths").and_then(|v| v.as_object()) {
            for (pattern, targets) in paths {
                if let Some(list) = targets.as_array() {
                    let strings: Vec<String> = list
                        .iter()
                        .filter_map(|item| item.as_str().map(str::to_owned))
                        .collect();
                    if !strings.is_empty() {
                        self.paths.insert(pattern.clone(), strings);
                    }
                }
            }
        }
    }

    fn load_workspaces(&mut self, root: &Path) {
        let mut patterns = Vec::new();
        if let Ok(text) = fs::read_to_string(root.join("package.json"))
            && let Ok(value) = serde_json::from_str::<serde_json::Value>(&text)
        {
            if let Some(list) = value.get("workspaces").and_then(|v| v.as_array()) {
                patterns.extend(list.iter().filter_map(|v| v.as_str().map(str::to_owned)));
            } else if let Some(list) = value
                .get("workspaces")
                .and_then(|v| v.get("packages"))
                .and_then(|v| v.as_array())
            {
                patterns.extend(list.iter().filter_map(|v| v.as_str().map(str::to_owned)));
            }
        }
        if let Ok(text) = fs::read_to_string(root.join("pnpm-workspace.yaml")) {
            for line in text.lines() {
                let trimmed = line.trim();
                if let Some(item) = trimmed.strip_prefix("- ") {
                    let item = item.trim().trim_matches(['\'', '"']);
                    if !item.is_empty() && !item.starts_with('!') {
                        patterns.push(item.to_owned());
                    }
                }
            }
        }
        for pattern in patterns {
            for member_dir in expand_workspace_pattern(root, &pattern) {
                let Ok(text) = fs::read_to_string(root.join(&member_dir).join("package.json"))
                else {
                    continue;
                };
                let Ok(value) = serde_json::from_str::<serde_json::Value>(&text) else {
                    continue;
                };
                let Some(name) = value.get("name").and_then(|v| v.as_str()) else {
                    continue;
                };
                let entry_rel = extract_package_entry(&value);
                let entry = entry_rel.and_then(|rel| normalize(&format!("{member_dir}/{rel}")));
                self.workspaces.insert(
                    name.to_owned(),
                    WorkspaceMember {
                        dir: member_dir,
                        entry,
                    },
                );
            }
        }
    }
}

fn expand_workspace_pattern(root: &Path, pattern: &str) -> Vec<String> {
    let pattern = pattern.trim_start_matches("./").trim_end_matches('/');
    if pattern.is_empty() || pattern.starts_with('!') {
        return Vec::new();
    }
    if let Some(prefix) = pattern.strip_suffix("/*") {
        let dir = if prefix.is_empty() {
            root.to_path_buf()
        } else {
            root.join(prefix)
        };
        let Ok(entries) = fs::read_dir(dir) else {
            return Vec::new();
        };
        let mut out = Vec::new();
        for entry in entries.flatten() {
            if entry.file_type().is_ok_and(|t| t.is_dir())
                && let Some(name) = entry.file_name().to_str()
                && !SKIP.contains(&name)
            {
                let rel = if prefix.is_empty() {
                    name.to_owned()
                } else {
                    format!("{prefix}/{name}")
                };
                out.push(rel);
            }
        }
        out.sort();
        return out;
    }
    if root.join(pattern).is_dir() {
        return vec![pattern.to_owned()];
    }
    Vec::new()
}

fn extract_package_entry(pkg: &serde_json::Value) -> Option<String> {
    if let Some(exports) = pkg.get("exports") {
        if let Some(s) = exports.as_str() {
            return Some(s.to_owned());
        }
        if let Some(dot) = exports.get(".") {
            if let Some(s) = dot.as_str() {
                return Some(s.to_owned());
            }
            for key in ["import", "default", "module", "require", "types"] {
                if let Some(s) = dot.get(key).and_then(|v| v.as_str()) {
                    return Some(s.to_owned());
                }
            }
        }
    }
    for key in ["module", "main"] {
        if let Some(s) = pkg.get(key).and_then(|v| v.as_str()) {
            return Some(s.to_owned());
        }
    }
    None
}

/// Strips `//` and `/* */` comments and trailing commas from JSONC so
/// `tsconfig.json` parses with `serde_json`.
fn strip_jsonc(input: &str) -> String {
    let bytes = input.as_bytes();
    let mut no_comments = Vec::with_capacity(bytes.len());
    let mut i = 0;
    let mut in_string = false;
    while i < bytes.len() {
        if in_string {
            no_comments.push(bytes[i]);
            if bytes[i] == b'\\' && i + 1 < bytes.len() {
                i += 1;
                no_comments.push(bytes[i]);
            } else if bytes[i] == b'"' {
                in_string = false;
            }
            i += 1;
            continue;
        }
        if bytes[i] == b'"' {
            in_string = true;
            no_comments.push(bytes[i]);
            i += 1;
        } else if bytes[i] == b'/' && i + 1 < bytes.len() && bytes[i + 1] == b'/' {
            i += 2;
            while i < bytes.len() && bytes[i] != b'\n' {
                i += 1;
            }
        } else if bytes[i] == b'/' && i + 1 < bytes.len() && bytes[i + 1] == b'*' {
            i += 2;
            while i + 1 < bytes.len() && !(bytes[i] == b'*' && bytes[i + 1] == b'/') {
                i += 1;
            }
            i = (i + 2).min(bytes.len());
        } else {
            no_comments.push(bytes[i]);
            i += 1;
        }
    }
    let mut out = Vec::with_capacity(no_comments.len());
    let mut j = 0;
    in_string = false;
    while j < no_comments.len() {
        if in_string {
            out.push(no_comments[j]);
            if no_comments[j] == b'\\' && j + 1 < no_comments.len() {
                j += 1;
                out.push(no_comments[j]);
            } else if no_comments[j] == b'"' {
                in_string = false;
            }
            j += 1;
            continue;
        }
        if no_comments[j] == b'"' {
            in_string = true;
            out.push(no_comments[j]);
            j += 1;
        } else if no_comments[j] == b',' {
            let mut k = j + 1;
            while k < no_comments.len() && no_comments[k].is_ascii_whitespace() {
                k += 1;
            }
            if k < no_comments.len() && matches!(no_comments[k], b'}' | b']') {
                j += 1;
            } else {
                out.push(no_comments[j]);
                j += 1;
            }
        } else {
            out.push(no_comments[j]);
            j += 1;
        }
    }
    String::from_utf8(out).unwrap_or_default()
}

/// Folds `.` and `..` segments. A path that climbs above the root is None.
fn normalize(path: &str) -> Option<String> {
    let mut parts: Vec<&str> = Vec::new();
    for segment in path.split('/') {
        match segment {
            "" | "." => {}
            ".." => {
                parts.pop()?;
            }
            other => parts.push(other),
        }
    }
    Some(parts.join("/"))
}

#[cfg(test)]
mod tests {
    use super::*;

    #[test]
    fn relative_specifiers_resolve_like_node_and_typescript() {
        let known: BTreeSet<&str> = ["src/a.js", "src/b.ts", "src/lib/index.mjs", "top.js"]
            .into_iter()
            .collect();
        assert_eq!(
            resolve("src/x.js", "./a.js", &known).as_deref(),
            Some("src/a.js")
        );
        assert_eq!(
            resolve("src/x.js", "./a", &known).as_deref(),
            Some("src/a.js")
        );
        assert_eq!(
            resolve("src/x.ts", "./b.js", &known).as_deref(),
            Some("src/b.ts")
        );
        assert_eq!(
            resolve("src/x.js", "./lib", &known).as_deref(),
            Some("src/lib/index.mjs")
        );
        assert_eq!(
            resolve("src/x.js", "../top.js", &known).as_deref(),
            Some("top.js")
        );
        assert_eq!(resolve("src/x.js", "../../out.js", &known), None);
        assert_eq!(resolve("src/x.js", "react", &known), None);
        assert_eq!(resolve("src/x.js", "./missing", &known), None);
    }

    #[test]
    fn tsconfig_paths_base_url_and_workspaces_resolve() {
        let known: BTreeSet<&str> = [
            "src/shared/auth.ts",
            "src/config.ts",
            "packages/shared/src/index.ts",
            "packages/shared/src/db.ts",
        ]
        .into_iter()
        .collect();
        let mut resolver = Resolver::default();
        resolver.load_tsconfig(
            r#"{
              // JSONC comment
              "compilerOptions": {
                "baseUrl": ".",
                "paths": {
                  "@shared/*": ["src/shared/*"],
                  "@config": ["src/config.ts"],
                },
              },
            }"#,
        );
        resolver.workspaces.insert(
            "@org/shared".to_owned(),
            WorkspaceMember {
                dir: "packages/shared".to_owned(),
                entry: Some("packages/shared/src/index.ts".to_owned()),
            },
        );
        assert_eq!(
            resolve_with("src/app.ts", "@shared/auth", &known, &resolver).as_deref(),
            Some("src/shared/auth.ts")
        );
        assert_eq!(
            resolve_with("src/app.ts", "@config", &known, &resolver).as_deref(),
            Some("src/config.ts")
        );
        assert_eq!(
            resolve_with("src/app.ts", "src/shared/auth", &known, &resolver).as_deref(),
            Some("src/shared/auth.ts")
        );
        assert_eq!(
            resolve_with("src/app.ts", "@org/shared", &known, &resolver).as_deref(),
            Some("packages/shared/src/index.ts")
        );
        assert_eq!(
            resolve_with("src/app.ts", "@org/shared/db", &known, &resolver).as_deref(),
            Some("packages/shared/src/db.ts")
        );
    }

    #[test]
    fn tests_are_recognised_by_name_or_directory() {
        assert!(is_test("src/a.test.js"));
        assert!(is_test("apps/web/test/a.js"));
        assert!(is_test("src/__tests__/a.ts"));
        assert!(!is_test("src/testing.js"));
        assert!(!is_test("test.js"));
    }
}
