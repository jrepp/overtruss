//! The catalog of native trusses: each code, its title and the evidence it reads.

use std::ffi::OsStr;
use std::fmt;

/// One reported occurrence of a truss.
#[derive(Clone, PartialEq, Eq, PartialOrd, Ord)]
pub(crate) struct Finding {
    /// The workspace-relative file it was found in, when it has one.
    pub(crate) file: Option<String>,
    /// The line in that file; findings of a file list in source order.
    pub(crate) line: u32,
    /// The reader-facing row.
    pub(crate) text: String,
    /// The path of the module it belongs to, when it has one.
    pub(crate) module: Option<String>,
    /// What a baseline counts it by, for a truss that counts by key.
    pub(crate) key: Option<String>,
}

impl fmt::Display for Finding {
    fn fmt(&self, f: &mut fmt::Formatter<'_>) -> fmt::Result {
        f.write_str(&self.text)
    }
}

/// What a truss reads to reach its findings.
#[derive(Copy, Clone, PartialEq, Eq)]
pub(crate) enum Evidence {
    /// Dependency declarations from `cargo metadata`.
    Manifest,
    /// Resolved items, types and call edges of the whole workspace.
    Program,
}

impl Evidence {
    /// The name of the worker that gathers this evidence, as run metrics and
    /// the catalog print it.
    pub(crate) fn worker(self) -> &'static str {
        match self {
            Self::Manifest => "cargo-metadata",
            Self::Program => "program-facts",
        }
    }
}

#[derive(Copy, Clone, PartialEq, Eq)]
pub(crate) enum Truss {
    WorkspacePathDependencies,
    RegistryVersionRequirements,
    GitCommitPins,
    DeclaredLayers,
    LayeredImports,
    AcyclicModules,
    EffectFreeLayers,
    OwnedApiTypes,
    UnreachableCode,
    TypedApiErrors,
    PublicItemsHaveOutsideUsers,
    UnsafeBudget,
    UnsafeInDeclaredLayers,
    BlockingInAsync,
    OwnedTasks,
    ConsistentLockOrder,
}

impl Truss {
    pub(crate) const ALL: [Self; 16] = [
        Self::WorkspacePathDependencies,
        Self::RegistryVersionRequirements,
        Self::GitCommitPins,
        Self::DeclaredLayers,
        Self::LayeredImports,
        Self::AcyclicModules,
        Self::EffectFreeLayers,
        Self::OwnedApiTypes,
        Self::UnreachableCode,
        Self::TypedApiErrors,
        Self::PublicItemsHaveOutsideUsers,
        Self::UnsafeBudget,
        Self::UnsafeInDeclaredLayers,
        Self::BlockingInAsync,
        Self::OwnedTasks,
        Self::ConsistentLockOrder,
    ];

    pub(crate) fn parse(input: &OsStr) -> Option<Self> {
        if input == "TR-RUST-ARC-015" {
            return Some(Self::WorkspacePathDependencies);
        }
        Self::ALL.into_iter().find(|truss| input == truss.code())
    }

