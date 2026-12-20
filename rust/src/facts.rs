//! Whole-program facts about a Cargo workspace.
//!
//! This module loads every workspace crate, its dependencies and the standard
//! library through rust-analyzer's library crates, resolves names and types,
//! and returns plain owned records. It is the only module that names an
//! `ra_ap_*` type, so a library upgrade is confined to this file.

use crate::cargo::Metadata;
use ra_ap_base_db::CrateOrigin;
use ra_ap_base_db::SourceDatabase;
use ra_ap_hir::{self as hir, AsAssocItem, HasSource, HasVisibility, Semantics};
use ra_ap_ide_db::RootDatabase;
use ra_ap_load_cargo::{LoadCargoConfig, ProcMacroServerChoice, load_workspace_at};
use ra_ap_project_model::{CargoConfig, RustLibSource};
use ra_ap_syntax::{
    AstNode, AstToken, SyntaxNode, TextRange, WalkEvent, ast, ast::HasArgList, ast::HasAttrs,
    ast::HasName, ast::HasVisibility as _,
};
use ra_ap_vfs::FileId;
use serde::Serialize;
use std::collections::{HashMap, HashSet, VecDeque};
use std::path::{Path, PathBuf};

/// The schema name of the exported fact graph.
pub(crate) const SCHEMA: &str = "overtruss/rust-item-graph/v1";

/// Macro expansions nest; a runaway expansion stops here.
const EXPANSION_DEPTH: u8 = 32;

#[derive(Copy, Clone, PartialEq, Eq, Hash, PartialOrd, Ord, Serialize)]
#[serde(transparent)]
pub(crate) struct ModuleId(pub(crate) usize);

#[derive(Copy, Clone, PartialEq, Eq, Hash, PartialOrd, Ord, Serialize)]
#[serde(transparent)]
pub(crate) struct FunctionId(pub(crate) usize);

/// The Cargo target a crate root belongs to.
#[derive(Copy, Clone, PartialEq, Eq, Serialize)]
#[serde(rename_all = "kebab-case")]
pub(crate) enum TargetKind {
    Lib,
    Bin,
    ProcMacro,
    Test,
    Bench,
    Example,
    BuildScript,
}

impl TargetKind {
    fn parse(kinds: &[String]) -> Self {
        match kinds.first().map(String::as_str) {
            Some("bin") => Self::Bin,
            Some("proc-macro") => Self::ProcMacro,
            Some("test") => Self::Test,
            Some("bench") => Self::Bench,
            Some("example") => Self::Example,
            Some("custom-build") => Self::BuildScript,
            _ => Self::Lib,
        }
    }

    /// Whether the target ships; tests, benches, examples and build scripts do not.
    fn production(self) -> bool {
        matches!(self, Self::Lib | Self::Bin | Self::ProcMacro)
    }
}

/// A source position: a workspace-relative, slash-separated file and a 1-based line.
#[derive(Clone, PartialEq, Eq, PartialOrd, Ord, Serialize)]
pub(crate) struct Site {
    pub(crate) file: String,
    pub(crate) line: u32,
}

impl std::fmt::Display for Site {
    fn fmt(&self, f: &mut std::fmt::Formatter<'_>) -> std::fmt::Result {
        write!(f, "{}:{}", self.file, self.line)
    }
}

#[derive(Serialize)]
pub(crate) struct Module {
    /// The crate name followed by the module names, joined with `::`.
    pub(crate) path: String,
    /// Modules of one crate root share this number.
    pub(crate) krate: usize,
    pub(crate) parent: Option<ModuleId>,
    pub(crate) target: TargetKind,
    /// The owning package may be published, so its public items have outside callers.
    pub(crate) publishable: bool,
    /// The module compiles only for tests, benches, examples or a build script.
    pub(crate) test_only: bool,
    /// Another crate can name the module: it is reached from the crate root
    /// through public modules and public re-exports.
    pub(crate) public: bool,
    /// The file the module is the root of; absent for a module declared inline.
    pub(crate) file: Option<String>,
    /// Physical lines of that file.
    pub(crate) lines: usize,
}

/// How a trait implementation method is reached.
#[derive(Copy, Clone, Serialize)]
#[serde(rename_all = "kebab-case")]
pub(crate) enum Dispatch {
    /// It implements this method of a workspace trait.
    Local(FunctionId),
    /// It implements a method of a trait outside the workspace.
    External,
}

#[derive(Serialize)]
pub(crate) struct Function {
    pub(crate) path: String,
    pub(crate) module: ModuleId,
    /// Absent when the function has no source of its own, such as derived code.
    pub(crate) site: Option<Site>,
    /// Part of the API its crate exports: a function another crate can name,
    /// through public modules or `pub use` re-exports; a `pub` method of an
    /// exported type; a method of an exported trait; or a trait
    /// implementation method for an exported type or of an exported trait.
    /// `#[doc(hidden)]` does not hide an item: it stays nameable, and macros
    /// a crate exports commonly expand to calls of such items.
    pub(crate) public: bool,
    pub(crate) test: bool,
    /// The program starts here: `main` of a binary, a symbol exported to a
    /// linker by `#[no_mangle]`, `#[export_name]` or an `extern` ABI, or a
    /// procedural macro.
    pub(crate) entry: bool,
    pub(crate) dispatch: Option<Dispatch>,
    /// A method declared in a trait, which has no visibility of its own to narrow.
    pub(crate) trait_item: bool,
    /// Declared `async fn`: its body runs when the returned future is polled.
    pub(crate) async_fn: bool,
    /// An `async fn`, or a function whose body holds an `async` block or closure.
    pub(crate) is_async: bool,
    /// Attribute paths written directly on the function, such as `tool` or `rmcp::tool`.
    #[serde(skip_serializing_if = "Vec::is_empty")]
    pub(crate) attributes: Vec<String>,
}

#[derive(Clone, PartialEq, Eq, Hash, Serialize)]
#[serde(rename_all = "kebab-case")]
pub(crate) enum Callee {
    Local(FunctionId),
    /// The resolved path of a function outside the workspace.
    External(String),
}

/// A function names another function, by calling it or by taking its value.
#[derive(Serialize)]
pub(crate) struct Call {
    /// Absent when the reference stands outside any function, as in a `static`.
    pub(crate) from: Option<FunctionId>,
    /// The module the reference stands in.
    pub(crate) module: ModuleId,
    pub(crate) to: Callee,
    pub(crate) site: Site,
    /// The reference stands in an `async fn`, `async` block or `async` closure
    /// of its function, so it runs when a future is polled.
    pub(crate) asynchronous: bool,
    /// The resolved paths of the calls that receive the reference inside one
    /// of their arguments, as a closure or as a function passed by name,
    /// innermost first. A rule decides which of them run it elsewhere.
    #[serde(skip_serializing_if = "Vec::is_empty")]
    pub(crate) within: Vec<String>,
}

/// A call whose result is thrown away: an expression statement, `let _ =`
/// or `_ =`. Each such call is one record.
#[derive(Serialize)]
pub(crate) struct Discard {
    pub(crate) from: Option<FunctionId>,
    pub(crate) module: ModuleId,
    pub(crate) to: Callee,
    pub(crate) site: Site,
}

/// How long the guard a lock-like call returns lives, as the syntax around
/// the call says.
#[derive(Copy, Clone, PartialEq, Eq, Serialize)]
#[serde(rename_all = "kebab-case")]
pub(crate) enum Hold {
    /// Bound to a name by `let`, through `.unwrap()`, `.expect()`, `?` or
    /// `.await`: held to the end of the enclosing block, or to a
    /// `drop(name);` statement in that block. A `drop(name);` in a nested
    /// block releases it for the rest of that block.
    Bound,
    /// A temporary: held to the end of its temporary scope, such as the
    /// statement, an `if` or `while` condition, a match arm or guard, or the
    /// tail expression of a block.
    Temporary,
    /// `let _ =`: dropped at once.
    Discarded,
    /// Assigned to a place, such as a field: how long it lives is not followed.
    Stored,
}

/// A call of a method shaped like a lock acquisition: no arguments and a
/// name such as `lock`, `read`, `write` or `try_lock`. A rule decides by
/// `method` which of them take a lock.
#[derive(Serialize)]
pub(crate) struct Acquisition {
    /// Absent when the call stands outside any function, as in a `static`.
    pub(crate) function: Option<FunctionId>,
    pub(crate) module: ModuleId,
    pub(crate) site: Site,
    /// The resolved path of the method called.
    pub(crate) method: String,
    /// The declaration the receiver names: a struct field as `Type::field`,
    /// through any number of field accesses, or a `static` by its path.
    /// Absent when the receiver is a local, a parameter, an index or
    /// anything else no declaration identifies.
    pub(crate) lock: Option<String>,
    pub(crate) hold: Hold,
    /// It stands in a test function or an item compiled only for tests.
    #[serde(skip_serializing_if = "std::ops::Not::not")]
    pub(crate) test: bool,
    /// The calls that receive it inside a closure or argument, innermost
    /// first, as `Call::within`.
    #[serde(skip_serializing_if = "Vec::is_empty")]
    pub(crate) within: Vec<String>,
    /// What runs while the guard is held, in source order, for an
    /// acquisition whose lock is identified. Code inside a nested item, an
    /// `async` block or an `async` closure does not run there and is absent.
    #[serde(skip_serializing_if = "Vec::is_empty")]
    pub(crate) held: Vec<Held>,
}

/// Something that runs while a guard is held.
#[derive(Serialize)]
pub(crate) struct Held {
    pub(crate) what: Holding,
    pub(crate) site: Site,
    /// The calls between the acquisition and this point that receive it in
    /// a closure or argument, innermost first; a rule decides which of them
    /// run it elsewhere.
    #[serde(skip_serializing_if = "Vec::is_empty")]
    pub(crate) within: Vec<String>,
}

#[derive(Clone, PartialEq, Eq, Hash, Serialize)]
#[serde(rename_all = "kebab-case")]
pub(crate) enum Holding {
    /// A lock-like call on an identified lock, as `Acquisition` records it.
    Acquire { method: String, lock: String },
    /// A call of a function. One record per callee and `within`.
    Call(Callee),
}

/// What an `unsafe` keyword opens.
#[derive(Copy, Clone, PartialEq, Eq, Serialize)]
#[serde(rename_all = "kebab-case")]
pub(crate) enum UnsafeKind {
    Block,
    Fn,
    Impl,
    Trait,
}

/// One `unsafe` keyword written in the source of a workspace member.
#[derive(Serialize)]
pub(crate) struct Unsafe {
    pub(crate) kind: UnsafeKind,
    /// The function a block or `unsafe fn` belongs to, the trait's path, or
    /// `Trait for Type` as an `unsafe impl` writes it.
    pub(crate) item: String,
    pub(crate) module: ModuleId,
    pub(crate) function: Option<FunctionId>,
    /// It stands in a test function or an item compiled only for tests.
    pub(crate) test: bool,
    pub(crate) site: Site,
}

