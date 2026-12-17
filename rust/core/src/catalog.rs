//! Language-neutral finding and truss descriptor contracts shared by every
//! native checker. Each language crate defines its own catalog enum and
//! implements [`TrussSpec`] so [`crate::run`] and [`crate::map`] assemble
//! identical artifacts without knowing any single language's rules.

use std::fmt;

/// One reported occurrence of a truss.
#[derive(Clone, Debug, PartialEq, Eq, PartialOrd, Ord)]
pub struct Finding {
    /// The workspace-relative file it was found in, when it has one.
    pub file: Option<String>,
    /// The line in that file; findings of a file list in source order.
    pub line: u32,
    /// The reader-facing row.
    pub text: String,
    /// The path of the module or unit it belongs to, when it has one.
    pub module: Option<String>,
    /// What a baseline counts it by. A finding without a key has no allowance.
    pub key: Option<String>,
}

impl fmt::Display for Finding {
    fn fmt(&self, f: &mut fmt::Formatter<'_>) -> fmt::Result {
        f.write_str(&self.text)
    }
}

/// Metadata every native truss provides to the shared runner, baseline
/// recorder, and map bundle builder.
pub trait TrussSpec: Copy + Eq {
    fn code(self) -> &'static str;
    fn title(self) -> &'static str;
    fn rule(self) -> &'static str;
    fn fix(self) -> &'static str;
    fn control(self) -> &'static str;

    /// The second segment of `language.family.rule-name`.
    fn family(self) -> &'static str {
        self.code().split('.').nth(1).unwrap_or_default()
    }
}
