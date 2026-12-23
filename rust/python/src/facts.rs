//! The facts of one Python source, behind one facade. Astral's `ruff_python_*`
//! crates have no stable semver API, so this is the only module that names a
//! `ruff_python_ast`, `ruff_python_parser`, or `ruff_text_size` type. Every
//! record it returns is plain data: the rules never see an AST.

use ruff_python_ast::visitor::{self, Visitor};
use ruff_python_ast::{
    Decorator, ExceptHandler, Expr, ExprAttribute, ExprCall, Mod, PythonVersion, Stmt,
    StmtAnnAssign, StmtAssign, StmtClassDef, StmtExpr, StmtFunctionDef, StmtIf, StmtImport,
    StmtImportFrom, StmtTry, StmtWith,
};
use ruff_python_parser::{Mode, ParseOptions};
use ruff_text_size::{Ranged, TextSize};
use std::collections::{BTreeMap, BTreeSet};

/// How a Python module imports another one.
#[derive(Copy, Clone, Debug, PartialEq, Eq)]
pub enum ImportKind {
    /// Top-level runtime `import` or `from ... import`: executed at module load.
    Static,
    /// Guarded under `if TYPE_CHECKING:`: skipped at runtime.
    TypeOnly,
    /// Inside a function body or PEP 810 `lazy import`: deferred past module load.
    Deferred,
}

/// Which symbols an `import` or `from ... import` statement binds.
#[derive(Clone, Debug, Default, PartialEq, Eq)]
pub struct ImportedBindings {
    /// `from pkg import *`.
    pub wildcard: bool,
    /// Explicitly named symbols (`open` in `from storage import open as connect`).
    pub named: Vec<String>,
}

impl ImportedBindings {
    pub fn accesses(&self, target: &str) -> bool {
        self.wildcard || self.named.iter().any(|name| name == target)
    }
}

/// One `import` or `from ... import` declaration in a Python module.
#[derive(Clone, Debug, PartialEq, Eq)]
pub struct Import {
    /// Leading dot count (`0` for absolute, `1` for `.`, `2` for `..`, etc.).
    pub level: u32,
    /// Dotted module path following leading dots, if any.
    pub module: Option<String>,
    /// Display specifier as written (`"pkg.mod"`, `".mod"`, `"."`).
    pub specifier: String,
    pub line: u32,
    pub kind: ImportKind,
    pub bindings: ImportedBindings,
}

/// Attribute access on an imported module alias (`import storage as s; s.open`).
#[derive(Clone, Debug, PartialEq, Eq)]
pub struct QualifiedUsage {
    pub module: String,
    pub name: String,
    pub line: u32,
}

/// One function or method and its effective parameter count.
#[derive(Clone, Debug, PartialEq, Eq)]
pub struct Parameters {
    pub name: String,
    pub line: u32,
    pub count: usize,
}

/// An `except` or `except*` handler with no real handling statement.
#[derive(Clone, Debug, PartialEq, Eq)]
pub struct EmptyCatch {
    pub line: u32,
    pub commented: bool,
}

/// A read of `os.environ`, `os.environb`, or `os.getenv`.
#[derive(Clone, Debug, PartialEq, Eq)]
pub struct EnvRead {
    pub line: u32,
    pub symbol: String,
}

/// A direct wall-clock call (`datetime.now()`, `time.time()`, etc.).
#[derive(Clone, Debug, PartialEq, Eq)]
pub struct ClockRead {
    pub line: u32,
    pub call: String,
}

/// A spawned background task whose handle is discarded.
#[derive(Clone, Debug, PartialEq, Eq)]
pub struct UnownedTask {
    pub line: u32,
    pub call: String,
}

/// An unvalidated HTTP/RPC boundary JSON decode or cast.
#[derive(Clone, Debug, PartialEq, Eq)]
pub struct UnvalidatedPayload {
    pub line: u32,
    pub detail: String,
}

/// All structural facts extracted from one `.py` source file.
#[derive(Clone, Debug, Default, PartialEq, Eq)]
pub struct FileFacts {
    pub lines: usize,
    pub imports: Vec<Import>,
    pub qualified_usages: Vec<QualifiedUsage>,
    pub parameters: Vec<Parameters>,
    pub empty_catches: Vec<EmptyCatch>,
    pub env_reads: Vec<EnvRead>,
    pub clock_reads: Vec<ClockRead>,
    pub unowned_tasks: Vec<UnownedTask>,
    pub unvalidated_payloads: Vec<UnvalidatedPayload>,
}