/// A module names an item that another workspace module declares.
#[derive(Serialize)]
pub(crate) struct Use {
    pub(crate) from: ModuleId,
    pub(crate) to: ModuleId,
    pub(crate) item: String,
    pub(crate) site: Site,
    /// The reference compiles only for tests: it stands in a test function,
    /// or in an item, such as a `use`, marked `#[cfg(test)]`.
    #[serde(skip_serializing_if = "std::ops::Not::not")]
    pub(crate) test: bool,
}

/// What kind of item another package owns.
#[derive(Copy, Clone, PartialEq, Eq, Serialize)]
#[serde(rename_all = "kebab-case")]
pub(crate) enum ItemKind {
    /// A struct, enum, union, type alias or trait.
    Type,
    Function,
    Module,
    Macro,
    /// A constant, static or enum variant.
    Item,
}

/// A public library item whose signature names a type owned by another
/// package, or a public re-export of another package's item.
#[derive(Serialize)]
pub(crate) struct Exposure {
    pub(crate) item: String,
    pub(crate) module: ModuleId,
    /// The path where the owning package defines the foreign item.
    pub(crate) foreign: String,
    pub(crate) kind: ItemKind,
    /// The other paths through which the owning package exports the item,
    /// such as `http::StatusCode` for `http::status::StatusCode`.
    #[serde(skip_serializing_if = "Vec::is_empty")]
    pub(crate) aliases: Vec<String>,
    pub(crate) site: Site,
}

/// A path a procedural macro's input names: in an attribute, as a string
/// such as serde's `deserialize_with = "parse"`, as a value such as clap's
/// `value_parser = parse`, or as a call such as thiserror's
/// `#[error("{}", describe(.0))]`; in the input of a function-like
/// procedural macro such as `formatdoc!`, as a call or a method call's name.
/// The macro that would call it does not run, so a rule may treat a
/// workspace function at this path as referenced.
#[derive(Serialize)]
pub(crate) struct AttributePath {
    pub(crate) module: ModuleId,
    /// The path as written, without a leading `crate::`, `self::`, `super::`
    /// or `Self::`.
    pub(crate) path: String,
    pub(crate) site: Site,
}

/// The outline of a type: enough for a rule to tell what a signature promises
/// without naming a rust-analyzer type. A path is the crate name and module
/// names followed by the item name, as standard library items are defined.
#[derive(Clone, Serialize)]
#[serde(rename_all = "kebab-case")]
pub(crate) enum Shape {
    /// A struct, enum or union with its type arguments.
    Adt { path: String, args: Vec<Shape> },
    /// The principal trait of a `dyn Trait`.
    Dyn(String),
    /// The `str` type.
    Str,
    /// A reference to a type.
    Ref(Box<Shape>),
    /// Anything the rules do not look inside.
    Other,
}

/// What a public function of a library returns.
#[derive(Serialize)]
pub(crate) struct Returned {
    pub(crate) function: FunctionId,
    pub(crate) shape: Shape,
}

#[derive(Serialize)]
pub(crate) struct Facts {
    pub(crate) schema: &'static str,
    pub(crate) modules: Vec<Module>,
    pub(crate) functions: Vec<Function>,
    pub(crate) uses: Vec<Use>,
    pub(crate) calls: Vec<Call>,
    pub(crate) exposures: Vec<Exposure>,
    /// The return types of public functions of production code.
    pub(crate) returns: Vec<Returned>,
    /// Calls whose result is discarded.
    pub(crate) discards: Vec<Discard>,
    /// Every `unsafe` block, function, implementation and trait of the members.
    pub(crate) unsafety: Vec<Unsafe>,
    /// Paths named inside attributes, and inside the input of function-like
    /// procedural macros, in workspace code.
    pub(crate) attribute_paths: Vec<AttributePath>,
    /// Calls shaped like lock acquisitions, with what runs while each guard is held.
    pub(crate) acquisitions: Vec<Acquisition>,
    /// Method calls whose receiver type could not be inferred. Their edges are missing.
    pub(crate) unresolved_calls: usize,
}

impl Facts {
    pub(crate) fn module(&self, id: ModuleId) -> &Module {
        &self.modules[id.0]
    }

    pub(crate) fn function(&self, id: FunctionId) -> &Function {
        &self.functions[id.0]
    }

    /// Whether `ancestor` is `module` or encloses it.
    pub(crate) fn encloses(&self, ancestor: ModuleId, module: ModuleId) -> bool {
        let mut current = Some(module);
        while let Some(id) = current {
            if id == ancestor {
                return true;
            }
            current = self.module(id).parent;
        }
        false
    }
}

/// A workspace loaded into rust-analyzer's database, before any fact is read.
/// Opening needs nothing from Cargo's metadata, so the two can run side by side.
pub(crate) struct Workspace {
    db: RootDatabase,
}

/// Loads the workspace that owns `manifest`, its dependencies and the
/// standard library. With more than one job, name resolution for every crate
/// runs ahead on that many threads; with one, it runs when a fact needs it.
pub(crate) fn open(manifest: &Path, jobs: usize) -> Result<Workspace, String> {
    let manifest = manifest
        .canonicalize()
        .map_err(|error| format!("{}: {error}", manifest.display()))?;
    let cargo = CargoConfig {
        all_targets: true,
        set_test: true,
        sysroot: Some(RustLibSource::Discover),
        ..Default::default()
    };
    // Procedural macros and build scripts run project code, so they stay off.
    let load = LoadCargoConfig {
        load_out_dirs_from_check: false,
        with_proc_macro_server: ProcMacroServerChoice::None,
        prefill_caches: jobs > 1,
        num_worker_threads: jobs.max(1),
        proc_macro_processes: 1,
    };
    let (db, _, _) = load_workspace_at(&manifest, &cargo, &load, &|_| {})
        .map_err(|error| format!("loading workspace: {error:#}"))?;
    Ok(Workspace { db })
}

impl Workspace {
    /// Extracts the facts of the members Cargo names.
    pub(crate) fn facts(&self, metadata: &Metadata) -> Result<Facts, String> {
        let root = metadata
            .workspace_root
            .canonicalize()
            .map_err(|error| format!("{}: {error}", metadata.workspace_root.display()))?;
        let mut targets = HashMap::new();
        for package in metadata.members() {
            for target in &package.targets {
                let path = target
                    .src_path
                    .canonicalize()
                    .unwrap_or(target.src_path.clone());
                targets.insert(
                    path,
                    (TargetKind::parse(&target.kind), package.publishable()),
                );
            }
        }
        let layout = Layout {
            root,
            on_disk: true,
            members: Members::Targets(targets),
        };
        ra_ap_hir_ty::attach_db(&self.db, || Extractor::new(&self.db, layout).run())
    }
}

/// Extracts the facts of a workspace held in memory, written in
/// rust-analyzer's fixture syntax: `//- /lib.rs crate:shop deps:std` starts a
/// file, and a crate marked `library` is a dependency outside the workspace.
/// A crate rooted at `main.rs` is a binary and one under `/tests/` a test;
/// every other member is a library, publishable when `publishable` is set.
#[cfg(test)]
pub(crate) fn fixture(source: &str, publishable: bool) -> Result<Facts, String> {
    use ra_ap_test_fixture::WithFixture;
    let db = RootDatabase::with_files(source);
    let layout = Layout {
        root: PathBuf::from("/"),
        on_disk: false,
        members: Members::Local { publishable },
    };
    ra_ap_hir_ty::attach_db(&db, || Extractor::new(&db, layout).run())
}

/// Which crates are workspace members.
enum Members {
    /// Cargo's targets, by canonical root file.
    Targets(HashMap<PathBuf, (TargetKind, bool)>),
    /// Every crate the database calls local.
    #[cfg_attr(not(test), expect(dead_code))]
    Local { publishable: bool },
}

/// Where the workspace's files live and who its members are.
struct Layout {
    root: PathBuf,
    /// File paths name real files, which may be reached through symlinks.
    on_disk: bool,
    members: Members,
}

struct Extractor<'a> {
    db: &'a RootDatabase,
    sema: Semantics<'a, RootDatabase>,
    layout: Layout,
    members: HashSet<hir::Crate>,
    modules: HashMap<hir::Module, ModuleId>,
    functions: HashMap<hir::Function, FunctionId>,
    line_starts: HashMap<FileId, Vec<u32>>,
    /// What the member crates let other crates name.
    surface: Surface,
    /// The paths through which each package outside the workspace exports
    /// its items, computed when an exposure first names the package.
    exported: HashMap<hir::Crate, HashMap<hir::ModuleDef, Vec<String>>>,
    seen_uses: HashSet<(ModuleId, ModuleId, String, bool)>,
    seen_calls: HashSet<(Option<FunctionId>, ModuleId, Callee, Lexical)>,
    facts: Facts,
}

impl<'a> Extractor<'a> {
    fn new(db: &'a RootDatabase, layout: Layout) -> Self {
        Self {
            db,
            sema: Semantics::new(db),
            layout,
            members: HashSet::new(),
            modules: HashMap::new(),
            functions: HashMap::new(),
            line_starts: HashMap::new(),
            surface: Surface::default(),
            exported: HashMap::new(),
            seen_uses: HashSet::new(),
            seen_calls: HashSet::new(),
            facts: Facts {
                schema: SCHEMA,
                modules: Vec::new(),
                functions: Vec::new(),
                uses: Vec::new(),
                calls: Vec::new(),
                exposures: Vec::new(),
                returns: Vec::new(),
                discards: Vec::new(),
                unsafety: Vec::new(),
                attribute_paths: Vec::new(),
                acquisitions: Vec::new(),
                unresolved_calls: 0,
            },
        }
    }

