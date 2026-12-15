//! `overtruss-node.json` at the audit root. Every key is optional: a root
//! without the file runs the checks that need no declaration, with the
//! shared defaults, and lists the others as not applicable.

use serde::Deserialize;
use std::collections::BTreeMap;

pub const CONFIG_NAME: &str = "overtruss-node.json";

/// The shared default of `architecture.file-size-limit`.
const FILE_LINES: usize = 1000;
/// The shared upper bound of `architecture.file-size-limit`.
const MAX_FILE_LINES: usize = i32::MAX as usize;
/// The default of the JVM frontend's parameter limit, shared here.
const MAX_PARAMETERS: usize = 7;

#[derive(Debug, PartialEq, Eq)]
pub struct Config {
    pub file_lines: usize,
    pub max_parameters: usize,
    /// Whether a comment inside an otherwise empty catch block counts as
    /// handling it. Off by default, matching the JVM rule.
    pub catch_comment_explains: bool,
    /// Whether `import type` and `export type` also count against
    /// `forbid-imports` boundaries. Off by default.
    pub forbid_type_imports: bool,
    /// Root-relative path prefixes whose files may read `process.env`.
    /// `None` when the project declares no entrypoints.
    pub entrypoints: Option<Vec<String>>,
    /// Source path prefix to the targets it may not import: a root-relative
    /// path prefix, or a package name. `None` when no boundary is declared.
    pub forbid_imports: Option<BTreeMap<String, Vec<String>>>,
    /// Root-relative path prefixes the audit does not read.
    pub exclude: Vec<String>,
}

impl Default for Config {
    fn default() -> Self {
        Self {
            file_lines: FILE_LINES,
            max_parameters: MAX_PARAMETERS,
            catch_comment_explains: false,
            forbid_type_imports: false,
            entrypoints: None,
            forbid_imports: None,
            exclude: Vec::new(),
        }
    }
}

#[derive(Deserialize)]
#[serde(deny_unknown_fields, rename_all = "kebab-case")]
struct RawConfig {
    file_lines: Option<i64>,
    max_parameters: Option<i64>,
    catch_comment_explains: Option<bool>,
    forbid_type_imports: Option<bool>,
    entrypoints: Option<Vec<String>>,
    forbid_imports: Option<BTreeMap<String, Vec<String>>>,
    exclude: Option<Vec<String>>,
}

impl Config {
    pub fn parse(text: &str) -> Result<Self, String> {
        let raw: RawConfig =
            serde_json::from_str(text).map_err(|error| format!("{CONFIG_NAME}: {error}"))?;
        let bounded = |key: &str, value: Option<i64>, default: usize, max: usize| match value {
            Some(v) if v < 1 || usize::try_from(v).is_err_and(|_| true) => Err(format!(
                "{CONFIG_NAME}: {key}: expected an integer between 1 and {max}"
            )),
            Some(v) => {
                let n = usize::try_from(v).unwrap_or(usize::MAX);
                if n > max {
                    Err(format!(
                        "{CONFIG_NAME}: {key}: expected an integer between 1 and {max}"
                    ))
                } else {
                    Ok(n)
                }
            }
            None => Ok(default),
        };
        let paths = |key: &str, values: &[String]| {
            for (index, path) in values.iter().enumerate() {
                if path.is_empty() || path.starts_with('/') || path.contains("..") {
                    return Err(format!(
                        "{CONFIG_NAME}: {key}[{index}]: expected a root-relative path such as \"src/server\", got \"{path}\""
                    ));
                }
            }
            Ok(())
        };
        if let Some(entrypoints) = &raw.entrypoints {
            paths("entrypoints", entrypoints)?;
        }
        if let Some(exclude) = &raw.exclude {
            paths("exclude", exclude)?;
        }
        if let Some(boundaries) = &raw.forbid_imports {
            for (source, targets) in boundaries {
                paths("forbid-imports", std::slice::from_ref(source))?;
                if targets.is_empty() {
                    return Err(format!(
                        "{CONFIG_NAME}: forbid-imports.{source}: expected a list of path prefixes or package names"
                    ));
                }
                for target in targets {
                    let pattern = target.strip_prefix('!').unwrap_or(target);
                    if pattern.is_empty()
                        || pattern.starts_with('!')
                        || pattern.starts_with('/')
                        || pattern.contains("..")
                    {
                        return Err(format!(
                            "{CONFIG_NAME}: forbid-imports.{source}: invalid target \"{target}\""
                        ));
                    }
                }
            }
        }
        Ok(Self {
            file_lines: bounded("file-lines", raw.file_lines, FILE_LINES, MAX_FILE_LINES)?,
            max_parameters: bounded(
                "max-parameters",
                raw.max_parameters,
                MAX_PARAMETERS,
                MAX_FILE_LINES,
            )?,
            catch_comment_explains: raw.catch_comment_explains.unwrap_or(false),
            forbid_type_imports: raw.forbid_type_imports.unwrap_or(false),
            entrypoints: raw.entrypoints,
            forbid_imports: raw.forbid_imports,
            exclude: raw.exclude.unwrap_or_default(),
        })
    }
}

/// Whether `path` equals `prefix` or sits beneath it, by whole segments.
pub fn under(path: &str, prefix: &str) -> bool {
    let prefix = prefix.trim_end_matches('/');
    path == prefix
        || path
            .strip_prefix(prefix)
            .is_some_and(|rest| rest.starts_with('/'))
}

#[cfg(test)]
mod tests {
    use super::*;

    #[test]
    fn an_empty_config_takes_the_defaults() {
        assert_eq!(Config::parse("{}").unwrap(), Config::default());
    }

    #[test]
    fn unknown_keys_and_bad_values_are_invalid() {
        assert!(Config::parse(r#"{"colours": []}"#).is_err());
        assert!(Config::parse(r#"{"file-lines": 0}"#).is_err());
        assert!(Config::parse(r#"{"entrypoints": ["/abs"]}"#).is_err());
        assert!(Config::parse(r#"{"forbid-imports": {"src": []}}"#).is_err());
        assert!(Config::parse(r#"{"forbid-imports": {"web": ["!"]}}"#).is_err());
        assert!(Config::parse(r#"{"forbid-imports": {"web": ["!/abs"]}}"#).is_err());
        assert!(Config::parse(r#"{"forbid-imports": {"web": ["!../x"]}}"#).is_err());
        assert!(Config::parse(r#"{"forbid-imports": {"web": ["src", "!src/shared"]}}"#).is_ok());
    }

    #[test]
    fn malformed_negated_boundary_targets_are_rejected() {
        for target in [
            "",
            "!",
            "!!src",
            "/abs",
            "!/abs",
            "../src",
            "!src/../private",
        ] {
            let text = serde_json::json!({"forbid-imports": {"web": [target]}}).to_string();
            assert!(Config::parse(&text).is_err(), "accepted target {target:?}");
        }
        let text = serde_json::json!({
            "forbid-imports": {"web": ["src", "!src/shared", "node:fs", "!node:fs/promises", "@org/pkg", "!@org/pkg/shared"]}
        })
        .to_string();
        assert!(Config::parse(&text).is_ok());
    }

    #[test]
    fn under_matches_whole_segments() {
        assert!(under("src/a.js", "src"));
        assert!(under("src/a.js", "src/"));
        assert!(under("src/a.js", "src/a.js"));
        assert!(!under("srcx/a.js", "src"));
    }
}