/// Parses `source` targeting modern Python 3.15 syntax (covering PEP 695 type
/// parameters and `type` statements, PEP 701 f-strings, PEP 750 t-strings,
/// PEP 810 `lazy import`, `match`/`case`, and `except*`) and extracts plain facts.
pub fn read(source: &str, file: &str) -> Result<FileFacts, String> {
    let options = ParseOptions::from(Mode::Module).with_target_version(PythonVersion::PY315);
    let parsed =
        ruff_python_parser::parse(source, options).map_err(|error| format!("{file}: {error}"))?;
    if let Some(error) = parsed.errors().first() {
        return Err(format!("{file}: {error}"));
    }
    if let Some(error) = parsed.unsupported_syntax_errors().first() {
        return Err(format!("{file}: {error}"));
    }
    let Mod::Module(module) = parsed.syntax() else {
        return Err(format!("{file}: expected a Python module"));
    };
    let mut collector = Collector {
        source,
        starts: line_starts(source),
        in_type_checking: false,
        function_depth: 0,
        in_immediate_class: false,
        module_aliases: BTreeMap::new(),
        symbol_imports: BTreeMap::new(),
        task_group_vars: BTreeSet::new(),
        reported_payload_lines: BTreeSet::new(),
        facts: FileFacts {
            lines: physical_lines(source),
            ..FileFacts::default()
        },
    };
    for stmt in &module.body {
        collector.visit_stmt(stmt);
    }
    Ok(collector.facts)
}

pub fn physical_lines(source: &str) -> usize {
    if source.is_empty() {
        return 0;
    }
    source.matches('\n').count() + usize::from(!source.ends_with('\n'))
}

fn line_starts(source: &str) -> Vec<u32> {
    std::iter::once(0)
        .chain(
            source
                .bytes()
                .enumerate()
                .filter(|(_, byte)| *byte == b'\n')
                .map(|(index, _)| u32::try_from(index + 1).unwrap_or(u32::MAX)),
        )
        .collect()
}

struct Collector<'s> {
    source: &'s str,
    starts: Vec<u32>,
    in_type_checking: bool,
    function_depth: usize,
    in_immediate_class: bool,
    /// Local alias -> canonical module name (`import os as o` -> `"o" -> "os"`).
    module_aliases: BTreeMap<String, String>,
    /// Local symbol -> `(module, original_name)` (`from os import getenv as ge` -> `"ge" -> ("os", "getenv")`).
    symbol_imports: BTreeMap<String, (String, String)>,
    /// Local variables currently bound to `asyncio.TaskGroup()`.
    task_group_vars: BTreeSet<String>,
    reported_payload_lines: BTreeSet<u32>,
    facts: FileFacts,
}