    fn run(mut self) -> Result<Facts, String> {
        let db = self.db;
        let all = hir::Crate::all(db);
        if !all
            .iter()
            .any(|krate| matches!(krate.origin(db), CrateOrigin::Lang(_)))
        {
            return Err(
                "standard library sources are unavailable; run `rustup component add rust-src`"
                    .into(),
            );
        }
        let mut local: Vec<_> = all
            .into_iter()
            .map(|krate| (self.absolute(krate.root_file(db)), krate))
            .filter_map(|(root_file, krate)| {
                let target = self.target(&root_file, krate)?;
                Some((root_file, krate, target))
            })
            .collect();
        local.sort_by(|a, b| a.0.cmp(&b.0));
        if local.is_empty() {
            return Err("the workspace has no crate to analyze".into());
        }
        self.members = local.iter().map(|(_, krate, _)| *krate).collect();
        let mut crates: Vec<_> = self.members.iter().copied().collect();
        crates.sort_by_key(|krate| self.absolute(krate.root_file(db)));
        for krate in crates {
            for (_, item) in exported_items(db, krate) {
                self.surface.add(db, item);
            }
        }
        let mut order = Vec::new();
        for (number, (_, krate, (target, publishable))) in local.iter().enumerate() {
            let (target, publishable) = (*target, *publishable);
            // The database lists modules in the order it interned them, which
            // differs between runs when names resolve on several threads. A
            // path sorts before the paths of its children.
            let mut modules = krate.modules(db);
            modules.sort_by_cached_key(|module| module_path(db, *module));
            for module in modules {
                self.declare_module(module, number, target, publishable);
                order.push(module);
            }
        }
        self.surface.widen(db, &order, &self.members);
        for module in &order {
            self.declare_functions(*module);
        }
        self.resolve_dispatch();
        for module in order {
            self.walk_module(module);
        }
        Ok(self.facts)
    }

    fn declare_module(
        &mut self,
        module: hir::Module,
        krate: usize,
        target: TargetKind,
        publishable: bool,
    ) {
        let db = self.db;
        // Modules arrive sorted by path, so a parent is declared first.
        let parent = module
            .parent(db)
            .and_then(|parent| self.modules.get(&parent))
            .copied();
        let cfg_test = module
            .declaration_source(db)
            .is_some_and(|source| cfg_test(&source.value));
        let inherited = parent.map(|id| self.facts.module(id));
        let id = ModuleId(self.facts.modules.len());
        let fact = Module {
            path: module_path(db, module),
            krate,
            parent,
            target,
            publishable,
            test_only: !target.production()
                || cfg_test
                || inherited.is_some_and(|parent| parent.test_only),
            public: self.surface.modules.contains(&module),
            file: None,
            lines: 0,
        };
        self.facts.modules.push(fact);
        self.modules.insert(module, id);
    }

    fn declare_functions(&mut self, module: hir::Module) {
        let db = self.db;
        let mut found = Vec::new();
        let mut trait_items = HashSet::new();
        for declaration in module.declarations(db) {
            match declaration {
                hir::ModuleDef::Function(function) => found.push(function),
                hir::ModuleDef::Trait(item) => {
                    let methods: Vec<_> =
                        item.items(db).into_iter().filter_map(as_function).collect();
                    trait_items.extend(methods.iter().copied());
                    found.extend(methods);
                }
                _ => {}
            }
        }
        let mut test_blocks = HashSet::new();
        for block in module.impl_defs(db) {
            let functions: Vec<_> = block
                .items(db)
                .into_iter()
                .filter_map(as_function)
                .collect();
            if block
                .source(db)
                .is_some_and(|source| cfg_test(&source.value))
            {
                test_blocks.extend(functions.iter().copied());
            }
            found.extend(functions);
        }
        found.sort_by_cached_key(|function| {
            let start = function
                .source(db)
                .map(|source| u32::from(source.value.syntax().text_range().start()));
            (function_path(db, *function), start)
        });
        let id = self.modules[&module];
        let (target, test_only) = {
            let fact = self.facts.module(id);
            (fact.target, fact.test_only)
        };
        for function in found {
            let fact = Function {
                path: function_path(db, function),
                module: id,
                site: None,
                public: self.surface.exports(db, function),
                test: test_only
                    || function.is_test(db)
                    || test_blocks.contains(&function)
                    || function
                        .source(db)
                        .is_some_and(|source| cfg_test(&source.value)),
                entry: target == TargetKind::Bin && function.is_main(db),
                dispatch: None,
                trait_item: trait_items.contains(&function),
                async_fn: false,
                is_async: false,
                attributes: Vec::new(),
            };
            self.functions
                .insert(function, FunctionId(self.facts.functions.len()));
            self.facts.functions.push(fact);
        }
    }

    fn resolve_dispatch(&mut self) {
        let db = self.db;
        for (function, id) in &self.functions {
            let Some(hir::AssocItemContainer::Impl(block)) =
                function.as_assoc_item(db).map(|item| item.container(db))
            else {
                continue;
            };
            let Some(implemented) = block.trait_(db) else {
                continue;
            };
            let name = function.name(db);
            let declared = implemented
                .items(db)
                .into_iter()
                .filter_map(as_function)
                .find(|method| method.name(db) == name)
                .and_then(|method| self.functions.get(&method));
            self.facts.functions[id.0].dispatch = Some(match declared {
                Some(method) => Dispatch::Local(*method),
                None => Dispatch::External,
            });
        }
    }

    fn walk_module(&mut self, module: hir::Module) {
        let source = module.definition_source(self.db);
        let root = self.sema.parse_or_expand(source.file_id);
        let node = match &source.value {
            hir::ModuleSource::SourceFile(_) => root,
            hir::ModuleSource::Module(inline) => {
                let range = inline.syntax().text_range();
                let Some(node) = root
                    .descendants()
                    .find(|node| node.text_range() == range && ast::Module::can_cast(node.kind()))
                else {
                    return;
                };
                node
            }
            hir::ModuleSource::BlockExpr(_) => return,
        };
        let id = self.modules[&module];
        if matches!(source.value, hir::ModuleSource::SourceFile(_)) {
            let file = self.site(&node).file;
            let lines = source
                .file_id
                .file_id()
                .map(|file| self.text(file.file_id(self.db)).lines().count());
            let fact = &mut self.facts.modules[id.0];
            fact.lines = lines.unwrap_or(0);
            fact.file = Some(file);
        }
        self.walk(&node, id, None, 0, &Lexical::default());
    }

    fn walk(
        &mut self,
        start: &SyntaxNode,
        module: ModuleId,
        context: Option<FunctionId>,
        depth: u8,
        inherited: &Lexical,
    ) {
        let mut events = start.preorder();
        while let Some(event) = events.next() {
            let WalkEvent::Enter(node) = event else {
                continue;
            };
            if node != *start
                && ast::Module::cast(node.clone()).is_some_and(|inner| inner.item_list().is_some())
            {
                // An inline child module is walked as a module of its own.
                events.skip_subtree();
                continue;
            }
            if let Some(function) = ast::Fn::cast(node.clone()) {
                self.locate_function(&function);
                self.note_unsafe(&node, module, context, depth);
            } else if let Some(UnsafeKind::Block | UnsafeKind::Impl | UnsafeKind::Trait) =
                unsafe_kind(&node)
            {
                self.note_unsafe(&node, module, context, depth);
            } else if let Some(item) = ast::Struct::cast(node.clone()) {
                self.expose_fields(&item, module);
            } else if let Some(attr) = ast::Attr::cast(node.clone()) {
                self.note_attribute(&attr, module);
            } else if let Some(call) = ast::MacroCall::cast(node.clone()) {
                let declarative = self
                    .sema
                    .resolve_macro_call(&call)
                    .is_some_and(|resolved| !resolved.is_proc_macro());
                if !declarative && let Some(input) = call.token_tree() {
                    let tokens: Vec<_> = input
                        .syntax()
                        .descendants_with_tokens()
                        .filter_map(|element| element.into_token())
                        .filter(|token| !token.kind().is_trivia())
                        .collect();
                    self.note_proc_macro_paths(&node, &tokens, false, module);
                } else if depth < EXPANSION_DEPTH
                    && let Some(expansion) = self.sema.expand_macro_call(&call)
                {
                    let context = self.enclosing(&node).or(context);
                    let lexical = self.lexical(&node, inherited);
                    self.walk(&expansion.value, module, context, depth + 1, &lexical);
                }
            } else if let Some(call) = ast::MethodCallExpr::cast(node.clone()) {
                match self.sema.resolve_method_call(&call) {
                    Some(callee) => {
                        if guard_shaped(&call) {
                            self.note_acquisition(&call, callee, module, context, depth, inherited);
                        }
                        let callee = hir::ModuleDef::Function(callee);
                        self.record(callee, &node, module, context, inherited);
                    }
                    None => self.facts.unresolved_calls += 1,
                }
            } else if let Some(path) = ast::Path::cast(node.clone()) {
                // A qualifier is part of a longer path, and the path of
                // `pub(crate)` grants visibility without naming a dependency.
                let incidental = node.parent().is_some_and(|parent| {
                    ast::Path::can_cast(parent.kind())
                        || ast::VisibilityInner::can_cast(parent.kind())
                });
                if !incidental
                    && let Some(hir::PathResolution::Def(definition)) =
                        self.sema.resolve_path(&path)
                {
                    self.reexport(definition, &path, module);
                    self.record(definition, &node, module, context, inherited);
                }
            }
        }
    }

    /// The nearest enclosing function the catalog knows.
    fn enclosing(&self, node: &SyntaxNode) -> Option<FunctionId> {
        node.ancestors()
            .filter_map(ast::Fn::cast)
            .find_map(|function| self.functions.get(&self.sema.to_def(&function)?).copied())
    }

    fn record(
        &mut self,
        definition: hir::ModuleDef,
        node: &SyntaxNode,
        module: ModuleId,
        context: Option<FunctionId>,
        inherited: &Lexical,
    ) {
        let db = self.db;
        let from = self.enclosing(node).or(context);
        let lexical = self.lexical(node, inherited);
        // A `use` brings a name into scope; it calls nothing, and a call
        // through the name is recorded where it is written.
        let imported = node
            .ancestors()
            .any(|ancestor| ast::UseTree::can_cast(ancestor.kind()));
        if let hir::ModuleDef::Function(callee) = definition
            && !imported
        {
            let to = match self.functions.get(&callee) {
                Some(id) => Callee::Local(*id),
                None => Callee::External(function_path(db, callee)),
            };
            if invoked(node).is_some_and(|call| discarded(&call)) {
                let site = self.site(node);
                self.facts.discards.push(Discard {
                    from,
                    module,
                    to: to.clone(),
                    site,
                });
            }
            if Some(&to) != from.map(Callee::Local).as_ref()
                && self
                    .seen_calls
                    .insert((from, module, to.clone(), lexical.clone()))
            {
                let site = self.site(node);
                self.facts.calls.push(Call {
                    from,
                    module,
                    to,
                    site,
                    asynchronous: lexical.asynchronous,
                    within: lexical.within.clone(),
                });
            }
        }
        let owner = match definition {
            hir::ModuleDef::Module(owner) => Some(owner),
            other => other.module(db),
        };
        let Some(to) = owner.and_then(|owner| self.modules.get(&owner)).copied() else {
            return;
        };
        if to == module {
            return;
        }
        let item = match definition {
            hir::ModuleDef::Module(_) => self.facts.module(to).path.clone(),
            hir::ModuleDef::Function(function) => function_path(db, function),
            other => match other.name(db) {
                Some(name) => format!("{}::{}", self.facts.module(to).path, name.as_str()),
                None => return,
            },
        };
        let test = lexical.test || from.is_some_and(|id| self.facts.function(id).test);
        if self.seen_uses.insert((module, to, item.clone(), test)) {
            let site = self.site(node);
            self.facts.uses.push(Use {
                from: module,
                to,
                item,
                site,
                test,
            });
        }
    }

