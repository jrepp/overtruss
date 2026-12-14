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
    pub target: String,
    pub line: u32,
    pub kind: ImportKind,
}

#[derive(Debug, Default)]
pub struct Tree {
    /// Root-relative, forward-slash path to the facts of that file.
    pub files: BTreeMap<String, FileFacts>,
    /// Each file's relative imports that resolve to another audited file.
    pub edges: BTreeMap<String, Vec<Edge>>,
    /// Files that could not be read or parsed.
    pub errors: Vec<String>,
}

pub fn load(root: &Path, config: &Config) -> Result<Tree, String> {
    let mut paths = Vec::new();
    walk(root, root, config, &mut paths).map_err(|error| format!("{}: {error}", root.display()))?;
    paths.sort();
    let mut tree = Tree::default();
    for path in paths {
        match fs::read_to_string(root.join(&path)) {
            Ok(source) => match facts::read(&source, &path) {
                Ok(found) => {
                    tree.files.insert(path, found);
                }
                Err(error) => tree.errors.push(error),
            },
            Err(error) => tree.errors.push(format!("{path}: {error}")),
        }
    }
    let known: BTreeSet<&str> = tree.files.keys().map(String::as_str).collect();
    let mut edges = BTreeMap::new();
    for (path, found) in &tree.files {
        let resolved: Vec<Edge> = found
            .imports
            .iter()
            .filter_map(|import| {
                Some(Edge {
                    target: resolve(path, &import.specifier, &known)?,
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
/// resolve to nothing.
pub fn resolve(from: &str, specifier: &str, known: &BTreeSet<&str>) -> Option<String> {
    if !(specifier.starts_with("./")
        || specifier.starts_with("../")
        || specifier == "."
        || specifier == "..")
    {
        return None;
    }
    let specifier = specifier.split(['?', '#']).next().unwrap_or(specifier);
    let base = normalize(&format!("{}/{specifier}", directory(from)))?;
    let mut candidates = vec![base.clone()];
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
    fn tests_are_recognised_by_name_or_directory() {
        assert!(is_test("src/a.test.js"));
        assert!(is_test("apps/web/test/a.js"));
        assert!(is_test("src/__tests__/a.ts"));
        assert!(!is_test("src/testing.js"));
        assert!(!is_test("test.js"));
    }
}
