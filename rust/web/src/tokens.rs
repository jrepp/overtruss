//! The `css.design.tokens-defined` check: every custom-property reference
//! in the audited tree — a `var()` in a stylesheet, or one written inside
//! a TypeScript/JavaScript string or a JSX attribute value — names a token
//! defined somewhere the audit reads, so a locked design system is
//! enforced instead of suggested. Definitions are the `--name:`
//! declarations of the stylesheets and the quoted `--name` literals of the
//! scripts; a reference resolves against every file, so a token can be
//! declared in CSS and used in a component, or the reverse.

use crate::config::Config;
use crate::css;
use crate::js;
use overtruss_core::catalog::Finding;
use std::collections::BTreeSet;

/// The custom-property facts of one audited file: the names it defines and
/// the references it writes. Facts stay per file until `resolve`, where a
/// reference in one file may match a definition in another.
#[derive(Debug, Default)]
pub struct TokenFacts {
    /// The audit-root-relative path the facts came from.
    pub file: String,
    /// The names the file declares, each as written with its `--` prefix.
    pub definitions: BTreeSet<String>,
    /// Every `var(--name)` occurrence the file writes, in source order.
    pub references: Vec<Reference>,
}

impl TokenFacts {
    /// Empty facts for one file.
    pub fn for_file(file: &str) -> Self {
        Self {
            file: file.to_owned(),
            ..Default::default()
        }
    }

    /// Records a definition when a whole literal names a custom property:
    /// a quoted object key, a `setProperty` argument, a template literal
    /// without expressions. A name built from parts (`--x-${n}`) never is
    /// one, because a template with expressions never reaches this.
    pub fn define(&mut self, literal: &str) {
        if is_custom_property_name(literal) {
            self.definitions.insert(literal.to_owned());
        }
    }
}

/// One `var(--name)` occurrence: the name as written, `--` prefix
/// included, and the source line it is written on.
#[derive(Debug)]
pub struct Reference {
    pub name: String,
    pub line: u32,
}

/// Whether a whole value names a custom property: `--` plus at least one
/// name character. `--` alone is the empty name and names nothing.
pub fn is_custom_property_name(value: &str) -> bool {
    let name = value.as_bytes();
    name.len() > 2
        && name[0] == b'-'
        && name[1] == b'-'
        && name[2..].iter().all(|byte| is_name_byte(*byte))
}

/// Whether a byte can appear in a custom-property name: an ASCII letter or
/// digit, `-`, `_`, an escape, or any non-ASCII byte. Every other byte
/// ends the name, so `var(--x, 1px)` reads `--x`.
pub(crate) fn is_name_byte(byte: u8) -> bool {
    byte.is_ascii_alphanumeric() || byte == b'-' || byte == b'_' || byte == b'\\' || byte >= 0x80
}

/// What one scan of the audited tree concluded: the findings held against
/// the whole tree, and one error per file that did not parse. Both at once
/// is the partial shape the JVM and TypeScript frontends report: the files
/// that parsed still yield findings while the outcome is not run.
#[derive(Debug, Default)]
pub struct Scanned {
    pub findings: Vec<Finding>,
    pub errors: Vec<String>,
}

/// Reads the facts of every stylesheet and script, then holds each
/// reference against the names the whole tree defines. A file that does
/// not parse yields no facts and one error naming the file.
pub fn scan(sheets: &[(String, String)], scripts: &[(String, String)], config: &Config) -> Scanned {
    let mut facts = Vec::new();
    let mut errors = Vec::new();
    for (file, source) in sheets {
        match css::token_facts(source, file) {
            Ok(sheet_facts) => facts.push(sheet_facts),
            Err(error) => errors.push(error),
        }
    }
    for (file, source) in scripts {
        match js::token_facts(source, file) {
            Ok(script_facts) => facts.push(script_facts),
            Err(error) => errors.push(error),
        }
    }
    Scanned {
        findings: resolve(&facts, config),
        errors,
    }
}

/// One finding per reference without a definition anywhere in the audited
/// tree, in file and line order. The key is line-free, so reordering
/// source never churns anything.
pub fn resolve(facts: &[TokenFacts], config: &Config) -> Vec<Finding> {
    let defined: BTreeSet<&str> = facts
        .iter()
        .flat_map(|facts| facts.definitions.iter().map(String::as_str))
        .collect();
    let mut findings = Vec::new();
    for file_facts in facts {
        for reference in &file_facts.references {
            if !config.checks_token(&reference.name) {
                continue;
            }
            if defined.contains(reference.name.as_str()) {
                continue;
            }
            findings.push(Finding {
                file: Some(file_facts.file.clone()),
                line: reference.line,
                text: format!(
                    "{} var({}) resolves to no definition",
                    file_facts.file, reference.name
                ),
                module: None,
                key: Some(format!("{} var({})", file_facts.file, reference.name)),
            });
        }
    }
    findings.sort_by(|a, b| {
        (a.file.as_deref().unwrap_or_default(), a.line, &a.text).cmp(&(
            b.file.as_deref().unwrap_or_default(),
            b.line,
            &b.text,
        ))
    });
    findings
}

