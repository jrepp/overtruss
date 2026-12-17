//! The Node.js catalog: each check a truss code the whole pipeline shares
//! with the other producers. The codes use the `javascript` language of the
//! shared catalog; the checker reads TypeScript sources with the same rules.

use overtruss_core::catalog::TrussSpec;
use std::ffi::OsStr;

#[derive(Copy, Clone, Debug, PartialEq, Eq)]
pub enum Truss {
    AcyclicModules,
    FileSizeLimit,
    LayeredImports,
    ParameterLimit,
    EmptyCatch,
    ReadAtEntrypoints,
    RestrictedNamedImports,
    ValidatedResponseParse,
}

impl Truss {
    pub const ALL: [Self; 8] = [
        Self::AcyclicModules,
        Self::FileSizeLimit,
        Self::LayeredImports,
        Self::ParameterLimit,
        Self::EmptyCatch,
        Self::ReadAtEntrypoints,
        Self::RestrictedNamedImports,
        Self::ValidatedResponseParse,
    ];

    pub fn parse(input: &OsStr) -> Option<Self> {
        Self::ALL.into_iter().find(|truss| input == truss.code())
    }

    pub fn words(&self) -> overtruss_core::baseline::Words<'_> {
        overtruss_core::baseline::words(*self)
    }

    pub fn code(self) -> &'static str {
        match self {
            Self::AcyclicModules => "javascript.architecture.acyclic-modules",
            Self::FileSizeLimit => "javascript.architecture.file-size-limit",
            Self::LayeredImports => "javascript.architecture.layered-imports",
            Self::ParameterLimit => "javascript.complexity.parameter-limit",
            Self::EmptyCatch => "javascript.errors.empty-catch",
            Self::ReadAtEntrypoints => "javascript.configuration.read-at-entrypoints",
            Self::RestrictedNamedImports => "typescript.architecture.restricted-named-imports",
            Self::ValidatedResponseParse => "typescript.contract.validated-response-parse",
        }
    }

    pub fn title(self) -> &'static str {
        match self {
            Self::AcyclicModules => "Modules do not import each other in a cycle",
            Self::FileSizeLimit => "Source files stay under the line limit",
            Self::LayeredImports => "Modules respect declared import boundaries",
            Self::ParameterLimit => "Functions take a bounded number of parameters",
            Self::EmptyCatch => "Caught errors are handled or recorded",
            Self::ReadAtEntrypoints => "Environment is read at declared entrypoints",
            Self::RestrictedNamedImports => {
                "Restricted module symbols are imported only by their adapter"
            }
            Self::ValidatedResponseParse => {
                "HTTP JSON responses are parsed through a runtime validator"
            }
        }
    }

    pub fn rule(self) -> &'static str {
        match self {
            Self::AcyclicModules => {
                "No group of modules imports each other in a cycle through static imports, re-exports or require(). Type-only and dynamic imports are not load-time edges and are left out, as are test files."
            }
            Self::FileSizeLimit => {
                "Every source file has at most file-lines physical lines, comments and blank lines included (default 1000)."
            }
            Self::LayeredImports => {
                "No file under a source prefix in forbid-imports imports a path prefix or package listed for it."
            }
            Self::ParameterLimit => {
                "Every function, method and arrow declares at most max-parameters parameters (default 7). A destructured or rest parameter counts once."
            }
            Self::EmptyCatch => {
                "Every catch block holds at least one statement. A comment alone leaves it empty unless catch-comment-explains is set in overtruss-node.json."
            }
            Self::ReadAtEntrypoints => {
                "Only files under the entrypoints in overtruss-node.json read process.env; other modules take configuration as arguments. Test files are left out."
            }
            Self::RestrictedNamedImports => {
                "Symbols declared in restricted-imports are not imported or re-exported outside their exempted adapter files."
            }
            Self::ValidatedResponseParse => {
                "No production module casts a .json() response with a TypeScript type assertion without validating it at runtime."
            }
        }
    }

    pub fn fix(self) -> &'static str {
        match self {
            Self::AcyclicModules => {
                "Move what both modules share into a third module, or invert one edge by passing a function or value in."
            }
            Self::FileSizeLimit => {
                "Split the file along a seam its own sections suggest, or set file-lines in overtruss-node.json."
            }
            Self::LayeredImports => {
                "Reach the target through the layer that owns it, or change the boundary in forbid-imports when the design changes."
            }
            Self::ParameterLimit => {
                "Group related parameters into one options object, or set max-parameters in overtruss-node.json."
            }
            Self::EmptyCatch => {
                "Handle, record or rethrow the error; when ignoring it is deliberate, say why in a statement such as a log call."
            }
            Self::ReadAtEntrypoints => {
                "Read the variable in an entrypoint and pass the value in, or add the file to entrypoints in overtruss-node.json."
            }
            Self::RestrictedNamedImports => {
                "Import the sanctioned adapter instead of the restricted upstream symbol."
            }
            Self::ValidatedResponseParse => {
                "Pass await res.json() through a runtime schema validator instead of casting with `as T`."
            }
        }
    }

    /// The second segment of the code.
    pub fn family(self) -> &'static str {
        self.code().split('.').nth(1).unwrap_or_default()
    }
}

impl TrussSpec for Truss {
    fn code(self) -> &'static str {
        Truss::code(self)
    }

    fn title(self) -> &'static str {
        Truss::title(self)
    }

    fn rule(self) -> &'static str {
        Truss::rule(self)
    }

    fn fix(self) -> &'static str {
        Truss::fix(self)
    }

    fn control(self) -> &'static str {
        "module-facts"
    }
}

#[cfg(test)]
mod tests {
    use super::*;

    #[test]
    fn every_truss_parses_from_its_code() {
        for truss in Truss::ALL {
            assert_eq!(Truss::parse(OsStr::new(truss.code())), Some(truss));
            assert!(
                truss.code().starts_with("javascript.") || truss.code().starts_with("typescript.")
            );
        }
    }
}