    /// Records where a function is written and what its signature exposes.
    fn locate_function(&mut self, source: &ast::Fn) {
        let db = self.db;
        let Some(function) = self.sema.to_def(source) else {
            return;
        };
        let Some(id) = self.functions.get(&function).copied() else {
            return;
        };
        let anchor = source
            .name()
            .map_or_else(|| source.syntax().clone(), |name| name.syntax().clone());
        let site = self.site(&anchor);
        let attributed = source.attrs().any(|attr| {
            let path = attr.path().map(|path| path.syntax().text().to_string());
            let last = path.as_deref().and_then(|path| path.rsplit("::").next());
            matches!(last, Some("test" | "bench" | "rstest" | "test_case"))
        });
        // A symbol the linker exports, a function with a foreign ABI that
        // other languages call, or a procedural macro the compiler runs.
        let exported = source.abi().is_some()
            || source.attrs().any(|attr| {
                let text = attr.syntax().text().to_string();
                let path = attr.path().map(|path| path.syntax().text().to_string());
                text.contains("no_mangle")
                    || text.contains("export_name")
                    || matches!(
                        path.as_deref(),
                        Some("proc_macro" | "proc_macro_derive" | "proc_macro_attribute")
                    )
            });
        let async_fn = source.async_token().is_some();
        let holds_async = source.body().is_some_and(|body| {
            body.syntax().descendants().any(|node| {
                async_scope(&node)
                    && node
                        .ancestors()
                        .find_map(ast::Fn::cast)
                        .is_some_and(|owner| owner.syntax() == source.syntax())
            })
        });
        let attributes: Vec<String> = source
            .attrs()
            .filter_map(|attr| attr.path())
            .map(|path| {
                path.syntax()
                    .text()
                    .to_string()
                    .chars()
                    .filter(|ch| !ch.is_whitespace())
                    .collect::<String>()
            })
            .filter(|path| !path.is_empty())
            .collect();
        let fact = &mut self.facts.functions[id.0];
        fact.site = Some(site.clone());
        fact.test |= attributed;
        fact.entry |= exported;
        fact.async_fn = async_fn;
        fact.is_async = async_fn || holds_async;
        fact.attributes = attributes;
        if !fact.public || fact.test || fact.dispatch.is_some() {
            return;
        }
        let module = fact.module;
        let item = fact.path.clone();
        let mut types: Vec<_> = function
            .assoc_fn_params(db)
            .iter()
            .map(|parameter| parameter.ty().clone())
            .collect();
        let returned = function.ret_type(db);
        types.push(returned.clone());
        let mut foreign = Vec::new();
        for ty in types {
            ty.walk(db, |part| {
                foreign.extend(foreign_type(db, &self.members, &part))
            });
        }
        self.expose(item, module, foreign, site);
        let shape = shape(db, &returned, 0);
        if !matches!(shape, Shape::Other) {
            self.facts.returns.push(Returned {
                function: id,
                shape,
            });
        }
    }

    /// Where a reference runs: whether in async code, and inside which calls'
    /// argument closures. Inside a macro expansion the macro call's own
    /// context carries over, since the expansion has no function of its own.
    fn lexical(&self, node: &SyntaxNode, inherited: &Lexical) -> Lexical {
        let mut lexical = Lexical::default();
        let mut previous = node.clone();
        for ancestor in node.ancestors() {
            lexical.test |=
                ast::AnyHasAttrs::cast(ancestor.clone()).is_some_and(|item| cfg_test(&item));
            if let Some(function) = ast::Fn::cast(ancestor.clone()) {
                lexical.asynchronous |= function.async_token().is_some();
                lexical.test |= inherited.test;
                return lexical;
            }
            lexical.asynchronous |= async_scope(&ancestor);
            let argument = ast::ClosureExpr::can_cast(previous.kind())
                || ast::PathExpr::can_cast(previous.kind());
            if argument
                && ast::ArgList::can_cast(ancestor.kind())
                && let Some(path) = ancestor.parent().and_then(|call| self.callee_path(&call))
            {
                lexical.within.push(path);
            }
            previous = ancestor;
        }
        lexical.asynchronous |= inherited.asynchronous;
        lexical.test |= inherited.test;
        lexical.within.extend(inherited.within.iter().cloned());
        lexical
    }

    /// The resolved path of the function a call expression calls.
    fn callee_path(&self, call: &SyntaxNode) -> Option<String> {
        let function = if let Some(call) = ast::MethodCallExpr::cast(call.clone()) {
            self.sema.resolve_method_call(&call)?
        } else {
            let ast::Expr::PathExpr(callee) = ast::CallExpr::cast(call.clone())?.expr()? else {
                return None;
            };
            match self.sema.resolve_path(&callee.path()?)? {
                hir::PathResolution::Def(hir::ModuleDef::Function(function)) => function,
                _ => return None,
            }
        };
        Some(function_path(self.db, function))
    }

    /// Records a call shaped like a lock acquisition: which declaration its
    /// receiver names, how long its guard lives, and, for an identified
    /// lock, what runs while the guard is held.
    fn note_acquisition(
        &mut self,
        call: &ast::MethodCallExpr,
        method: hir::Function,
        module: ModuleId,
        context: Option<FunctionId>,
        depth: u8,
        inherited: &Lexical,
    ) {
        let node = call.syntax();
        let function = self.enclosing(node).or(context);
        let lexical = self.lexical(node, inherited);
        let test = lexical.test
            || self.facts.module(module).test_only
            || function.is_some_and(|id| self.facts.function(id).test);
        let lock = call
            .receiver()
            .and_then(|receiver| self.lock_identity(receiver));
        let (hold, scope, mut released) = guard_scope(node);
        if call
            .name_ref()
            .is_some_and(|name| name.text().starts_with("try_"))
        {
            released.extend(failed_branches(node, &scope));
        }
        let mut held = Vec::new();
        if lock.is_some() {
            let mut seen = HashSet::new();
            for root in scope {
                self.collect_held(
                    &root,
                    node,
                    depth,
                    inherited,
                    &lexical.within,
                    &released,
                    &mut seen,
                    &mut held,
                );
            }
        }
        let site = self.site(node);
        self.facts.acquisitions.push(Acquisition {
            function,
            module,
            site,
            method: function_path(self.db, method),
            lock,
            hold,
            test,
            within: lexical.within,
            held,
        });
    }

    /// The declaration a lock's receiver names: a field of a struct or
    /// union, however it is reached, or a `static`.
    fn lock_identity(&self, receiver: ast::Expr) -> Option<String> {
        let db = self.db;
        let mut receiver = receiver;
        loop {
            receiver = match receiver {
                ast::Expr::ParenExpr(inner) => inner.expr()?,
                ast::Expr::RefExpr(inner) => inner.expr()?,
                ast::Expr::PrefixExpr(inner)
                    if matches!(inner.op_kind(), Some(ast::UnaryOp::Deref)) =>
                {
                    inner.expr()?
                }
                _ => break,
            };
        }
        match receiver {
            ast::Expr::FieldExpr(access) => {
                let field = self.sema.resolve_field(&access)?.left()?;
                let (owner, name) = match field.parent_def(db) {
                    hir::Variant::Struct(item) => (item.module(db), item.name(db)),
                    hir::Variant::Union(item) => (item.module(db), item.name(db)),
                    hir::Variant::EnumVariant(_) => return None,
                };
                Some(format!(
                    "{}::{}::{}",
                    module_path(db, owner),
                    name.as_str(),
                    field.name(db).as_str()
                ))
            }
            ast::Expr::PathExpr(path) => match self.sema.resolve_path(&path.path()?)? {
                hir::PathResolution::Def(hir::ModuleDef::Static(item)) => Some(format!(
                    "{}::{}",
                    module_path(db, item.module(db)),
                    item.name(db).as_str()
                )),
                _ => None,
            },
            _ => None,
        }
    }

    /// Collects what runs under `root` while the guard of `acquisition` is
    /// held: identified lock-like calls and calls of functions. Within the
    /// acquisition's own statement only what ends after the call counts, so
    /// a receiver evaluated before it does not. Declarative macros are
    /// expanded; nested items, `async` blocks and `async` closures are left
    /// out, since their code does not run there.
    #[expect(clippy::too_many_arguments)]
    fn collect_held(
        &mut self,
        root: &SyntaxNode,
        acquisition: &SyntaxNode,
        depth: u8,
        inherited: &Lexical,
        outer: &[String],
        released: &[TextRange],
        seen: &mut HashSet<(Holding, Vec<String>)>,
        held: &mut Vec<Held>,
    ) {
        let after = acquisition.text_range().end();
        let same_tree = acquisition.ancestors().any(|ancestor| ancestor == *root);
        let mut events = root.preorder();
        while let Some(event) = events.next() {
            let WalkEvent::Enter(node) = event else {
                continue;
            };
            let range = node.text_range();
            if (same_tree && range.end() <= after)
                || released.iter().any(|gone| gone.contains_range(range))
            {
                events.skip_subtree();
                continue;
            }
            if node != *root && (async_scope(&node) || deferred_item(&node)) {
                events.skip_subtree();
                continue;
            }
            let what = if let Some(call) = ast::MacroCall::cast(node.clone()) {
                let declarative = self
                    .sema
                    .resolve_macro_call(&call)
                    .is_some_and(|resolved| !resolved.is_proc_macro());
                if declarative
                    && depth < EXPANSION_DEPTH
                    && let Some(expansion) = self.sema.expand_macro_call(&call)
                {
                    let lexical = self.lexical(&node, inherited);
                    self.collect_held(
                        &expansion.value,
                        acquisition,
                        depth + 1,
                        &lexical,
                        outer,
                        &[],
                        seen,
                        held,
                    );
                }
                events.skip_subtree();
                continue;
            } else if let Some(call) = ast::MethodCallExpr::cast(node.clone()) {
                let Some(method) = self.sema.resolve_method_call(&call) else {
                    continue;
                };
                let lock = guard_shaped(&call)
                    .then(|| {
                        call.receiver()
                            .and_then(|receiver| self.lock_identity(receiver))
                    })
                    .flatten();
                match lock {
                    Some(lock) => Holding::Acquire {
                        method: function_path(self.db, method),
                        lock,
                    },
                    None => Holding::Call(self.callee(method)),
                }
            } else if let Some(call) = ast::CallExpr::cast(node.clone()) {
                let Some(ast::Expr::PathExpr(callee)) = call.expr() else {
                    continue;
                };
                match callee.path().and_then(|path| self.sema.resolve_path(&path)) {
                    Some(hir::PathResolution::Def(hir::ModuleDef::Function(function))) => {
                        Holding::Call(self.callee(function))
                    }
                    _ => continue,
                }
            } else {
                continue;
            };
            let mut within = self.lexical(&node, inherited).within;
            if within.ends_with(outer) {
                within.truncate(within.len() - outer.len());
            }
            let first = matches!(what, Holding::Acquire { .. })
                || seen.insert((what.clone(), within.clone()));
            if first {
                let site = self.site(&node);
                held.push(Held { what, site, within });
            }
        }
    }

