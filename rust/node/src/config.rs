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

#[derive(Clone, Debug, PartialEq, Eq)]
pub struct RestrictedImport {
    pub files: Vec<String>,
    pub except: Vec<String>,
    pub module: String,
    pub name: String,
    pub reason: String,
}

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
    /// Named import restrictions (`typescript.architecture.restricted-named-imports`).
    pub restricted_imports: Option<Vec<RestrictedImport>>,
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
            restricted_imports: None,
            exclude: Vec::new(),
        }
    }
}

#[derive(Deserialize)]
#[serde(deny_unknown_fields)]
struct RawRestrictedImport {
    files: Vec<String>,
    except: Option<Vec<String>>,
    module: String,
    name: String,
    reason: String,
}

#[derive(Deserialize)]
#[serde(deny_unknown_fields, rename_all = "kebab-case")]
struct RawConfig {
    #[serde(alias = "file_lines")]
    file_lines: Option<i64>,
    #[serde(alias = "max_parameters")]
    max_parameters: Option<i64>,
    #[serde(alias = "catch_comment_explains")]
    catch_comment_explains: Option<bool>,
    #[serde(alias = "forbid_type_imports")]
    forbid_type_imports: Option<bool>,
    entrypoints: Option<Vec<String>>,
    #[serde(alias = "forbid_imports")]
    forbid_imports: Option<BTreeMap<String, Vec<String>>>,
    #[serde(alias = "restricted_imports")]
    restricted_imports: Option<Vec<RawRestrictedImport>>,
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
        let restricted_imports = match raw.restricted_imports {
            Some(list) => {
                if list.is_empty() {
                    return Err(format!(
                        "{CONFIG_NAME}: restricted-imports: expected at least one policy entry"
                    ));
                }
                let mut parsed = Vec::with_capacity(list.len());
                for item in list {
                    parsed.push(validate_restricted_import(item)?);
                }
                Some(parsed)
            }
            None => None,
        };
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
            restricted_imports,
            exclude: raw.exclude.unwrap_or_default(),
        })
    }

    /// Parses a standalone policy JSON file (`files`, `module`, `name`, `reason`, optional `except`).
    pub fn parse_restricted_policy(text: &str) -> Result<Self, String> {
        let raw: RawRestrictedImport = serde_json::from_str(text).map_err(|_| {
            "Expected a policy with files, module, name, reason and optional except patterns"
                .to_owned()
        })?;
        let rule = validate_restricted_import(raw)?;
        Ok(Self {
            restricted_imports: Some(vec![rule]),
            ..Self::default()
        })
    }
}

fn validate_restricted_import(raw: RawRestrictedImport) -> Result<RestrictedImport, String> {
    let except = raw.except.unwrap_or_default();
    if raw.files.is_empty()
        || raw
            .files
            .iter()
            .any(|s| s.is_empty() || s.starts_with('/') || s.contains(".."))
        || except
            .iter()
            .any(|s| s.is_empty() || s.starts_with('/') || s.contains(".."))
        || raw.module.trim().is_empty()
        || raw.name.trim().is_empty()
        || raw.reason.trim().is_empty()
    {
        return Err(
            "Expected a policy with files, module, name, reason and optional except patterns"
                .to_owned(),
        );
    }
    Ok(RestrictedImport {
        files: raw.files,
        except,
        module: raw.module,
        name: raw.name,
        reason: raw.reason,
    })
}

/// Whether `path` matches a path prefix (`src/ui`) or a glob pattern (`**/*.{js,tsx}`).
pub fn matches_pattern(path: &str, pattern: &str) -> bool {
    if !pattern.contains(['*', '?', '{']) {
        return under(path, pattern);
    }
    for expanded in expand_braces(pattern) {
        if glob_match(&expanded, path) {
            return true;
        }
    }
    false
}

fn expand_braces(pattern: &str) -> Vec<String> {
    if let Some(open) = pattern.find('{')
        && let Some(rel_close) = pattern[open + 1..].find('}')
    {
        let close = open + 1 + rel_close;
        let prefix = &pattern[..open];
        let suffix = &pattern[close + 1..];
        return pattern[open + 1..close]
            .split(',')
            .flat_map(|alt| expand_braces(&format!("{prefix}{alt}{suffix}")))
            .collect();
    }
    vec![pattern.to_owned()]
}

fn glob_match(pattern: &str, text: &str) -> bool {
    let pat_segs: Vec<&str> = pattern.split('/').collect();
    let txt_segs: Vec<&str> = text.split('/').collect();
    glob_segments(&pat_segs, &txt_segs)
}

fn glob_segments(pat: &[&str], txt: &[&str]) -> bool {
    match pat.first() {
        None => txt.is_empty(),
        Some(&"**") => {
            glob_segments(&pat[1..], txt) || (!txt.is_empty() && glob_segments(pat, &txt[1..]))
        }
        Some(seg) => {
            !txt.is_empty()
                && segment_match(seg.as_bytes(), txt[0].as_bytes())
                && glob_segments(&pat[1..], &txt[1..])
        }
    }
}

fn segment_match(pat: &[u8], txt: &[u8]) -> bool {
    match pat.first() {
        None => txt.is_empty(),
        Some(b'*') => {
            segment_match(&pat[1..], txt) || (!txt.is_empty() && segment_match(pat, &txt[1..]))
        }
        Some(b'?') => !txt.is_empty() && segment_match(&pat[1..], &txt[1..]),
        Some(&ch) => txt.first() == Some(&ch) && segment_match(&pat[1..], &txt[1..]),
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