    pub(crate) fn code(self) -> &'static str {
        match self {
            Self::RegistryVersionRequirements => {
                "rust.workspace.registry-dependencies-have-version-constraints"
            }
            Self::GitCommitPins => "rust.workspace.git-dependencies-pin-commits",
            Self::WorkspacePathDependencies => "rust.workspace.path-dependencies-are-members",
            Self::DeclaredLayers => "rust.architecture.declared-layers",
            Self::LayeredImports => "rust.architecture.layered-imports",
            Self::AcyclicModules => "rust.architecture.acyclic-modules",
            Self::EffectFreeLayers => "rust.architecture.effect-free-layers",
            Self::OwnedApiTypes => "rust.architecture.owned-api-types",
            Self::UnreachableCode => "rust.reachability.unreachable-code",
            Self::TypedApiErrors => "rust.errors.typed-api-errors",
            Self::PublicItemsHaveOutsideUsers => {
                "rust.reachability.public-items-have-outside-users"
            }
            Self::UnsafeBudget => "rust.security.unsafe-budget",
            Self::UnsafeInDeclaredLayers => "rust.architecture.unsafe-in-declared-layers",
            Self::BlockingInAsync => "rust.concurrency.no-blocking-in-async",
            Self::OwnedTasks => "rust.concurrency.owned-tasks",
            Self::ConsistentLockOrder => "rust.concurrency.consistent-lock-order",
        }
    }

    pub(crate) fn title(self) -> &'static str {
        match self {
            Self::RegistryVersionRequirements => {
                "Registry dependencies declare a version constraint"
            }
            Self::GitCommitPins => "Git dependencies pin a full commit revision",
            Self::WorkspacePathDependencies => {
                "Local path dependencies belong to the Cargo workspace"
            }
            Self::DeclaredLayers => "Every production module belongs to a declared layer",
            Self::LayeredImports => "Inner layers do not depend on outer layers",
            Self::AcyclicModules => "Modules of a crate do not depend on each other in a cycle",
            Self::EffectFreeLayers => "A layer reaches none of the effects it forbids",
            Self::OwnedApiTypes => "A library API exposes no type another package owns",
            Self::UnreachableCode => "Every function is reached from a binary or published API",
            Self::TypedApiErrors => "A library's public functions return errors callers can match",
            Self::PublicItemsHaveOutsideUsers => {
                "A public function of an unpublished library has a caller in another crate"
            }
            Self::UnsafeBudget => "Unsafe code stays within each crate's recorded budget",
            Self::UnsafeInDeclaredLayers => "Unsafe code lives only in layers that allow it",
            Self::BlockingInAsync => "Async code offloads the blocking calls it reaches",
            Self::OwnedTasks => "Whoever spawns a task or thread keeps its handle",
            Self::ConsistentLockOrder => "Two locks held together are always taken in one order",
        }
    }

    /// Whether findings carry a key, so a baseline can allow a count per key.
    pub(crate) fn keyed(self) -> bool {
        matches!(self, Self::UnsafeBudget)
    }

    /// The truss reads the layers a workspace declares under
    /// `[workspace.metadata.overtruss.architecture]`; without them it does
    /// not apply.
    pub(crate) fn needs_architecture(self) -> bool {
        matches!(
            self,
            Self::DeclaredLayers
                | Self::LayeredImports
                | Self::EffectFreeLayers
                | Self::UnsafeInDeclaredLayers
        )
    }

    pub(crate) fn evidence(self) -> Evidence {
        match self {
            Self::WorkspacePathDependencies
            | Self::RegistryVersionRequirements
            | Self::GitCommitPins => Evidence::Manifest,
            _ => Evidence::Program,
        }
    }

    /// The second segment of the code.
    pub(crate) fn family(self) -> &'static str {
        self.code().split('.').nth(1).unwrap_or_default()
    }

    /// The mechanism behind the truss, for display.
    pub(crate) fn control(self) -> &'static str {
        self.evidence().worker()
    }

    pub(crate) fn rule(self) -> &'static str {
        match self {
            Self::RegistryVersionRequirements => {
                "A registry dependency of a workspace member states a version requirement other than `*`."
            }
            Self::GitCommitPins => {
                "A Git dependency of a workspace member names a full 40-digit commit in `rev`."
            }
            Self::WorkspacePathDependencies => {
                "A local path dependency of a workspace member is itself a workspace member."
            }
            Self::DeclaredLayers => {
                "Every production module is owned by a unit of a declared layer."
            }
            Self::LayeredImports => "A module names no item of a layer outside its own.",
            Self::AcyclicModules => {
                "Modules of one crate do not depend on each other in a cycle; a module naming its own descendants is containment."
            }
            Self::EffectFreeLayers => {
                "A function in a layer that forbids an effect neither performs it nor calls a function that reaches it. A call to a trait method stops the search."
            }
            Self::OwnedApiTypes => {
                "A public signature or field of a library names only types the workspace or the standard library owns."
            }
            Self::UnreachableCode => {
                "A function is reached from a binary entry point or the public API of a publishable library."
            }
            Self::TypedApiErrors => {
                "A public function of a publishable library does not return `Result` with an erased error: `Box<dyn Error>`, `anyhow::Error`, `eyre::Report`, `String` or `&str`."
            }
            Self::PublicItemsHaveOutsideUsers => {
                "A public function of a library that cannot have outside callers is named by another crate of the workspace, or it is not public."
            }
            Self::UnsafeBudget => {
                "Production code of a workspace member writes no `unsafe` block, function, implementation or trait beyond what its crate's baseline allows."
            }
            Self::UnsafeInDeclaredLayers => {
                "When a layer declares `allow-unsafe`, `unsafe` code appears only in modules of layers that declare it."
            }
            Self::BlockingInAsync => {
                "No blocking call is reachable from async code through synchronous calls, unless a closure handed to `spawn_blocking`, `block_in_place` or a thread makes it."
            }
            Self::OwnedTasks => {
                "The handle a spawned task or thread returns is awaited, joined, stored or passed on, not discarded."
            }
            Self::ConsistentLockOrder => {
                "No two locks, identified by the field or static that declares them, are taken in both orders: one while holding the other on one path, and the other way round on another."
            }
        }
    }

    pub(crate) fn fix(self) -> &'static str {
        match self {
            Self::RegistryVersionRequirements => {
                "State the version the code was written against, such as `1.4`."
            }
            Self::GitCommitPins => {
                "Replace the branch, tag or short revision with the full commit in `rev`."
            }
            Self::WorkspacePathDependencies => {
                "Add the package to the workspace members, or depend on a released version."
            }
            Self::DeclaredLayers => {
                "Add the module, or an ancestor, to the `units` of the layer it belongs to."
            }
            Self::LayeredImports => {
                "Move the item inward, or declare a trait in the inner layer that the outer layer implements."
            }
            Self::AcyclicModules => {
                "Move the items both modules need into a module that neither depends back on."
            }
            Self::EffectFreeLayers => {
                "Pass the value in, or declare a trait in this layer and implement it in an outer one."
            }
            Self::OwnedApiTypes => {
                "Wrap the type in one this workspace defines, or convert at the boundary."
            }
            Self::UnreachableCode => {
                "Delete the function. Keep a test helper in a module compiled only for tests."
            }
            Self::TypedApiErrors => {
                "Return an error type the library defines, an enum that implements `std::error::Error`, so a caller can match its variants."
            }
            Self::PublicItemsHaveOutsideUsers => {
                "Make the function `pub(crate)`, so the compiler can see when nothing uses it."
            }
            Self::UnsafeBudget => {
                "Replace the `unsafe` code with a safe abstraction. If the owner accepts it, record the count with `overtruss-rust baseline rust.security.unsafe-budget --grow-reason \"<why, and who decided>\"`."
            }
            Self::UnsafeInDeclaredLayers => {
                "Move the `unsafe` code behind a safe API in a layer that declares `allow-unsafe = true`."
            }
            Self::BlockingInAsync => {
                "Use the async equivalent, or run the blocking work in `tokio::task::spawn_blocking` and await its handle."
            }
            Self::OwnedTasks => {
                "Keep the handle and await, join or abort it, or collect it in a `JoinSet` that the owner drains."
            }
            Self::ConsistentLockOrder => {
                "Take the two locks in one documented order everywhere, or drop the first guard before taking the second."
            }
        }
    }
}