    fn callee(&self, function: hir::Function) -> Callee {
        match self.functions.get(&function) {
            Some(id) => Callee::Local(*id),
            None => Callee::External(function_path(self.db, function)),
        }
    }

    /// Records an `unsafe` block, function, implementation or trait. Inside a
    /// macro expansion only one the macro's input wrote counts, not one the
    /// macro's own definition supplies.
    fn note_unsafe(
        &mut self,
        node: &SyntaxNode,
        module: ModuleId,
        context: Option<FunctionId>,
        depth: u8,
    ) {
        let Some(kind) = unsafe_kind(node) else {
            return;
        };
        if depth > 0 {
            let range = self.sema.original_range(node);
            let text = self.text(range.file_id.file_id(self.db));
            let written = text
                .get(usize::from(range.range.start())..usize::from(range.range.end()))
                .unwrap_or_default();
            if !written.starts_with("unsafe") {
                return;
            }
        }
        let function = self.enclosing(node).or(context);
        let compiled_for_tests = node.ancestors().any(|ancestor| {
            ast::Impl::cast(ancestor.clone()).is_some_and(|item| cfg_test(&item))
                || ast::Trait::cast(ancestor.clone()).is_some_and(|item| cfg_test(&item))
                || ast::Fn::cast(ancestor).is_some_and(|item| cfg_test(&item))
        });
        let test = compiled_for_tests
            || self.facts.module(module).test_only
            || function.is_some_and(|id| self.facts.function(id).test);
        let module_path = || self.facts.module(module).path.clone();
        let item = match kind {
            UnsafeKind::Block | UnsafeKind::Fn => match function {
                Some(id) => self.facts.function(id).path.clone(),
                None => module_path(),
            },
            UnsafeKind::Impl => {
                let item = ast::Impl::cast(node.clone());
                let written = |part: Option<ast::Type>| {
                    part.map(|part| words(&part.syntax().text().to_string()))
                        .unwrap_or_else(|| "_".to_owned())
                };
                let trait_ = written(item.as_ref().and_then(ast::Impl::trait_));
                let self_ty = written(item.as_ref().and_then(ast::Impl::self_ty));
                format!("{trait_} for {self_ty}")
            }
            UnsafeKind::Trait => {
                let name = ast::Trait::cast(node.clone())
                    .and_then(|item| item.name())
                    .map(|name| name.text().to_string())
                    .unwrap_or_default();
                format!("{}::{name}", module_path())
            }
        };
        let site = self.site(node);
        self.facts.unsafety.push(Unsafe {
            kind,
            item,
            module,
            function,
            test,
            site,
        });
    }

    /// Records the paths an attribute names for a procedural macro: string
    /// literals that read as paths, and paths written as the value of a
    /// `key = value` pair. Attributes the compiler itself reads name no
    /// function and are skipped.
    fn note_attribute(&mut self, attr: &ast::Attr, module: ModuleId) {
        const COMPILER: [&str; 14] = [
            "doc",
            "cfg",
            "path",
            "allow",
            "warn",
            "deny",
            "forbid",
            "expect",
            "must_use",
            "deprecated",
            "inline",
            "repr",
            "derive",
            "test",
        ];
        let name = attr.path().map(|path| path.syntax().text().to_string());
        if name.as_deref().is_none_or(|name| COMPILER.contains(&name)) {
            return;
        }
        let tokens: Vec<_> = attr
            .syntax()
            .descendants_with_tokens()
            .filter_map(|element| element.into_token())
            .filter(|token| !token.kind().is_trivia())
            .skip_while(|token| token.text() != "(" && token.text() != "=")
            .collect();
        self.note_proc_macro_paths(attr.syntax(), &tokens, true, module);
    }

    /// Records the functions the input of a procedural macro calls, which
    /// the analysis cannot see because the macro does not run: a path
    /// followed by `(`, and the name of a method call. With `values`, also
    /// string literals that read as paths and paths written after `=`.
    fn note_proc_macro_paths(
        &mut self,
        anchor: &SyntaxNode,
        tokens: &[ra_ap_syntax::SyntaxToken],
        values: bool,
        module: ModuleId,
    ) {
        let in_path = |token: &ra_ap_syntax::SyntaxToken| {
            token.kind() == ra_ap_syntax::SyntaxKind::IDENT
                || matches!(
                    token.text(),
                    ":" | "::" | "crate" | "self" | "super" | "Self"
                )
        };
        let mut written: Vec<String> = Vec::new();
        let mut run = String::new();
        for (index, token) in tokens.iter().enumerate() {
            if in_path(token) {
                run.push_str(token.text());
                continue;
            }
            if token.text() == "(" && !run.is_empty() {
                written.push(run.clone());
            }
            run.clear();
            if !values {
                continue;
            }
            if let Some(literal) = ast::String::cast(token.clone()) {
                if let Ok(value) = literal.value() {
                    written.push(value.into_owned());
                }
            } else if token.text() == "=" {
                let value: String = tokens[index + 1..]
                    .iter()
                    .take_while(|next| in_path(next))
                    .map(|next| next.text().to_owned())
                    .collect();
                written.push(value);
            }
        }
        let site = self.site(anchor);
        for text in written {
            if let Some(path) = attribute_path(&text) {
                self.facts.attribute_paths.push(AttributePath {
                    module,
                    path,
                    site: site.clone(),
                });
            }
        }
    }

    /// A `pub use` of an item another package owns makes that item part of
    /// this library's API.
    fn reexport(&mut self, definition: hir::ModuleDef, path: &ast::Path, module: ModuleId) {
        let db = self.db;
        let Some(tree) = path.syntax().parent().and_then(ast::UseTree::cast) else {
            return;
        };
        let public = tree
            .syntax()
            .ancestors()
            .find_map(ast::Use::cast)
            .and_then(|item| item.visibility())
            .is_some_and(|visibility| visibility.syntax().text() == "pub");
        // The prefix of `pub use a::{b, c}` names nothing by itself.
        if !public || !self.facts.module(module).public || tree.use_tree_list().is_some() {
            return;
        }
        let (owner, name) = match definition {
            hir::ModuleDef::Module(owner) => (owner, None),
            other => match (other.module(db), other.name(db)) {
                (Some(owner), name) => (owner, name),
                _ => return,
            },
        };
        if !foreign_crate(db, &self.members, owner.krate(db)) {
            return;
        }
        let defined = match &name {
            Some(name) => format!("{}::{}", module_path(db, owner), name.as_str()),
            None => module_path(db, owner),
        };
        let renamed = tree
            .rename()
            .and_then(|rename| rename.name())
            .map(|name| name.text().to_string());
        let exported = match (renamed, tree.star_token(), &name) {
            (Some(renamed), _, _) => renamed,
            (None, Some(_), _) => "*".to_owned(),
            (None, None, Some(name)) => name.as_str().to_owned(),
            (None, None, None) => defined.rsplit("::").next().unwrap_or_default().to_owned(),
        };
        let item = format!("{}::{exported}", self.facts.module(module).path);
        let site = self.site(path.syntax());
        let foreign = Foreign {
            path: defined,
            kind: item_kind(definition),
            item: definition,
        };
        self.expose(item, module, vec![foreign], site);
    }

    fn expose_fields(&mut self, source: &ast::Struct, module: ModuleId) {
        let db = self.db;
        let Some(item) = self.sema.to_def(source) else {
            return;
        };
        if !self.surface.adts.contains(&hir::Adt::Struct(item)) {
            return;
        }
        let owner = format!(
            "{}::{}",
            self.facts.module(module).path,
            item.name(db).as_str()
        );
        let site = self.site(source.syntax());
        for field in item.fields(db) {
            if field.visibility(db) != hir::Visibility::Public {
                continue;
            }
            let mut foreign = Vec::new();
            field.ty(db).walk(db, |part| {
                foreign.extend(foreign_type(db, &self.members, &part))
            });
            let name = format!("{owner}.{}", field.name(db).as_str());
            self.expose(name, module, foreign, site.clone());
        }
    }

    fn expose(&mut self, item: String, module: ModuleId, mut foreign: Vec<Foreign>, site: Site) {
        let fact = self.facts.module(module);
        if fact.target != TargetKind::Lib || fact.test_only {
            return;
        }
        foreign.sort_by(|a, b| a.path.cmp(&b.path));
        foreign.dedup_by(|a, b| a.path == b.path);
        for foreign in foreign {
            let aliases = self.aliases(foreign.item, &foreign.path);
            self.facts.exposures.push(Exposure {
                item: item.clone(),
                module,
                foreign: foreign.path,
                kind: foreign.kind,
                aliases,
                site: site.clone(),
            });
        }
    }

    /// The public paths through which the package that owns `item` exports
    /// it, other than the path that defines it.
    fn aliases(&mut self, item: hir::ModuleDef, defined: &str) -> Vec<String> {
        let db = self.db;
        let owner = match item {
            hir::ModuleDef::Module(module) => Some(module),
            other => other.module(db),
        };
        let Some(krate) = owner.map(|module| module.krate(db)) else {
            return Vec::new();
        };
        let table = self.exported.entry(krate).or_insert_with(|| {
            let mut table: HashMap<hir::ModuleDef, Vec<String>> = HashMap::new();
            for (path, item) in exported_items(db, krate) {
                table.entry(item).or_default().push(path);
            }
            table
        });
        let mut paths = table.get(&item).cloned().unwrap_or_default();
        paths.retain(|path| path != defined);
        paths.sort();
        paths.dedup();
        paths
    }

    /// The kind of target a crate is, when it is a workspace member.
    fn target(&self, root_file: &Path, krate: hir::Crate) -> Option<(TargetKind, bool)> {
        match &self.layout.members {
            // rust-analyzer calls every path dependency local; membership is Cargo's to say.
            Members::Targets(targets) => targets.get(root_file).copied(),
            Members::Local { publishable } => {
                if !matches!(krate.origin(self.db), CrateOrigin::Local { .. }) {
                    return None;
                }
                let kind = if root_file.ends_with("main.rs") {
                    TargetKind::Bin
                } else if root_file.starts_with("/tests") {
                    TargetKind::Test
                } else {
                    TargetKind::Lib
                };
                Some((kind, *publishable))
            }
        }
    }