#[cfg(test)]
mod tests {
    use super::*;

    fn config(text: &str) -> Config {
        Config::parse(text).unwrap()
    }

    fn keys(findings: &[Finding]) -> Vec<String> {
        findings
            .iter()
            .map(|finding| finding.key.clone().unwrap())
            .collect()
    }

    fn facts(file: &str, definitions: &[&str], references: &[(&str, u32)]) -> TokenFacts {
        let mut file_facts = TokenFacts::for_file(file);
        file_facts
            .definitions
            .extend(definitions.iter().map(|name| name.to_string()));
        file_facts.references = references
            .iter()
            .map(|(name, line)| Reference {
                name: name.to_string(),
                line: *line,
            })
            .collect();
        file_facts
    }

    const SCALE: &str = r#"{"font-sizes": ["16px"], "font-weights": [400]}"#;

    #[test]
    fn a_reference_resolves_to_a_definition_in_another_file() {
        let tree = [
            facts("styles/theme.css", &["--color-canvas"], &[]),
            facts(
                "src/Card.tsx",
                &[],
                &[("--color-canvas", 4), ("--color-ink", 5)],
            ),
        ];
        let findings = resolve(&tree, &config(SCALE));
        assert_eq!(
            findings
                .iter()
                .map(|finding| finding.text.as_str())
                .collect::<Vec<_>>(),
            ["src/Card.tsx var(--color-ink) resolves to no definition"]
        );
        assert_eq!(keys(&findings), ["src/Card.tsx var(--color-ink)"]);
        assert_eq!(findings[0].line, 5);
        assert_eq!(findings[0].file.as_deref(), Some("src/Card.tsx"));
    }

    #[test]
    fn a_script_definition_resolves_a_stylesheet_reference() {
        let tree = [
            facts("src/tokens.ts", &["--space-4"], &[]),
            facts("styles/app.css", &[], &[("--space-4", 3)]),
        ];
        assert!(resolve(&tree, &config(SCALE)).is_empty());
    }

    #[test]
    fn every_unresolved_reference_is_one_finding() {
        // Two occurrences of the same missing token are two findings; the
        // check is structural, not a ratchet, so nothing is deduped.
        let tree = [facts(
            "site.css",
            &[],
            &[("--missing", 1), ("--missing", 6)],
        )];
        let findings = resolve(&tree, &config(SCALE));
        assert_eq!(findings.len(), 2);
        assert_eq!(
            findings
                .iter()
                .map(|finding| finding.line)
                .collect::<Vec<_>>(),
            [1, 6]
        );
        assert_eq!(keys(&findings), ["site.css var(--missing)"; 2]);
    }

    #[test]
    fn a_prefix_list_narrows_which_references_are_checked() {
        let prefix_config = config(
            r#"{"font-sizes": ["16px"], "font-weights": [400], "token-prefixes": ["--fs"]}"#,
        );
        let tree = [facts(
            "site.css",
            &[],
            &[("--fs-missing", 1), ("--space-missing", 2)],
        )];
        let findings = resolve(&tree, &prefix_config);
        assert_eq!(keys(&findings), ["site.css var(--fs-missing)"]);
        // Without prefixes every `--name` is checked.
        let findings = resolve(&tree, &config(SCALE));
        assert_eq!(findings.len(), 2);
    }

    #[test]
    fn a_literal_is_a_name_only_when_it_is_one() {
        assert!(is_custom_property_name("--scale-body"));
        assert!(is_custom_property_name("--x"));
        assert!(is_custom_property_name("--a_b-1"));
        for not_a_name in ["", "-", "--", "--a b", "--a)", "--a,b", "scale"] {
            assert!(
                !is_custom_property_name(not_a_name),
                "{not_a_name} is not a name"
            );
        }
    }

    #[test]
    fn define_records_only_whole_names() {
        let mut file_facts = TokenFacts::for_file("src/t.ts");
        file_facts.define("--color-canvas");
        file_facts.define("--");
        file_facts.define("canvas");
        file_facts.define("--color canvas");
        assert_eq!(
            file_facts
                .definitions
                .iter()
                .map(String::as_str)
                .collect::<Vec<_>>(),
            ["--color-canvas"]
        );
    }
}