impl Collector<'_> {
    fn line(&self, offset: TextSize) -> u32 {
        let raw = offset.to_u32();
        let index = self.starts.partition_point(|start| *start <= raw);
        u32::try_from(index).unwrap_or(u32::MAX)
    }

    fn current_import_kind(&self, is_lazy: bool) -> ImportKind {
        if self.in_type_checking {
            ImportKind::TypeOnly
        } else if is_lazy || self.function_depth > 0 {
            ImportKind::Deferred
        } else {
            ImportKind::Static
        }
    }

    fn is_type_checking_guard(&self, test: &Expr) -> bool {
        match test {
            Expr::Name(name) => name.id.as_str() == "TYPE_CHECKING",
            Expr::Attribute(attr) if attr.attr.as_str() == "TYPE_CHECKING" => {
                matches!(&*attr.value, Expr::Name(base) if {
                    let id = base.id.as_str();
                    id == "typing"
                        || id == "typing_extensions"
                        || self.module_aliases.get(id).is_some_and(|m| m == "typing" || m == "typing_extensions")
                })
            }
            _ => false,
        }
    }

    fn is_overload_decorator(&self, dec: &Decorator) -> bool {
        match &dec.expression {
            Expr::Name(name) => {
                name.id.as_str() == "overload"
                    || self
                        .symbol_imports
                        .get(name.id.as_str())
                        .is_some_and(|(_, orig)| orig == "overload")
            }
            Expr::Attribute(attr) => attr.attr.as_str() == "overload",
            _ => false,
        }
    }

    fn is_staticmethod_decorator(&self, dec: &Decorator) -> bool {
        matches!(&dec.expression, Expr::Name(name) if name.id.as_str() == "staticmethod")
    }

    fn is_route_decorator(&self, dec: &Decorator) -> bool {
        let target = match &dec.expression {
            Expr::Call(call) => &*call.func,
            other => other,
        };
        if let Expr::Attribute(attr) = target {
            matches!(
                attr.attr.as_str(),
                "get" | "post" | "put" | "patch" | "delete" | "api_route" | "route" | "websocket"
            )
        } else {
            false
        }
    }

    fn record_import(&mut self, stmt: &StmtImport) {
        let kind = self.current_import_kind(stmt.is_lazy);
        let line = self.line(stmt.range.start());
        for alias in &stmt.names {
            let module = alias.name.id.as_str().to_owned();
            if let Some(asname) = &alias.asname {
                self.module_aliases
                    .insert(asname.id.as_str().to_owned(), module.clone());
            } else {
                let top = module.split('.').next().unwrap_or(&module).to_owned();
                self.module_aliases.insert(top, module.clone());
            }
            self.facts.imports.push(Import {
                level: 0,
                module: Some(module.clone()),
                specifier: module,
                line,
                kind,
                bindings: ImportedBindings::default(),
            });
        }
    }

    fn record_import_from(&mut self, stmt: &StmtImportFrom) {
        if stmt.is_future_import(PythonVersion::PY315) {
            return;
        }
        let kind = self.current_import_kind(stmt.is_lazy);
        let line = self.line(stmt.range.start());
        let module = stmt.module.as_ref().map(|m| m.id.as_str().to_owned());
        let dots = ".".repeat(stmt.level as usize);
        let specifier = match &module {
            Some(m) if stmt.level > 0 => format!("{dots}{m}"),
            Some(m) => m.clone(),
            None => dots,
        };
        let mut bindings = ImportedBindings::default();
        for alias in &stmt.names {
            let orig = alias.name.id.as_str();
            if orig == "*" {
                bindings.wildcard = true;
            } else {
                bindings.named.push(orig.to_owned());
                if stmt.level == 0
                    && let Some(mod_name) = &module
                {
                    let local = alias
                        .asname
                        .as_ref()
                        .map_or(orig, |a| a.id.as_str())
                        .to_owned();
                    self.symbol_imports
                        .insert(local, (mod_name.clone(), orig.to_owned()));
                }
            }
        }
        self.facts.imports.push(Import {
            level: stmt.level,
            module,
            specifier,
            line,
            kind,
            bindings,
        });
    }

    fn record_try(&mut self, stmt: &StmtTry) {
        for handler in &stmt.handlers {
            let ExceptHandler::ExceptHandler(h) = handler;
            let is_silent = !h.body.is_empty()
                && h.body.iter().all(|s| match s {
                    Stmt::Pass(_) => true,
                    Stmt::Expr(expr_stmt) => matches!(
                        &*expr_stmt.value,
                        Expr::EllipsisLiteral(_) | Expr::StringLiteral(_)
                    ),
                    _ => false,
                });
            if is_silent {
                let start = h.range.start().to_usize();
                let end = h.range.end().to_usize().min(self.source.len());
                let slice = &self.source[start..end];
                let commented = slice_has_comment(slice);
                self.facts.empty_catches.push(EmptyCatch {
                    line: self.line(h.range.start()),
                    commented,
                });
            }
        }
    }

    fn check_discarded_task_expr(&mut self, expr: &Expr) {
        // `await asyncio.create_task(...)` awaits the handle immediately and is owned.
        let Expr::Call(call) = expr else {
            return;
        };
        if let Some(label) = self.spawned_task_call(call) {
            self.facts.unowned_tasks.push(UnownedTask {
                line: self.line(call.range().start()),
                call: label,
            });
        }
    }

    fn spawned_task_call(&self, call: &ExprCall) -> Option<String> {
        match &*call.func {
            Expr::Name(name) => {
                let id = name.id.as_str();
                if let Some((module, orig)) = self.symbol_imports.get(id)
                    && module == "asyncio"
                    && matches!(orig.as_str(), "create_task" | "ensure_future")
                {
                    return Some(format!("asyncio.{orig}"));
                }
                None
            }
            Expr::Attribute(attr) => {
                let method = attr.attr.as_str();
                if !matches!(method, "create_task" | "ensure_future") {
                    return None;
                }
                if let Expr::Name(base) = &*attr.value {
                    let id = base.id.as_str();
                    if self.task_group_vars.contains(id) {
                        return None;
                    }
                    if id == "asyncio"
                        || self.module_aliases.get(id).is_some_and(|m| m == "asyncio")
                    {
                        return Some(format!("asyncio.{method}"));
                    }
                    if method == "create_task" {
                        return Some(format!("{id}.create_task"));
                    }
                }
                if method == "create_task" {
                    return Some("create_task".to_owned());
                }
                None
            }
            _ => None,
        }
    }

    fn is_task_group_context(&self, expr: &Expr) -> bool {
        let Expr::Call(call) = expr else {
            return false;
        };
        match &*call.func {
            Expr::Name(name) => name.id.as_str() == "TaskGroup",
            Expr::Attribute(attr) => attr.attr.as_str() == "TaskGroup",
            _ => false,
        }
    }

    fn is_raw_json_call(expr: &Expr) -> bool {
        match expr {
            Expr::Await(awaited) => Self::is_raw_json_call(&awaited.value),
            Expr::Call(call) => {
                call.arguments.args.is_empty()
                    && call.arguments.keywords.is_empty()
                    && matches!(&*call.func, Expr::Attribute(attr) if attr.attr.as_str() == "json")
            }
            _ => false,
        }
    }

    fn is_untyped_escape_annotation(expr: &Expr) -> bool {
        match expr {
            Expr::Name(name) => matches!(name.id.as_str(), "Any" | "object"),
            Expr::Attribute(attr) => attr.attr.as_str() == "Any",
            _ => false,
        }
    }

    fn is_cast_call(&self, call: &ExprCall) -> bool {
        match &*call.func {
            Expr::Name(name) => {
                let id = name.id.as_str();
                id == "cast"
                    && self.symbol_imports.get(id).is_some_and(|(m, orig)| {
                        (m == "typing" || m == "typing_extensions") && orig == "cast"
                    })
            }
            Expr::Attribute(attr) if attr.attr.as_str() == "cast" => {
                matches!(&*attr.value, Expr::Name(base) if {
                    let id = base.id.as_str();
                    id == "typing"
                        || id == "typing_extensions"
                        || self.module_aliases.get(id).is_some_and(|m| m == "typing" || m == "typing_extensions")
                })
            }
            _ => false,
        }
    }

    fn check_route_handler_body(&mut self, func: &StmtFunctionDef) {
        if !func
            .decorator_list
            .iter()
            .any(|dec| self.is_route_decorator(dec))
        {
            return;
        }
        let start = func.range.start().to_usize();
        let end = func.range.end().to_usize().min(self.source.len());
        let body_text = &self.source[start..end];
        let has_validator = [
            "model_validate",
            "validate_python",
            "validate_json",
            "TypeAdapter",
            "parse_obj",
            "from_dict",
        ]
        .iter()
        .any(|marker| body_text.contains(marker));
        if has_validator {
            return;
        }
        let mut finder = RawRequestJsonFinder { lines: Vec::new() };
        for stmt in &func.body {
            finder.visit_stmt(stmt);
        }
        for offset in finder.lines {
            let line = self.line(offset);
            if self.reported_payload_lines.insert(line) {
                self.facts.unvalidated_payloads.push(UnvalidatedPayload {
                    line,
                    detail: "route handler reads raw request.json() without schema validation; declare a typed model body or validate with TypeAdapter / model_validate".to_owned(),
                });
            }
        }
    }
}

