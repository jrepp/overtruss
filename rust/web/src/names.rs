//! The custom-property vocabulary shared by the scanners and the token
//! check: the per-file facts a scan yields — a stylesheet also records each
//! definition's value, which the font checks resolve `var()` slots through
//! — and the name rules both the CSS and the TypeScript/JavaScript readers
//! apply. One definition, so a reference written in either language
//! resolves by the same name rules.

use std::collections::{BTreeMap, BTreeSet};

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
    /// The values the file's `--name:` declarations write, keyed by name as
    /// written with its `--` prefix, as the canonical text the CSS parser
    /// prints. A stylesheet fills this; a script leaves it empty — a value
    /// set from TypeScript or JavaScript is not readable, so script
    /// definitions stay name-only and never resolve a `var()` slot's value.
    pub values: BTreeMap<String, String>,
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