    fn text(&self, file: FileId) -> String {
        self.db.file_text(file).text(self.db).to_string()
    }

    fn absolute(&self, file: FileId) -> PathBuf {
        let root = self.db.file_source_root(file).source_root_id(self.db);
        let root = self.db.source_root(root).source_root(self.db);
        let Some(path) = root.path_for_file(&file) else {
            return PathBuf::new();
        };
        match path.as_path() {
            Some(path) if self.layout.on_disk => {
                let path: &Path = path.as_ref();
                path.canonicalize().unwrap_or_else(|_| path.to_path_buf())
            }
            _ => PathBuf::from(path.to_string()),
        }
    }

    fn site(&mut self, node: &SyntaxNode) -> Site {
        let range = self.sema.original_range(node);
        let file = range.file_id.file_id(self.db);
        let absolute = self.absolute(file);
        let text = self.text(file);
        let starts = self.line_starts.entry(file).or_insert_with(|| {
            let mut starts = vec![0];
            starts.extend(
                text.bytes()
                    .enumerate()
                    .filter(|(_, byte)| *byte == b'\n')
                    .map(|(offset, _)| offset as u32 + 1),
            );
            starts
        });
        let offset = u32::from(range.range.start());
        let line = starts.partition_point(|start| *start <= offset) as u32;
        let relative = absolute
            .strip_prefix(&self.layout.root)
            .unwrap_or(&absolute);
        let file = relative
            .components()
            .map(|part| part.as_os_str().to_string_lossy())
            .collect::<Vec<_>>()
            .join("/");
        Site { file, line }
    }
}

/// Where a reference runs, as far as the syntax around it tells.
#[derive(Clone, Default, PartialEq, Eq, Hash)]
struct Lexical {
    asynchronous: bool,
    within: Vec<String>,
    /// An enclosing item is compiled only for tests.
    test: bool,
}

/// An `async` block or an `async` closure.
fn async_scope(node: &SyntaxNode) -> bool {
    ast::BlockExpr::cast(node.clone()).is_some_and(|block| block.async_token().is_some())
        || ast::ClosureExpr::cast(node.clone())
            .is_some_and(|closure| closure.async_token().is_some())
}

/// What an `unsafe` keyword on this node opens, if it carries one.
fn unsafe_kind(node: &SyntaxNode) -> Option<UnsafeKind> {
    if let Some(block) = ast::BlockExpr::cast(node.clone()) {
        block.unsafe_token().map(|_| UnsafeKind::Block)
    } else if let Some(function) = ast::Fn::cast(node.clone()) {
        function.unsafe_token().map(|_| UnsafeKind::Fn)
    } else if let Some(item) = ast::Impl::cast(node.clone()) {
        item.unsafe_token().map(|_| UnsafeKind::Impl)
    } else if let Some(item) = ast::Trait::cast(node.clone()) {
        item.unsafe_token().map(|_| UnsafeKind::Trait)
    } else {
        None
    }
}

/// Method names that take a lock and return its guard when called with no
/// arguments, on the standard library's, `tokio`'s and `lock_api`'s locks.
const GUARD_METHODS: [&str; 16] = [
    "lock",
    "read",
    "write",
    "try_lock",
    "try_read",
    "try_write",
    "blocking_lock",
    "blocking_read",
    "blocking_write",
    "lock_owned",
    "read_owned",
    "write_owned",
    "try_lock_owned",
    "try_read_owned",
    "try_write_owned",
    "upgradable_read",
];

/// Methods of a lock's result that keep its guard: `.unwrap()` and the like.
const GUARD_KEEPERS: [&str; 6] = [
    "unwrap",
    "expect",
    "unwrap_or_else",
    "unwrap_unchecked",
    "map_err",
    "ok",
];

/// A method call with no arguments and the name of a lock acquisition.
fn guard_shaped(call: &ast::MethodCallExpr) -> bool {
    call.name_ref()
        .is_some_and(|name| GUARD_METHODS.contains(&name.text().to_string().as_str()))
        && call
            .arg_list()
            .is_some_and(|arguments| arguments.args().next().is_none())
}

/// The expression that holds the guard a lock-like call returns: the call
/// itself, or the `.unwrap()`, `.expect()`, `?`, `.await` or parentheses
/// around it.
fn guard_expression(call: &SyntaxNode) -> SyntaxNode {
    let mut current = call.clone();
    while let Some(parent) = current.parent() {
        let keeps = ast::ParenExpr::can_cast(parent.kind())
            || ast::TryExpr::can_cast(parent.kind())
            || ast::AwaitExpr::can_cast(parent.kind())
            || ast::MethodCallExpr::cast(parent.clone()).is_some_and(|outer| {
                outer
                    .receiver()
                    .is_some_and(|receiver| receiver.syntax() == &current)
                    && outer.name_ref().is_some_and(|name| {
                        GUARD_KEEPERS.contains(&name.text().to_string().as_str())
                    })
            });
        if !keeps {
            break;
        }
        current = parent;
    }
    current
}

/// How long the guard a lock-like call returns lives, and the syntax that
/// runs while it is held: for a bound guard, the statements after the `let`
/// up to the end of the block or a `drop(name);`; for a temporary, its
/// temporary scope.
fn guard_scope(call: &SyntaxNode) -> (Hold, Vec<SyntaxNode>, Vec<TextRange>) {
    let guard = guard_expression(call);
    let parent = guard.parent();
    if let Some(binding) = parent.clone().and_then(ast::LetStmt::cast)
        && binding
            .initializer()
            .is_some_and(|value| value.syntax() == &guard)
    {
        let name = match binding.pat() {
            Some(ast::Pat::WildcardPat(_)) => return (Hold::Discarded, Vec::new(), Vec::new()),
            Some(ast::Pat::IdentPat(pattern)) => pattern.name().map(|name| name.text().to_string()),
            _ => None,
        };
        let following: Vec<_> = binding
            .syntax()
            .siblings(ra_ap_syntax::Direction::Next)
            .skip(1)
            .take_while(|statement| name.as_deref().is_none_or(|name| !drops(statement, name)))
            .collect();
        // A `drop(name);` in a nested block releases the guard for the rest
        // of that block, though not after it.
        let released = name.as_deref().map_or_else(Vec::new, |name| {
            following
                .iter()
                .flat_map(SyntaxNode::descendants)
                .filter(|statement| drops(statement, name))
                .filter_map(|statement| {
                    let block = statement
                        .parent()
                        .filter(|parent| ast::StmtList::can_cast(parent.kind()))?;
                    Some(TextRange::new(
                        statement.text_range().start(),
                        block.text_range().end(),
                    ))
                })
                .collect()
        });
        return (Hold::Bound, following, released);
    }
    if let Some(assignment) = parent.and_then(ast::BinExpr::cast)
        && matches!(assignment.op_kind(), Some(ast::BinaryOp::Assignment { .. }))
    {
        return (Hold::Stored, Vec::new(), Vec::new());
    }
    (Hold::Temporary, vec![temporary_scope(&guard)], Vec::new())
}

/// Where a `try_` acquisition tested by a `match` or `if let` holds no
/// guard: the arms matching `Err` or `None`, and the `else` branch.
fn failed_branches(call: &SyntaxNode, scope: &[SyntaxNode]) -> Vec<TextRange> {
    let mut failed = Vec::new();
    for ancestor in call.ancestors() {
        if !scope
            .iter()
            .any(|root| root.text_range().contains_range(ancestor.text_range()))
        {
            break;
        }
        if let Some(test) = ast::MatchExpr::cast(ancestor.clone())
            && test.expr().is_some_and(|tested| {
                tested
                    .syntax()
                    .text_range()
                    .contains_range(call.text_range())
            })
        {
            let arms = test
                .match_arm_list()
                .into_iter()
                .flat_map(|list| list.arms());
            for arm in arms {
                let pattern = arm.pat().map(|pattern| pattern.syntax().text().to_string());
                if pattern.is_some_and(|pattern| {
                    pattern.starts_with("Err") || pattern.starts_with("None")
                }) {
                    failed.push(arm.syntax().text_range());
                }
            }
        } else if let Some(test) = ast::IfExpr::cast(ancestor.clone())
            && test.condition().is_some_and(|tested| {
                tested
                    .syntax()
                    .text_range()
                    .contains_range(call.text_range())
            })
            && let Some(otherwise) = test.else_branch()
        {
            failed.push(otherwise.syntax().text_range());
        }
    }
    failed
}

/// The smallest temporary scope around `expression`: its statement, an `if`
/// or `while` condition without `let`, a match guard, a match arm's
/// expression, the right side of `&&` or `||`, a closure body, or a block's
/// tail expression. A condition with `let` keeps its temporaries through the
/// whole `if` or `while`, so the scope grows past it.
fn temporary_scope(expression: &SyntaxNode) -> SyntaxNode {
    let mut current = expression.clone();
    while let Some(parent) = current.parent() {
        if ast::ExprStmt::can_cast(parent.kind())
            || ast::LetStmt::can_cast(parent.kind())
            || ast::MatchGuard::can_cast(parent.kind())
        {
            return parent;
        }
        let condition = (ast::IfExpr::can_cast(parent.kind())
            || ast::WhileExpr::can_cast(parent.kind()))
            && parent.children().next().as_ref() == Some(&current)
            && !current
                .descendants()
                .any(|node| ast::LetExpr::can_cast(node.kind()));
        let arm = ast::MatchArm::cast(parent.clone())
            .and_then(|arm| arm.expr())
            .is_some_and(|value| value.syntax() == &current);
        let lazy_right = ast::BinExpr::cast(parent.clone()).is_some_and(|operation| {
            matches!(operation.op_kind(), Some(ast::BinaryOp::LogicOp(_)))
                && operation
                    .rhs()
                    .is_some_and(|right| right.syntax() == &current)
        });
        if condition
            || arm
            || lazy_right
            || ast::StmtList::can_cast(parent.kind())
            || ast::ClosureExpr::can_cast(parent.kind())
            || ast::Item::can_cast(parent.kind())
        {
            return current;
        }
        current = parent;
    }
    current
}

/// The statement is `drop(name);` or `mem::drop(name);`.
fn drops(statement: &SyntaxNode, name: &str) -> bool {
    let Some(ast::Expr::CallExpr(call)) =
        ast::ExprStmt::cast(statement.clone()).and_then(|statement| statement.expr())
    else {
        return false;
    };
    let callee = call.expr().map(|callee| callee.syntax().text().to_string());
    let mut arguments = call.arg_list().into_iter().flat_map(|list| list.args());
    let argument = arguments
        .next()
        .map(|value| value.syntax().text().to_string());
    callee.is_some_and(|callee| callee == "drop" || callee.ends_with("::drop"))
        && argument.as_deref() == Some(name)
        && arguments.next().is_none()
}