struct RawRequestJsonFinder {
    lines: Vec<TextSize>,
}

impl<'a> Visitor<'a> for RawRequestJsonFinder {
    fn visit_expr(&mut self, expr: &'a Expr) {
        if let Expr::Call(call) = expr
            && call.arguments.args.is_empty()
            && let Expr::Attribute(attr) = &*call.func
            && attr.attr.as_str() == "json"
            && let Expr::Name(base) = &*attr.value
            && matches!(base.id.as_str(), "request" | "req")
        {
            self.lines.push(call.range().start());
            return;
        }
        visitor::walk_expr(self, expr);
    }
}

impl<'a> Visitor<'a> for Collector<'_> {
    fn visit_stmt(&mut self, stmt: &'a Stmt) {
        match stmt {
            Stmt::Import(import_stmt) => {
                self.record_import(import_stmt);
            }
            Stmt::ImportFrom(import_from) => {
                self.record_import_from(import_from);
            }
            Stmt::If(StmtIf {
                test,
                body,
                elif_else_clauses,
                ..
            }) => {
                self.visit_expr(test);
                if self.is_type_checking_guard(test) {
                    let prev = self.in_type_checking;
                    self.in_type_checking = true;
                    for child in body {
                        self.visit_stmt(child);
                    }
                    self.in_type_checking = prev;
                } else {
                    for child in body {
                        self.visit_stmt(child);
                    }
                }
                for clause in elif_else_clauses {
                    if let Some(clause_test) = &clause.test {
                        self.visit_expr(clause_test);
                    }
                    for child in &clause.body {
                        self.visit_stmt(child);
                    }
                }
            }
            Stmt::ClassDef(StmtClassDef {
                decorator_list,
                type_params,
                arguments,
                body,
                ..
            }) => {
                for dec in decorator_list {
                    self.visit_decorator(dec);
                }
                if let Some(tp) = type_params {
                    self.visit_type_params(tp);
                }
                if let Some(args) = arguments {
                    self.visit_arguments(args);
                }
                let prev_class = self.in_immediate_class;
                self.in_immediate_class = true;
                for child in body {
                    self.visit_stmt(child);
                }
                self.in_immediate_class = prev_class;
            }
            Stmt::FunctionDef(func) => {
                for dec in &func.decorator_list {
                    self.visit_decorator(dec);
                }
                if let Some(tp) = &func.type_params {
                    self.visit_type_params(tp);
                }
                self.visit_parameters(&func.parameters);
                if let Some(returns) = &func.returns {
                    self.visit_annotation(returns);
                }

                let is_overload = func
                    .decorator_list
                    .iter()
                    .any(|dec| self.is_overload_decorator(dec));
                if !is_overload {
                    let mut count = func.parameters.posonlyargs.len()
                        + func.parameters.args.len()
                        + usize::from(func.parameters.vararg.is_some())
                        + func.parameters.kwonlyargs.len()
                        + usize::from(func.parameters.kwarg.is_some());
                    let is_static = func
                        .decorator_list
                        .iter()
                        .any(|dec| self.is_staticmethod_decorator(dec));
                    let has_positional =
                        !func.parameters.posonlyargs.is_empty() || !func.parameters.args.is_empty();
                    if self.in_immediate_class && !is_static && has_positional {
                        count = count.saturating_sub(1);
                    }
                    self.facts.parameters.push(Parameters {
                        name: func.name.id.as_str().to_owned(),
                        line: self.line(func.range.start()),
                        count,
                    });
                    self.check_route_handler_body(func);
                }

                let prev_class = self.in_immediate_class;
                self.in_immediate_class = false;
                self.function_depth += 1;
                for child in &func.body {
                    self.visit_stmt(child);
                }
                self.function_depth -= 1;
                self.in_immediate_class = prev_class;
            }
            Stmt::With(StmtWith { items, body, .. }) => {
                let mut added_tg = Vec::new();
                for item in items {
                    self.visit_expr(&item.context_expr);
                    if let Some(vars) = &item.optional_vars {
                        self.visit_expr(vars);
                        if self.is_task_group_context(&item.context_expr)
                            && let Expr::Name(var_name) = &**vars
                        {
                            let id = var_name.id.as_str().to_owned();
                            if self.task_group_vars.insert(id.clone()) {
                                added_tg.push(id);
                            }
                        }
                    }
                }
                for child in body {
                    self.visit_stmt(child);
                }
                for id in added_tg {
                    self.task_group_vars.remove(&id);
                }
            }
            Stmt::Try(try_stmt) => {
                self.record_try(try_stmt);
                visitor::walk_stmt(self, stmt);
            }
            Stmt::Expr(StmtExpr { value, .. }) => {
                self.check_discarded_task_expr(value);
                self.visit_expr(value);
            }
            Stmt::Assign(StmtAssign { targets, value, .. }) => {
                if targets
                    .iter()
                    .all(|t| matches!(t, Expr::Name(n) if n.id.as_str() == "_"))
                {
                    self.check_discarded_task_expr(value);
                }
                visitor::walk_stmt(self, stmt);
            }
            Stmt::AnnAssign(StmtAnnAssign {
                annotation, value, ..
            }) => {
                if let Some(val) = value
                    && Self::is_raw_json_call(val)
                    && !Self::is_untyped_escape_annotation(annotation)
                {
                    let line = self.line(val.range().start());
                    if self.reported_payload_lines.insert(line) {
                        self.facts.unvalidated_payloads.push(UnvalidatedPayload {
                            line,
                            detail: "response .json() is assigned to a static type annotation without runtime validation; validate with TypeAdapter or model_validate".to_owned(),
                        });
                    }
                }
                visitor::walk_stmt(self, stmt);
            }
            _ => visitor::walk_stmt(self, stmt),
        }
    }

    fn visit_expr(&mut self, expr: &'a Expr) {
        match expr {
            Expr::Attribute(ExprAttribute {
                value, attr, range, ..
            }) => {
                if let Expr::Name(base) = &**value {
                    let base_id = base.id.as_str();
                    let attr_name = attr.as_str();
                    if let Some(canonical_mod) = self.module_aliases.get(base_id) {
                        self.facts.qualified_usages.push(QualifiedUsage {
                            module: canonical_mod.clone(),
                            name: attr_name.to_owned(),
                            line: self.line(range.start()),
                        });
                        if canonical_mod == "os" && matches!(attr_name, "environ" | "environb") {
                            self.facts.env_reads.push(EnvRead {
                                line: self.line(range.start()),
                                symbol: format!("os.{attr_name}"),
                            });
                            return;
                        }
                    }
                }
                visitor::walk_expr(self, expr);
            }
            Expr::Name(name) => {
                let id = name.id.as_str();
                if let Some((module, orig)) = self.symbol_imports.get(id)
                    && module == "os"
                    && matches!(orig.as_str(), "environ" | "environb")
                {
                    self.facts.env_reads.push(EnvRead {
                        line: self.line(name.range.start()),
                        symbol: format!("os.{orig}"),
                    });
                }
            }
            Expr::Call(call) => {
                self.inspect_call(call);
                visitor::walk_expr(self, expr);
            }
            _ => visitor::walk_expr(self, expr),
        }
    }
}

