//! The web catalog: the implemented checks, each a truss code the whole
//! pipeline shares with the other producers. Findings carry keys, so both
//! count by site and take a shrink-only baseline where one applies.

use std::ffi::OsStr;

#[derive(Copy, Clone, Debug, PartialEq, Eq)]
pub enum Truss {
    /// `css.design.type-scale`: every raw font size is one of the sizes the
    /// project declares.
    TypeScale,
    /// `css.design.type-weight-set`: every raw font weight is one of the
    /// weights the project declares.
    TypeWeightSet,
    /// `css.design.tokens-defined`: every custom-property reference names a
    /// token defined somewhere in the audited tree.
    TokensDefined,
}

impl Truss {
    /// The truss's words for a baseline header: code, title and rule in
    /// one bundle, handed to the shared recorder exactly once.
    pub fn words(&self) -> overtruss_core::baseline::Words<'_> {
        overtruss_core::baseline::Words {
            code: self.code(),
            title: self.title(),
            rule: self.rule(),
        }
    }

    pub const ALL: [Self; 3] = [Self::TypeScale, Self::TypeWeightSet, Self::TokensDefined];

    pub fn parse(input: &OsStr) -> Option<Self> {
        Self::ALL.into_iter().find(|truss| input == truss.code())
    }

    pub fn code(self) -> &'static str {
        match self {
            Self::TypeScale => "css.design.type-scale",
            Self::TypeWeightSet => "css.design.type-weight-set",
            Self::TokensDefined => "css.design.tokens-defined",
        }
    }

    pub fn title(self) -> &'static str {
        match self {
            Self::TypeScale => "Font sizes stay within the declared type scale",
            Self::TypeWeightSet => "Font weights stay within the declared weight set",
            Self::TokensDefined => "Custom-property references resolve to defined tokens",
        }
    }

    pub fn rule(self) -> &'static str {
        match self {
            Self::TypeScale => {
                "Every font size, written as a longhand or inside the font shorthand, is one of the sizes the project declares in overtruss-web.json."
            }
            Self::TypeWeightSet => {
                "Every font weight, written as a longhand or inside the font shorthand, is one of the weights the project declares in overtruss-web.json."
            }
            Self::TokensDefined => {
                "Every custom-property reference, written as a var() in CSS or inside a TypeScript, JavaScript or JSX string, names a token defined somewhere in the audited tree."
            }
        }
    }

    pub fn fix(self) -> &'static str {
        match self {
            Self::TypeScale => {
                "Use a declared size, or add the size to font-sizes in overtruss-web.json when the design system changes."
            }
            Self::TypeWeightSet => {
                "Use a declared weight, or add the weight to font-weights in overtruss-web.json when the design system changes."
            }
            Self::TokensDefined => {
                "Define the custom property in a stylesheet or script, or correct the reference's name; narrow the check with token-prefixes in overtruss-web.json if part of the tree is outside the system."
            }
        }
    }

    /// The second segment of the code.
    pub fn family(self) -> &'static str {
        self.code().split('.').nth(1).unwrap_or_default()
    }

    /// Whether `check` holds the check to a recorded baseline. The two font
    /// checks are ratchets. The token check is structural: every unresolved
    /// reference counts, so it takes no baseline.
    pub fn takes_baseline(self) -> bool {
        !matches!(self, Self::TokensDefined)
    }
}

#[cfg(test)]
mod tests {
    use super::*;

    #[test]
    fn every_truss_is_listed_once_by_its_code() {
        let codes: Vec<_> = Truss::ALL.iter().map(|truss| truss.code()).collect();
        assert_eq!(
            codes,
            [
                "css.design.type-scale",
                "css.design.type-weight-set",
                "css.design.tokens-defined",
            ]
        );
        for code in &codes {
            assert_eq!(
                Truss::parse(std::ffi::OsStr::new(code)),
                Truss::ALL
                    .iter()
                    .find(|truss| truss.code() == *code)
                    .copied()
            );
        }
    }

    #[test]
    fn the_ratchets_take_a_baseline_and_the_token_check_takes_none() {
        assert!(Truss::TypeScale.takes_baseline());
        assert!(Truss::TypeWeightSet.takes_baseline());
        assert!(!Truss::TokensDefined.takes_baseline());
    }
}
