//! The Python catalog: each check a truss code the whole pipeline shares
//! with the other producers.

use overtruss_core::catalog::TrussSpec;
use std::ffi::OsStr;

#[derive(Copy, Clone, Debug, PartialEq, Eq)]
pub enum Truss {
    AcyclicModules,
    FileSizeLimit,
    LayeredImports,
    RestrictedNamedImports,
    ParameterLimit,
    OwnedTasks,
    ReadAtEntrypoints,
    ValidatedBoundaryPayload,
    InjectedClock,
    EmptyCatch,
    DependenciesHaveVersionConstraints,
}

impl Truss {
    pub const ALL: [Self; 11] = [
        Self::AcyclicModules,
        Self::FileSizeLimit,
        Self::LayeredImports,
        Self::RestrictedNamedImports,
        Self::ParameterLimit,
        Self::OwnedTasks,
        Self::ReadAtEntrypoints,
        Self::ValidatedBoundaryPayload,
        Self::InjectedClock,
        Self::EmptyCatch,
        Self::DependenciesHaveVersionConstraints,
    ];

    pub fn parse(input: &OsStr) -> Option<Self> {
        Self::ALL.into_iter().find(|truss| input == truss.code())
    }

    pub fn words(&self) -> overtruss_core::baseline::Words<'_> {
        overtruss_core::baseline::words(*self)
    }

    pub fn code(self) -> &'static str {
        match self {
            Self::AcyclicModules => "python.architecture.acyclic-modules",
            Self::FileSizeLimit => "python.architecture.file-size-limit",
            Self::LayeredImports => "python.architecture.layered-imports",
            Self::RestrictedNamedImports => "python.architecture.restricted-named-imports",
            Self::ParameterLimit => "python.complexity.parameter-limit",
            Self::OwnedTasks => "python.concurrency.owned-tasks",
            Self::ReadAtEntrypoints => "python.configuration.read-at-entrypoints",
            Self::ValidatedBoundaryPayload => "python.contract.validated-boundary-payload",
            Self::InjectedClock => "python.determinism.injected-clock",
            Self::EmptyCatch => "python.errors.empty-catch",
            Self::DependenciesHaveVersionConstraints => {
                "python.workspace.dependencies-have-version-constraints"
            }
        }
    }

    pub fn title(self) -> &'static str {
        match self {
            Self::AcyclicModules => "Modules do not import each other in a cycle",
            Self::FileSizeLimit => "Source files stay under the line limit",
            Self::LayeredImports => "Modules respect declared import boundaries",
            Self::RestrictedNamedImports => {
                "Restricted module symbols are imported only by their adapter"
            }
            Self::ParameterLimit => "Functions and methods take a bounded number of parameters",
            Self::OwnedTasks => "Spawned background tasks keep an owner for their handle",
            Self::ReadAtEntrypoints => "Environment is read at declared entrypoints",
            Self::ValidatedBoundaryPayload => {
                "Decoded HTTP JSON payloads are validated at the boundary"
            }
            Self::InjectedClock => "Production code receives time rather than reading the clock",
            Self::EmptyCatch => "Caught exceptions are handled or recorded",
            Self::DependenciesHaveVersionConstraints => {
                "Declared pyproject.toml dependencies state a version constraint"
            }
        }
    }

    pub fn rule(self) -> &'static str {
        match self {
            Self::AcyclicModules => {
                "No group of production modules imports each other in a cycle through top-level static imports. Imports guarded by `if TYPE_CHECKING:`, function-local imports, and test files are left out."
            }
            Self::FileSizeLimit => {
                "Every Python source file has at most file-lines physical lines, comments and blank lines included (default 1000)."
            }
            Self::LayeredImports => {
                "No file under a source prefix in forbid-imports imports a path prefix or package listed for it."
            }
            Self::RestrictedNamedImports => {
                "Symbols declared in restricted-imports are not imported or re-exported outside their exempted adapter files."
            }
            Self::ParameterLimit => {
                "Every function and method declares at most max-parameters parameters (default 7), excluding `self`/`cls` method receivers and `@overload` signature stubs."
            }
            Self::OwnedTasks => {
                "A background task spawned with `asyncio.create_task`, `loop.create_task`, or `asyncio.ensure_future` is awaited, stored, returned, or passed on rather than discarded."
            }
            Self::ReadAtEntrypoints => {
                "Only files under the declared entrypoints read `os.environ`, `os.environb`, or `os.getenv`; other modules take configuration as arguments. Test files are left out."
            }
            Self::ValidatedBoundaryPayload => {
                "Production code does not cast or assign a `.json()` response to a static type or read raw `request.json()` in a route handler without passing it through a runtime validator."
            }
            Self::InjectedClock => {
                "Production code outside declared entrypoints does not read wall-clock time directly via `datetime.now`, `datetime.utcnow`, `date.today`, `time.time`, or `time.time_ns`. Test files are left out."
            }
            Self::EmptyCatch => {
                "Every `except` and `except*` handler holds a real handling statement rather than `pass` or `...` alone, unless `catch-comment-explains` is enabled and a comment explains why."
            }
            Self::DependenciesHaveVersionConstraints => {
                "Every package requirement in `pyproject.toml` (`project.dependencies`, `project.optional-dependencies`, and `dependency-groups`) states a version constraint or pinned Git commit."
            }
        }
    }

    pub fn fix(self) -> &'static str {
        match self {
            Self::AcyclicModules => {
                "Move shared definitions into a lower module, pass a callable or protocol in, or guard type-only imports under `if TYPE_CHECKING:`."
            }
            Self::FileSizeLimit => {
                "Split the module along a clear responsibility seam, or set file-lines in [tool.overtruss] or overtruss-python.json."
            }
            Self::LayeredImports => {
                "Reach the target through the layer that owns it, or update forbid-imports when the architecture changes."
            }
            Self::RestrictedNamedImports => {
                "Import the sanctioned adapter module instead of the restricted upstream symbol."
            }
            Self::ParameterLimit => {
                "Group related arguments into a dataclass, TypedDict, or Pydantic model, or set max-parameters in [tool.overtruss] or overtruss-python.json."
            }
            Self::OwnedTasks => {
                "Use `asyncio.TaskGroup`, or keep the returned `Task` in a variable or set (`tasks.add(task); task.add_done_callback(tasks.discard)`)."
            }
            Self::ReadAtEntrypoints => {
                "Read environment variables in an entrypoint and pass typed configuration inward, or declare the file under entrypoints."
            }
            Self::ValidatedBoundaryPayload => {
                "Validate decoded JSON with Pydantic (`Model.model_validate` or `TypeAdapter`), a typed request body parameter, or an explicit validator function."
            }
            Self::InjectedClock => {
                "Accept a `datetime`, timestamp, or clock callable as a parameter from the caller or entrypoint."
            }
            Self::EmptyCatch => {
                "Handle, log, or re-raise the exception, or use `contextlib.suppress(SpecificError)` when ignoring a specific expected error is deliberate."
            }
            Self::DependenciesHaveVersionConstraints => {
                "Add a lower/upper version specifier such as `>=2.32,<3` (or pin a 40-character Git commit hash) to the dependency in `pyproject.toml`."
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
        match self {
            Self::DependenciesHaveVersionConstraints => "pyproject-manifest",
            _ => "module-facts",
        }
    }
}

#[cfg(test)]
mod tests {
    use super::*;
    use serde::Deserialize;

    #[derive(Debug, Deserialize, PartialEq, Eq)]
    struct GoldenRow {
        code: String,
        title: String,
        rule: String,
        fix: String,
    }

    #[test]
    fn every_truss_parses_from_its_code() {
        for truss in Truss::ALL {
            assert_eq!(Truss::parse(OsStr::new(truss.code())), Some(truss));
            assert!(truss.code().starts_with("python."));
        }
    }

    #[test]
    fn every_catalog_row_matches_the_golden_seed() {
        let golden: Vec<GoldenRow> =
            serde_json::from_str(include_str!("../tests/goldens/catalog-v1.json")).unwrap();
        let actual: Vec<GoldenRow> = Truss::ALL
            .into_iter()
            .map(|t| GoldenRow {
                code: t.code().to_owned(),
                title: t.title().to_owned(),
                rule: t.rule().to_owned(),
                fix: t.fix().to_owned(),
            })
            .collect();
        assert_eq!(actual, golden);
    }
}