impl Collector<'_> {
    fn inspect_call(&mut self, call: &ExprCall) {
        let line = self.line(call.range().start());

        // `typing.cast(TargetType, resp.json())`
        if self.is_cast_call(call)
            && let Some(second_arg) = call.arguments.args.get(1)
            && Self::is_raw_json_call(second_arg)
            && self.reported_payload_lines.insert(line)
        {
            self.facts.unvalidated_payloads.push(UnvalidatedPayload {
                line,
                detail: "response .json() is cast with typing.cast without runtime schema validation; validate with TypeAdapter or model_validate".to_owned(),
            });
        }

        match &*call.func {
            Expr::Name(name) => {
                let id = name.id.as_str();
                if let Some((module, orig)) = self.symbol_imports.get(id) {
                    if module == "os" && orig == "getenv" {
                        self.facts.env_reads.push(EnvRead {
                            line,
                            symbol: "os.getenv".to_owned(),
                        });
                    } else if module == "time" && matches!(orig.as_str(), "time" | "time_ns") {
                        self.facts.clock_reads.push(ClockRead {
                            line,
                            call: format!("time.{orig}()"),
                        });
                    }
                }
            }
            Expr::Attribute(attr) => {
                let method = attr.attr.as_str();
                match &*attr.value {
                    Expr::Name(base) => {
                        let base_id = base.id.as_str();
                        let canonical_mod = self.module_aliases.get(base_id).map(String::as_str);
                        let imported_sym = self.symbol_imports.get(base_id);

                        if (base_id == "os" || canonical_mod == Some("os")) && method == "getenv" {
                            self.facts.env_reads.push(EnvRead {
                                line,
                                symbol: "os.getenv".to_owned(),
                            });
                        } else if (base_id == "time" || canonical_mod == Some("time"))
                            && matches!(method, "time" | "time_ns")
                        {
                            self.facts.clock_reads.push(ClockRead {
                                line,
                                call: format!("time.{method}()"),
                            });
                        } else if matches!(method, "now" | "utcnow")
                            && (base_id == "datetime"
                                || imported_sym
                                    .is_some_and(|(m, orig)| m == "datetime" && orig == "datetime"))
                        {
                            self.facts.clock_reads.push(ClockRead {
                                line,
                                call: format!("datetime.{method}()"),
                            });
                        } else if method == "today"
                            && (base_id == "date"
                                || imported_sym
                                    .is_some_and(|(m, orig)| m == "datetime" && orig == "date"))
                        {
                            self.facts.clock_reads.push(ClockRead {
                                line,
                                call: "date.today()".to_owned(),
                            });
                        }
                    }
                    Expr::Attribute(inner_attr) => {
                        if let Expr::Name(root_base) = &*inner_attr.value {
                            let root_id = root_base.id.as_str();
                            let is_dt_mod = root_id == "datetime"
                                || self
                                    .module_aliases
                                    .get(root_id)
                                    .is_some_and(|m| m == "datetime");
                            if is_dt_mod
                                && inner_attr.attr.as_str() == "datetime"
                                && matches!(method, "now" | "utcnow")
                            {
                                self.facts.clock_reads.push(ClockRead {
                                    line,
                                    call: format!("datetime.datetime.{method}()"),
                                });
                            } else if is_dt_mod
                                && inner_attr.attr.as_str() == "date"
                                && method == "today"
                            {
                                self.facts.clock_reads.push(ClockRead {
                                    line,
                                    call: "datetime.date.today()".to_owned(),
                                });
                            }
                        }
                    }
                    _ => {}
                }
            }
            _ => {}
        }
    }
}