/// A nested item, whose code does not run where it is written. A macro call
/// is an item too, but is expanded instead.
fn deferred_item(node: &SyntaxNode) -> bool {
    ast::Item::can_cast(node.kind()) && !ast::MacroCall::can_cast(node.kind())
}

/// The call expression a reference is the callee of: a method call itself,
/// or the call around a path in callee position.
fn invoked(node: &SyntaxNode) -> Option<SyntaxNode> {
    if ast::MethodCallExpr::can_cast(node.kind()) {
        return Some(node.clone());
    }
    let callee = node
        .parent()
        .filter(|parent| ast::PathExpr::can_cast(parent.kind()))?;
    let call = callee.parent().and_then(ast::CallExpr::cast)?;
    (call.expr()?.syntax() == &callee).then(|| call.syntax().clone())
}

/// The call's result is thrown away: `call();`, `let _ = call();` or `_ = call();`.
fn discarded(call: &SyntaxNode) -> bool {
    let Some(parent) = call.parent() else {
        return false;
    };
    if ast::ExprStmt::can_cast(parent.kind()) {
        return true;
    }
    if let Some(binding) = ast::LetStmt::cast(parent.clone()) {
        return matches!(binding.pat(), Some(ast::Pat::WildcardPat(_)));
    }
    ast::BinExpr::cast(parent).is_some_and(|assignment| {
        matches!(
            assignment.op_kind(),
            Some(ast::BinaryOp::Assignment { op: None })
        ) && matches!(assignment.lhs(), Some(ast::Expr::UnderscoreExpr(_)))
            && assignment.rhs().is_some_and(|value| value.syntax() == call)
    })
}

/// The path an attribute's text names, without the leading `crate::`,
/// `self::`, `super::` or `Self::` that only anchor it; `None` when the text
/// is not a path.
fn attribute_path(text: &str) -> Option<String> {
    let mut segments: Vec<&str> = text.split("::").collect();
    let anchor = |segment: &str| matches!(segment, "crate" | "$crate" | "self" | "super" | "Self");
    while segments.len() > 1 && anchor(segments[0]) {
        segments.remove(0);
    }
    let identifier = |segment: &str| {
        let mut chars = segment.chars();
        chars
            .next()
            .is_some_and(|first| first == '_' || first.is_ascii_alphabetic())
            && chars.all(|c| c == '_' || c.is_ascii_alphanumeric())
    };
    segments
        .iter()
        .all(|segment| identifier(segment) && !anchor(segment))
        .then(|| segments.join("::"))
}

/// Text with each run of whitespace folded to one space.
fn words(text: &str) -> String {
    text.split_whitespace().collect::<Vec<_>>().join(" ")
}

/// How deep `shape` looks into the arguments of a type.
const SHAPE_DEPTH: u8 = 4;

fn shape(db: &RootDatabase, ty: &hir::Type<'_>, depth: u8) -> Shape {
    if depth >= SHAPE_DEPTH {
        return Shape::Other;
    }
    if let Some((inner, _)) = ty.as_reference() {
        return Shape::Ref(Box::new(shape(db, &inner, depth + 1)));
    }
    if ty.is_str() {
        return Shape::Str;
    }
    if let Some(adt) = ty.as_adt() {
        return Shape::Adt {
            path: format!(
                "{}::{}",
                module_path(db, adt.module(db)),
                adt.name(db).as_str()
            ),
            args: ty
                .type_arguments()
                .map(|arg| shape(db, &arg, depth + 1))
                .collect(),
        };
    }
    if let Some(object) = ty.as_dyn_trait() {
        return Shape::Dyn(format!(
            "{}::{}",
            module_path(db, object.module(db)),
            object.name(db).as_str()
        ));
    }
    Shape::Other
}

/// Flags that only testing tools set, beside `test` itself: a production
/// build never has them.
const TEST_TOOL_FLAGS: [&str; 5] = ["loom", "miri", "fuzzing", "kani", "shuttle"];

/// The item carries a `cfg` attribute that only a test build satisfies. A
/// production build has `test` and the flags of testing tools such as
/// `loom` or `fuzzing` off, and any features; no such build may compile the
/// item. A test build has `test` on and anything else; some such build must
/// compile it. So `cfg(test)`, `cfg(all(test, not(loom)))`,
/// `cfg(all(test, feature = "x"))` and `cfg(any(test, fuzzing))` are
/// test-only, while `cfg(not(test))`, `cfg(not(all(test, loom)))`,
/// `cfg(any(test, feature = "x"))` and `cfg(feature = "x")` are not.
fn cfg_test(item: &impl HasAttrs) -> bool {
    item.attrs().any(|attr| {
        let text: String = attr.syntax().text().to_string();
        let Some(predicate) = Cfg::parse_attribute(&text) else {
            return false;
        };
        let mut atoms = Vec::new();
        predicate.atoms(&mut atoms);
        atoms.sort();
        atoms.dedup();
        atoms.retain(|atom| atom != "test");
        if atoms.len() > 12 {
            return false;
        }
        let set = |bits: u32, atom: &str| {
            atoms
                .iter()
                .position(|other| other == atom)
                .is_some_and(|index| bits & (1 << index) != 0)
        };
        let tool_flags_off = |bits: u32| {
            atoms.iter().enumerate().all(|(index, atom)| {
                !TEST_TOOL_FLAGS.contains(&atom.as_str()) || bits & (1 << index) == 0
            })
        };
        let settings = 0u32..1 << atoms.len();
        let production = settings
            .clone()
            .filter(|bits| tool_flags_off(*bits))
            .any(|bits| predicate.holds(&|atom| atom != "test" && set(bits, atom)));
        let in_tests = settings
            .into_iter()
            .any(|bits| predicate.holds(&|atom| atom == "test" || set(bits, atom)));
        !production && in_tests
    })
}

/// A `cfg` predicate. An atom is a flag such as `test`, or a key and value
/// such as `feature = "x"` written `feature=x`.
enum Cfg {
    Atom(String),
    All(Vec<Cfg>),
    Any(Vec<Cfg>),
    Not(Box<Cfg>),
}

impl Cfg {
    /// Reads `#[cfg(..)]`; any other attribute is `None`.
    fn parse_attribute(text: &str) -> Option<Self> {
        let mut tokens = Vec::new();
        let mut chars = text.chars().peekable();
        while let Some(c) = chars.next() {
            match c {
                '(' | ')' | ',' | '=' | '[' | ']' | '#' => tokens.push(c.to_string()),
                '"' => {
                    let mut literal = String::new();
                    for next in chars.by_ref() {
                        if next == '"' {
                            break;
                        }
                        literal.push(next);
                    }
                    tokens.push(format!("\"{literal}"));
                }
                c if c.is_whitespace() => {}
                c => {
                    let mut word = c.to_string();
                    while let Some(next) = chars.peek().copied() {
                        if next.is_alphanumeric() || next == '_' || next == ':' {
                            word.push(next);
                            chars.next();
                        } else {
                            break;
                        }
                    }
                    tokens.push(word);
                }
            }
        }
        let rest = tokens.strip_prefix(&["#".to_owned(), "[".to_owned()])?;
        let rest = rest.strip_prefix(&["cfg".to_owned(), "(".to_owned()])?;
        let mut position = 0;
        let predicate = Self::parse(rest, &mut position)?;
        (rest.get(position).map(String::as_str) == Some(")")).then_some(predicate)
    }

    fn parse(tokens: &[String], position: &mut usize) -> Option<Self> {
        let word = tokens.get(*position)?.clone();
        *position += 1;
        let next = tokens.get(*position).map(String::as_str);
        match (word.as_str(), next) {
            ("all" | "any" | "not", Some("(")) => {
                *position += 1;
                let mut parts = Vec::new();
                while tokens.get(*position).map(String::as_str) != Some(")") {
                    parts.push(Self::parse(tokens, position)?);
                    if tokens.get(*position).map(String::as_str) == Some(",") {
                        *position += 1;
                    }
                }
                *position += 1;
                Some(match word.as_str() {
                    "all" => Self::All(parts),
                    "any" => Self::Any(parts),
                    _ => Self::Not(Box::new(parts.pop()?)),
                })
            }
            (_, Some("=")) => {
                let value = tokens
                    .get(*position + 1)?
                    .trim_start_matches('"')
                    .to_owned();
                *position += 2;
                Some(Self::Atom(format!("{word}={value}")))
            }
            _ => Some(Self::Atom(word)),
        }
    }

    fn atoms(&self, found: &mut Vec<String>) {
        match self {
            Self::Atom(atom) => found.push(atom.clone()),
            Self::All(parts) | Self::Any(parts) => {
                for part in parts {
                    part.atoms(found);
                }
            }
            Self::Not(part) => part.atoms(found),
        }
    }

    fn holds(&self, set: &dyn Fn(&str) -> bool) -> bool {
        match self {
            Self::Atom(atom) => set(atom),
            Self::All(parts) => parts.iter().all(|part| part.holds(set)),
            Self::Any(parts) => parts.iter().any(|part| part.holds(set)),
            Self::Not(part) => !part.holds(set),
        }
    }
}

fn as_function(item: hir::AssocItem) -> Option<hir::Function> {
    match item {
        hir::AssocItem::Function(function) => Some(function),
        _ => None,
    }
}

fn crate_name(db: &RootDatabase, krate: hir::Crate) -> String {
    krate
        .display_name(db)
        .map_or_else(|| "?".to_owned(), |name| name.crate_name().to_string())
}

fn module_path(db: &RootDatabase, module: hir::Module) -> String {
    let mut parts = vec![crate_name(db, module.krate(db))];
    parts.extend(
        module
            .path_to_root(db)
            .into_iter()
            .rev()
            .filter_map(|module| module.name(db))
            .map(|name| name.as_str().to_owned()),
    );
    parts.join("::")
}

fn function_path(db: &RootDatabase, function: hir::Function) -> String {
    let owner = match function.as_assoc_item(db).map(|item| item.container(db)) {
        Some(hir::AssocItemContainer::Impl(block)) => {
            Some(format!("{}::", self_type_name(db, block)))
        }
        Some(hir::AssocItemContainer::Trait(item)) => Some(format!("{}::", item.name(db).as_str())),
        None => None,
    };
    format!(
        "{}::{}{}",
        module_path(db, function.module(db)),
        owner.unwrap_or_default(),
        function.name(db).as_str()
    )
}

