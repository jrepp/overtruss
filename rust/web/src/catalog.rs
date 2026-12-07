//! The web catalog: the implemented checks, each a truss code the whole
//! pipeline shares with the other producers. Findings carry keys, so both
//! count by site and take a shrink-only baseline.

use std::ffi::OsStr;

#[derive(Copy, Clone, Debug, PartialEq, Eq)]
pub enum Truss {
    /// `css.design.type-scale`: every raw font size is one of the sizes the
    /// project declares.
    TypeScale,
    /// `css.design.type-weight-set`: every raw font weight is one of the
    /// weights the project declares.
    TypeWeightSet,
}

impl Truss {
    pub const ALL: [Self; 2] = [Self::TypeScale, Self::TypeWeightSet];

    pub fn parse(input: &OsStr) -> Option<Self> {
        Self::ALL.into_iter().find(|truss| input == truss.code())
    }

    pub fn code(self) -> &'static str {
        match self {
            Self::TypeScale => "css.design.type-scale",
            Self::TypeWeightSet => "css.design.type-weight-set",
        }
    }

    pub fn title(self) -> &'static str {
        match self {
            Self::TypeScale => "Font sizes stay within the declared type scale",
            Self::TypeWeightSet => "Font weights stay within the declared weight set",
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
        }
    }

    /// Both checks count findings by site, so both take a baseline.
    pub fn keyed(self) -> bool {
        true
    }
}