/// Checks whether an `except` handler slice contains an explanatory `#` comment
/// outside string literals.
fn slice_has_comment(slice: &str) -> bool {
    let bytes = slice.as_bytes();
    let mut i = 0;
    let mut quote: Option<u8> = None;
    while i < bytes.len() {
        let b = bytes[i];
        if let Some(q) = quote {
            if b == b'\\' {
                i += 2;
                continue;
            }
            if b == q {
                quote = None;
            }
        } else if b == b'\'' || b == b'"' {
            quote = Some(b);
        } else if b == b'#' {
            return true;
        }
        i += 1;
    }
    false
}

#[cfg(test)]
mod tests {
    use super::*;

    #[test]
    fn parses_modern_python_312_through_315_constructs() {
        let source = r#"
from typing import TYPE_CHECKING, overload
import asyncio

if TYPE_CHECKING:
    from app.models import User

type Vector[T] = list[T]

@overload
def transform[T](items: Vector[T], a: int, b: int, c: int, d: int, e: int, f: int, g: int, h: int) -> T: ...

def transform[T](items: Vector[T], *extra: T) -> str:
    msg = f"items: {', '.join(str(x) for x in items)}"
    tmpl = t"hello {msg}"
    match items:
        case [first, *_]:
            return str(first)
        case _:
            return str(tmpl)

async def run() -> None:
    try:
        async with asyncio.TaskGroup() as tg:
            tg.create_task(asyncio.sleep(0))
        asyncio.create_task(asyncio.sleep(1))
    except* ValueError:
        pass
"#;
        let facts = read(source, "modern.py").unwrap();
        assert_eq!(facts.imports[1].kind, ImportKind::Static);
        assert_eq!(facts.imports[2].kind, ImportKind::TypeOnly);
        // `@overload` stub is skipped; only the real implementation is counted (2 params).
        assert_eq!(facts.parameters.len(), 2);
        assert_eq!(facts.parameters[0].count, 2);
        // `tg.create_task(...)` inside `asyncio.TaskGroup()` is owned; bare `asyncio.create_task` is flagged.
        assert_eq!(facts.unowned_tasks.len(), 1);
        assert_eq!(facts.unowned_tasks[0].call, "asyncio.create_task");
        // `except* ValueError: pass` is caught as an empty handler.
        assert_eq!(facts.empty_catches.len(), 1);
    }

    #[test]
    fn syntax_errors_fail_cleanly() {
        assert!(read("def broken(:\n    pass\n", "broken.py").is_err());
    }
}