/// The name an implementation's methods are listed under: a struct, enum
/// or union by name, a primitive such as `u8` by its own name, `dyn Trait`
/// by the trait's name, and any other type as rust-analyzer displays it,
/// such as `[T]` or a generic parameter `T`.
fn self_type_name(db: &RootDatabase, block: hir::Impl) -> String {
    let ty = block.self_ty(db).strip_references();
    if let Some(adt) = ty.as_adt() {
        return adt.name(db).as_str().to_owned();
    }
    if let Some(builtin) = ty.as_builtin() {
        return builtin.name().as_str().to_owned();
    }
    if let Some(object) = ty.as_dyn_trait() {
        return object.name(db).as_str().to_owned();
    }
    use hir::HirDisplay;
    let target = block.module(db).krate(db).to_display_target(db);
    let shown = ty.display(db, target).to_string();
    if !shown.contains("{unknown}") {
        return shown;
    }
    // A type the analysis cannot resolve, such as one a derive would
    // generate, is named as the implementation writes it.
    block
        .source(db)
        .and_then(|source| source.value.self_ty())
        .map_or(shown, |written| words(&written.syntax().text().to_string()))
}

/// Names the type when a package outside the workspace owns it. The standard
/// library is vocabulary every crate shares, so it is not foreign.
/// The crate belongs to another package, not to the workspace or the
/// standard library.
fn foreign_crate(db: &RootDatabase, members: &HashSet<hir::Crate>, krate: hir::Crate) -> bool {
    let shared = matches!(
        krate.origin(db),
        CrateOrigin::Lang(_) | CrateOrigin::Rustc { .. }
    );
    !shared && !members.contains(&krate)
}

/// The types and traits of other packages that one part of a type names:
/// a struct, enum or union, the trait of a `dyn Trait`, or each trait of an
/// `impl Trait`.
fn foreign_type(
    db: &RootDatabase,
    members: &HashSet<hir::Crate>,
    ty: &hir::Type<'_>,
) -> Vec<Foreign> {
    let mut named = Vec::new();
    if let Some(adt) = ty.as_adt() {
        named.push((adt.module(db), adt.name(db), hir::ModuleDef::Adt(adt)));
    }
    if let Some(object) = ty.as_dyn_trait() {
        named.push((object.module(db), object.name(db), object.into()));
    }
    for bound in ty.as_impl_traits(db).into_iter().flatten() {
        named.push((bound.module(db), bound.name(db), bound.into()));
    }
    named
        .into_iter()
        .filter(|(module, _, _)| foreign_crate(db, members, module.krate(db)))
        .map(|(module, name, item)| Foreign {
            path: format!("{}::{}", module_path(db, module), name.as_str()),
            kind: ItemKind::Type,
            item,
        })
        .collect()
}

/// An item of another package that a public signature or re-export names.
struct Foreign {
    path: String,
    kind: ItemKind,
    item: hir::ModuleDef,
}

fn item_kind(item: hir::ModuleDef) -> ItemKind {
    match item {
        hir::ModuleDef::Module(_) => ItemKind::Module,
        hir::ModuleDef::Function(_) => ItemKind::Function,
        hir::ModuleDef::Macro(_) => ItemKind::Macro,
        hir::ModuleDef::Adt(_)
        | hir::ModuleDef::Trait(_)
        | hir::ModuleDef::TypeAlias(_)
        | hir::ModuleDef::BuiltinType(_) => ItemKind::Type,
        hir::ModuleDef::EnumVariant(_) | hir::ModuleDef::Const(_) | hir::ModuleDef::Static(_) => {
            ItemKind::Item
        }
    }
}

/// What the member crates let other crates name. A method is part of the
/// surface through its type or trait; see `Function::public`.
#[derive(Default)]
struct Surface {
    modules: HashSet<hir::Module>,
    functions: HashSet<hir::Function>,
    adts: HashSet<hir::Adt>,
    traits: HashSet<hir::Trait>,
}

impl Surface {
    fn add(&mut self, db: &RootDatabase, item: hir::ModuleDef) {
        match item {
            hir::ModuleDef::Module(module) => {
                self.modules.insert(module);
            }
            hir::ModuleDef::Function(function) => {
                self.functions.insert(function);
            }
            hir::ModuleDef::Adt(adt) => {
                self.adts.insert(adt);
            }
            // `pub type Alias = inner::Hidden;` lets callers name the
            // methods of `Hidden` through the alias.
            hir::ModuleDef::TypeAlias(alias) => {
                if let Some(adt) = alias.ty(db).as_adt() {
                    self.adts.insert(adt);
                }
            }
            hir::ModuleDef::Trait(item) => {
                self.traits.insert(item);
            }
            _ => {}
        }
    }

    /// Adds the workspace types another crate receives without naming them:
    /// a type in a parameter or the result of an exported function, in a
    /// public field of an exported struct or a field of an exported enum,
    /// or bound to an associated type of an exported trait implementation.
    /// `StreamExt::throttle` returning `Throttle<Self>` from a private module
    /// makes `Throttle`'s `pub` methods callable. Repeats until nothing new
    /// is added.
    fn widen(&mut self, db: &RootDatabase, modules: &[hir::Module], members: &HashSet<hir::Crate>) {
        loop {
            let before = self.adts.len() + self.traits.len();
            let mut received = Vec::new();
            for module in modules {
                for declaration in module.declarations(db) {
                    match declaration {
                        hir::ModuleDef::Function(function) if self.exports(db, function) => {
                            received.extend(signature(db, function));
                        }
                        hir::ModuleDef::Trait(item) if self.traits.contains(&item) => {
                            for function in item.items(db).into_iter().filter_map(as_function) {
                                received.extend(signature(db, function));
                            }
                        }
                        hir::ModuleDef::Adt(adt) if self.adts.contains(&adt) => {
                            received.extend(fields(db, adt));
                        }
                        _ => {}
                    }
                }
                for block in module.impl_defs(db) {
                    for item in block.items(db) {
                        match item {
                            hir::AssocItem::Function(function) if self.exports(db, function) => {
                                received.extend(signature(db, function));
                            }
                            hir::AssocItem::TypeAlias(alias) if self.implements(db, block) => {
                                received.push(alias.ty(db));
                            }
                            _ => {}
                        }
                    }
                }
            }
            for ty in received {
                ty.walk(db, |part| {
                    if let Some(adt) = part.as_adt()
                        && members.contains(&adt.module(db).krate(db))
                    {
                        self.adts.insert(adt);
                    }
                    let traits = part.as_dyn_trait().into_iter();
                    for item in traits.chain(part.as_impl_traits(db).into_iter().flatten()) {
                        if members.contains(&item.module(db).krate(db)) {
                            self.traits.insert(item);
                        }
                    }
                });
            }
            if self.adts.len() + self.traits.len() == before {
                return;
            }
        }
    }

    /// Whether an implementation is part of the surface: a trait
    /// implementation for an exported type, or of an exported or outside trait.
    fn implements(&self, db: &RootDatabase, block: hir::Impl) -> bool {
        let Some(implemented) = block.trait_(db) else {
            return false;
        };
        let exported_type = block
            .self_ty(db)
            .strip_references()
            .as_adt()
            .is_some_and(|adt| self.adts.contains(&adt));
        exported_type || self.traits.contains(&implemented)
    }

    /// Whether another crate can call `function` through the surface.
    fn exports(&self, db: &RootDatabase, function: hir::Function) -> bool {
        match function.as_assoc_item(db).map(|item| item.container(db)) {
            None => self.functions.contains(&function),
            Some(hir::AssocItemContainer::Trait(item)) => self.traits.contains(&item),
            Some(hir::AssocItemContainer::Impl(block)) => {
                let exported_type = block
                    .self_ty(db)
                    .strip_references()
                    .as_adt()
                    .is_some_and(|adt| self.adts.contains(&adt));
                match block.trait_(db) {
                    None => exported_type && function.visibility(db) == hir::Visibility::Public,
                    Some(implemented) => exported_type || self.traits.contains(&implemented),
                }
            }
        }
    }
}

/// The types of a function's parameters, `self` included, and its result.
fn signature(db: &RootDatabase, function: hir::Function) -> Vec<hir::Type<'_>> {
    let mut types: Vec<_> = function
        .assoc_fn_params(db)
        .iter()
        .map(|parameter| parameter.ty().clone())
        .collect();
    types.push(function.ret_type(db));
    types
}

/// The types of the fields a caller can reach: the public fields of a
/// struct or union, and every field of an enum.
fn fields(db: &RootDatabase, adt: hir::Adt) -> Vec<hir::Type<'_>> {
    let public = |field: &hir::Field| field.visibility(db) == hir::Visibility::Public;
    match adt {
        hir::Adt::Struct(item) => item
            .fields(db)
            .into_iter()
            .filter(public)
            .map(|field| field.ty(db))
            .collect(),
        hir::Adt::Union(item) => item
            .fields(db)
            .into_iter()
            .filter(public)
            .map(|field| field.ty(db))
            .collect(),
        hir::Adt::Enum(item) => item
            .variants(db)
            .into_iter()
            .flat_map(|variant| variant.fields(db))
            .map(|field| field.ty(db))
            .collect(),
    }
}

/// Every item another crate can name in `krate`, each with a path that
/// names it: a breadth-first search from the crate root through the crate's
/// public modules and its public re-exports, globs and renames included. A
/// `pub(crate)` or `pub(super)` re-export is visible only inside the crate,
/// so it is not followed. An item reached through several modules is listed
/// once for each.
fn exported_items(db: &RootDatabase, krate: hir::Crate) -> Vec<(String, hir::ModuleDef)> {
    // Visibility is asked from a module of some other crate.
    let Some(outsider) = hir::Crate::all(db)
        .into_iter()
        .find(|other| *other != krate)
        .map(|other| other.root_module(db))
    else {
        return Vec::new();
    };
    let root = krate.root_module(db);
    let name = crate_name(db, krate);
    let mut items = vec![(name.clone(), hir::ModuleDef::Module(root))];
    let mut seen = HashSet::from([root]);
    let mut queue = VecDeque::from([(root, name)]);
    while let Some((module, path)) = queue.pop_front() {
        let mut entries: Vec<_> = module
            .scope(db, Some(outsider))
            .into_iter()
            .filter_map(|(name, item)| match item {
                hir::ScopeDef::ModuleDef(item) => {
                    Some((format!("{path}::{}", name.as_str()), item))
                }
                _ => None,
            })
            .collect();
        entries.sort_by(|a, b| a.0.cmp(&b.0));
        for (path, item) in entries {
            if let hir::ModuleDef::Module(inner) = item
                && inner.krate(db) == krate
                && seen.insert(inner)
            {
                queue.push_back((inner, path.clone()));
            }
            items.push((path, item));
        }
    }
    items
}
