//! The facts of one JavaScript or TypeScript source, behind one facade. The
//! oxc crates have no stable API, so this is the only module that names an
//! oxc type, the way `rust/src/facts.rs` quarantines rust-analyzer. Every
//! record it returns is plain data: the rules never see an AST.

use oxc_allocator::Allocator;
use oxc_ast::ast::{
    Argument, BindingPattern, CallExpression, CatchClause, ExportAllDeclaration,
    ExportFromDeclaration, Expression, FormalParameterKind, FormalParameters, ImportDeclaration,
    ImportDeclarationSpecifier, ImportExpression, ImportOrExportKind, ObjectPropertyKind,
    PropertyKey, StaticMemberExpression, TSAsExpression, TSType, TSTypeAssertion,
    VariableDeclarator,
};
use oxc_ast_visit::{Visit, walk};
use oxc_parser::Parser;
use oxc_span::SourceType;
use std::collections::BTreeMap;

/// How a module names another one.
#[derive(Copy, Clone, Debug, PartialEq, Eq)]
pub enum ImportKind {
    /// `import`, `export ... from` or `require()` of a value: loaded when the
    /// importing module loads.
    Static,
    /// `import type` or `export type`: erased at compile time.
    TypeOnly,
    /// `import()` with a literal specifier: loaded when the call runs.
    Dynamic,
}

/// Which exported bindings an `import` or `export ... from` clause accesses.
#[derive(Clone, Debug, Default, PartialEq, Eq)]
pub struct ImportedBindings {
    pub default: bool,
    /// `import * as ns` or `export * as ns`: accesses every export including `default`.
    pub namespace: bool,
    /// `export * from 'mod'`: accesses every export except `default`.
    pub export_all: bool,
    /// Explicitly named upstream exports (`open` in `import { open as connect }`).
    pub named: Vec<String>,
}

impl ImportedBindings {
    /// Whether this declaration accesses the upstream export `target`.
    pub fn accesses(&self, target: &str) -> bool {
        if self.namespace {
            return true;
        }
        if self.export_all && target != "default" {
            return true;
        }
        if target == "default" && self.default {
            return true;
        }
        self.named.iter().any(|name| name == target)
    }
}

/// One module specifier a source writes as a literal.
#[derive(Clone, Debug, PartialEq, Eq)]
pub struct Import {
    pub specifier: String,
    pub line: u32,
    pub kind: ImportKind,
    pub bindings: ImportedBindings,
}

/// One function, method or arrow and how many parameters it declares. A
/// destructured parameter counts once; a rest parameter counts once.
#[derive(Clone, Debug, PartialEq, Eq)]
pub struct Parameters {
    pub line: u32,
    pub count: usize,
}

/// A `catch` block with no statement, and whether a comment inside it
/// explains why.
#[derive(Clone, Debug, PartialEq, Eq)]
pub struct EmptyCatch {
    pub line: u32,
    pub commented: bool,
}

/// One static HTTP/RPC boundary call site observed in source.
#[derive(Clone, Debug, PartialEq, Eq)]
pub struct BoundaryCall {
    pub line: u32,
    pub transport: String,
    pub method: String,
    pub path: String,
    pub dynamic: bool,
}

/// What the rules read from one source.
#[derive(Clone, Debug, Default, PartialEq, Eq)]
pub struct FileFacts {
    /// Physical lines, counting a final line without a newline.
    pub lines: usize,
    pub imports: Vec<Import>,
    pub parameters: Vec<Parameters>,
    /// Each `catch` whose block holds no statement.
    pub empty_catches: Vec<EmptyCatch>,
    /// The line of each `process.env` read.
    pub env_reads: Vec<u32>,
    /// The line of each `.json()` response cast with `as T` / `<T>` without runtime validation.
    pub unvalidated_json_casts: Vec<u32>,
    /// Observed HTTP client calls (`fetch`, `apiFetch*`, `axios.*`).
    pub boundary_calls: Vec<BoundaryCall>,
}

/// Parses `source`, whose dialect comes from the extension of `file`, and
/// collects its facts. A source that does not parse cleanly is an error: a
/// partial AST would undercount every rule.
pub fn read(source: &str, file: &str) -> Result<FileFacts, String> {
    let source_type = SourceType::from_path(file).map_err(|error| format!("{file}: {error}"))?;
    let allocator = Allocator::default();
    let parsed = Parser::new(&allocator, source, source_type).parse();
    if let Some(error) = parsed.diagnostics.first() {
        return Err(format!("{file}: {error}"));
    }
    let mut collector = Collector {
        source,
        starts: line_starts(source),
        consts: BTreeMap::new(),
        facts: FileFacts {
            lines: physical_lines(source),
            ..FileFacts::default()
        },
    };
    collector.visit_program(&parsed.program);
    Ok(collector.facts)
}

/// Lines as an editor numbers them: a trailing newline ends the last line
/// rather than starting another.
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

#[derive(Clone)]
struct ResolvedPath {
    path: String,
    dynamic: bool,
}

struct Collector<'s> {
    source: &'s str,
    starts: Vec<u32>,
    consts: BTreeMap<String, ResolvedPath>,
    facts: FileFacts,
}

impl Collector<'_> {
    fn line(&self, offset: u32) -> u32 {
        let index = self.starts.partition_point(|start| *start <= offset);
        u32::try_from(index).unwrap_or(u32::MAX)
    }

    fn import(
        &mut self,
        specifier: &str,
        offset: u32,
        kind: ImportKind,
        bindings: ImportedBindings,
    ) {
        let line = self.line(offset);
        self.facts.imports.push(Import {
            specifier: specifier.to_owned(),
            line,
            kind,
            bindings,
        });
    }

    fn extract_path(&self, expr: &Expression<'_>, depth: usize) -> ResolvedPath {
        if depth > 4 {
            return ResolvedPath {
                path: String::new(),
                dynamic: true,
            };
        }
        match expr {
            Expression::ParenthesizedExpression(paren) => {
                self.extract_path(&paren.expression, depth + 1)
            }
            Expression::StringLiteral(lit) => ResolvedPath {
                path: strip_origin(lit.value.as_str()),
                dynamic: false,
            },
            Expression::TemplateLiteral(tpl) => {
                let mut raw = tpl
                    .quasis
                    .first()
                    .map(|q| q.value.raw.as_str())
                    .unwrap_or_default()
                    .to_owned();
                for i in 0..tpl.expressions.len() {
                    let tail = tpl
                        .quasis
                        .get(i + 1)
                        .map(|q| q.value.raw.as_str())
                        .unwrap_or_default();
                    if i == 0 && raw.is_empty() && tail.starts_with('/') {
                        raw.push_str(tail);
                    } else {
                        raw.push_str("{param}");
                        raw.push_str(tail);
                    }
                }
                ResolvedPath {
                    path: strip_origin(&raw),
                    dynamic: false,
                }
            }
            Expression::Identifier(ident) => self
                .consts
                .get(ident.name.as_str())
                .cloned()
                .unwrap_or(ResolvedPath {
                    path: String::new(),
                    dynamic: true,
                }),
            Expression::CallExpression(call) => {
                for arg in &call.arguments {
                    if let Some(arg_expr) = arg.as_expression() {
                        let candidate = self.extract_path(arg_expr, depth + 1);
                        if !candidate.dynamic && candidate.path.starts_with('/') {
                            return candidate;
                        }
                    }
                }
                ResolvedPath {
                    path: String::new(),
                    dynamic: true,
                }
            }
            _ => ResolvedPath {
                path: String::new(),
                dynamic: true,
            },
        }
    }
}

fn strip_origin(raw: &str) -> String {
    let trimmed = raw.trim();
    let lower = trimmed.to_ascii_lowercase();
    if (lower.starts_with("http://") || lower.starts_with("https://"))
        && let Some(scheme_end) = trimmed.find("://")
    {
        let after_scheme = scheme_end + 3;
        return match trimmed[after_scheme..].find('/') {
            Some(slash) => trimmed[after_scheme + slash..].to_owned(),
            None => "/".to_owned(),
        };
    }
    trimmed.to_owned()
}

fn resolve_transport(callee: &Expression<'_>) -> Option<(String, &'static str)> {
    match callee {
        Expression::Identifier(ident) => match ident.name.as_str() {
            "fetch" | "apiFetch" | "apiFetchJson" | "apiFetchJSON" => {
                Some((ident.name.as_str().to_owned(), "GET"))
            }
            _ => None,
        },
        Expression::StaticMemberExpression(member) => {
            let prop = member.property.name.as_str();
            if prop == "fetch"
                && let Expression::Identifier(obj) = &member.object
                && matches!(obj.name.as_str(), "window" | "globalThis")
            {
                return Some(("fetch".to_owned(), "GET"));
            }
            if let Expression::Identifier(obj) = &member.object
                && obj.name == "axios"
            {
                let default_method = match prop {
                    "get" => "GET",
                    "post" => "POST",
                    "put" => "PUT",
                    "patch" => "PATCH",
                    "delete" => "DELETE",
                    "head" => "HEAD",
                    "options" => "OPTIONS",
                    _ => return None,
                };
                return Some((format!("axios.{prop}"), default_method));
            }
            None
        }
        _ => None,
    }
}

fn extract_method(init: Option<&Expression<'_>>, fallback: &str) -> String {
    let Some(Expression::ObjectExpression(obj)) = init else {
        return fallback.to_owned();
    };
    for prop in &obj.properties {
        let ObjectPropertyKind::ObjectProperty(kv) = prop else {
            continue;
        };
        let key_is_method = match &kv.key {
            PropertyKey::StaticIdentifier(id) => id.name == "method",
            PropertyKey::StringLiteral(s) => s.value == "method",
            _ => false,
        };
        if !key_is_method {
            continue;
        }
        return match &kv.value {
            Expression::StringLiteral(s) => s.value.trim().to_ascii_uppercase(),
            Expression::TemplateLiteral(tpl) if tpl.expressions.is_empty() => tpl
                .quasis
                .first()
                .map(|q| q.value.raw.trim().to_ascii_uppercase())
                .unwrap_or_else(|| "UNKNOWN".to_owned()),
            _ => "UNKNOWN".to_owned(),
        };
    }
    fallback.to_owned()
}

fn is_trivial_type_assertion(ty: &TSType<'_>) -> bool {
    matches!(ty, TSType::TSAnyKeyword(_) | TSType::TSUnknownKeyword(_))
}

fn unwrap_json_call(mut expr: &Expression<'_>) -> bool {
    loop {
        match expr {
            Expression::ParenthesizedExpression(p) => expr = &p.expression,
            Expression::AwaitExpression(a) => expr = &a.argument,
            _ => break,
        }
    }
    let Expression::CallExpression(call) = expr else {
        return false;
    };
    matches!(
        &call.callee,
        Expression::StaticMemberExpression(member) if member.property.name == "json"
    )
}

fn kind_of(kind: ImportOrExportKind) -> ImportKind {
    if kind.is_type() {
        ImportKind::TypeOnly
    } else {
        ImportKind::Static
    }
}

impl<'a> Visit<'a> for Collector<'_> {
    fn visit_variable_declarator(&mut self, it: &VariableDeclarator<'a>) {
        if let BindingPattern::BindingIdentifier(id) = &it.id
            && let Some(init) = &it.init
        {
            let resolved = self.extract_path(init, 0);
            if !resolved.dynamic {
                self.consts.insert(id.name.as_str().to_owned(), resolved);
            }
        }
        walk::walk_variable_declarator(self, it);
    }

    fn visit_import_declaration(&mut self, it: &ImportDeclaration<'a>) {
        let kind = kind_of(it.import_kind);
        let source = it.source.value.as_str();
        let mut bindings = ImportedBindings::default();
        if let Some(specifiers) = &it.specifiers {
            for spec in specifiers {
                match spec {
                    ImportDeclarationSpecifier::ImportSpecifier(named) => {
                        bindings
                            .named
                            .push(named.imported.name().as_str().to_owned());
                        if kind != ImportKind::TypeOnly
                            && matches!(source, "process" | "node:process")
                            && named.import_kind != ImportOrExportKind::Type
                            && named.imported.name() == "env"
                        {
                            let line = self.line(named.span.start);
                            self.facts.env_reads.push(line);
                        }
                    }
                    ImportDeclarationSpecifier::ImportDefaultSpecifier(_) => {
                        bindings.default = true;
                    }
                    ImportDeclarationSpecifier::ImportNamespaceSpecifier(_) => {
                        bindings.namespace = true;
                    }
                }
            }
        }
        self.import(source, it.span.start, kind, bindings);
        walk::walk_import_declaration(self, it);
    }

    fn visit_export_from_declaration(&mut self, it: &ExportFromDeclaration<'a>) {
        let mut bindings = ImportedBindings::default();
        for spec in &it.specifiers {
            bindings.named.push(spec.local.name().as_str().to_owned());
        }
        self.import(
            it.source.value.as_str(),
            it.span.start,
            kind_of(it.export_kind),
            bindings,
        );
        walk::walk_export_from_declaration(self, it);
    }

    fn visit_export_all_declaration(&mut self, it: &ExportAllDeclaration<'a>) {
        let bindings = ImportedBindings {
            namespace: it.exported.is_some(),
            export_all: it.exported.is_none(),
            ..ImportedBindings::default()
        };
        self.import(
            it.source.value.as_str(),
            it.span.start,
            kind_of(it.export_kind),
            bindings,
        );
        walk::walk_export_all_declaration(self, it);
    }

    fn visit_import_expression(&mut self, it: &ImportExpression<'a>) {
        if let Expression::StringLiteral(literal) = &it.source {
            self.import(
                literal.value.as_str(),
                it.span.start,
                ImportKind::Dynamic,
                ImportedBindings::default(),
            );
        }
        walk::walk_import_expression(self, it);
    }

    fn visit_call_expression(&mut self, it: &CallExpression<'a>) {
        if it.callee.is_specific_id("require")
            && it.arguments.len() == 1
            && let Some(Argument::StringLiteral(literal)) = it.arguments.first()
        {
            self.import(
                literal.value.as_str(),
                it.span.start,
                ImportKind::Static,
                ImportedBindings::default(),
            );
        }
        if let Some((transport, default_method)) = resolve_transport(&it.callee)
            && let Some(first_arg) = it.arguments.first().and_then(Argument::as_expression)
        {
            let resolved = self.extract_path(first_arg, 0);
            let second_arg = it.arguments.get(1).and_then(Argument::as_expression);
            let method = extract_method(second_arg, default_method);
            let line = self.line(it.span.start);
            self.facts.boundary_calls.push(BoundaryCall {
                line,
                transport,
                method,
                path: resolved.path,
                dynamic: resolved.dynamic,
            });
        }
        walk::walk_call_expression(self, it);
    }

    fn visit_ts_as_expression(&mut self, it: &TSAsExpression<'a>) {
        if !is_trivial_type_assertion(&it.type_annotation) && unwrap_json_call(&it.expression) {
            let line = self.line(it.span.start);
            self.facts.unvalidated_json_casts.push(line);
        }
        walk::walk_ts_as_expression(self, it);
    }

    fn visit_ts_type_assertion(&mut self, it: &TSTypeAssertion<'a>) {
        if !is_trivial_type_assertion(&it.type_annotation) && unwrap_json_call(&it.expression) {
            let line = self.line(it.span.start);
            self.facts.unvalidated_json_casts.push(line);
        }
        walk::walk_ts_type_assertion(self, it);
    }

    fn visit_formal_parameters(&mut self, it: &FormalParameters<'a>) {
        if it.kind != FormalParameterKind::Signature {
            let line = self.line(it.span.start);
            self.facts.parameters.push(Parameters {
                line,
                count: it.items.len() + usize::from(it.rest.is_some()),
            });
        }
        walk::walk_formal_parameters(self, it);
    }

    fn visit_catch_clause(&mut self, it: &CatchClause<'a>) {
        if it.body.body.is_empty() {
            let line = self.line(it.span.start);
            let inside = self
                .source
                .get(it.body.span.start as usize..it.body.span.end as usize)
                .unwrap_or_default();
            let commented = inside.contains("//") || inside.contains("/*");
            self.facts
                .empty_catches
                .push(EmptyCatch { line, commented });
        }
        walk::walk_catch_clause(self, it);
    }

    fn visit_static_member_expression(&mut self, it: &StaticMemberExpression<'a>) {
        let is_env_read = it.property.name == "env"
            && (it.object.is_specific_id("process")
                || matches!(&it.object, Expression::ImportMeta(_))
                || matches!(&it.object, Expression::StaticMemberExpression(inner)
                    if inner.object.is_specific_id("globalThis") && inner.property.name == "process"));
        if is_env_read {
            let line = self.line(it.span.start);
            self.facts.env_reads.push(line);
        }
        walk::walk_static_member_expression(self, it);
    }
}

#[cfg(test)]
mod tests {
    use super::*;

    fn facts(source: &str, file: &str) -> FileFacts {
        read(source, file).expect("parses")
    }

    #[test]
    fn imports_carry_their_kind_and_line() {
        let found = facts(
            "import a from './a.js';\nimport type { B } from './b';\nexport * from './c';\nexport { d } from './d';\nconst e = require('./e');\nawait import('./f');\nimport(name);\n",
            "x.ts",
        );
        let got: Vec<_> = found
            .imports
            .iter()
            .map(|i| (i.specifier.as_str(), i.line, i.kind))
            .collect();
        assert_eq!(
            got,
            [
                ("./a.js", 1, ImportKind::Static),
                ("./b", 2, ImportKind::TypeOnly),
                ("./c", 3, ImportKind::Static),
                ("./d", 4, ImportKind::Static),
                ("./e", 5, ImportKind::Static),
                ("./f", 6, ImportKind::Dynamic),
            ]
        );
    }

    #[test]
    fn parameters_count_items_and_rest_but_not_signatures() {
        let found = facts(
            "function f(a, { b, c }, ...rest) {}\nconst g = (x) => x;\nclass K { m(a, b) {} }\ntype T = (a: number, b: number, c: number) => void;\n",
            "x.ts",
        );
        let got: Vec<_> = found.parameters.iter().map(|p| (p.line, p.count)).collect();
        assert_eq!(got, [(1, 3), (2, 1), (3, 2)]);
    }

    #[test]
    fn empty_catches_and_env_reads_are_found() {
        let found = facts(
            "import { env } from 'node:process';\ntry { a() } catch {}\ntry { a() } catch (e) { /* only a comment */ }\ntry { a() } catch (e) { log(e) }\nconst { PORT } = process.env;\nconst h = process.env.HOST ?? process.env['H'];\nconst v = import.meta.env.VITE_API ?? globalThis.process.env.API;\n",
            "x.js",
        );
        let got: Vec<_> = found
            .empty_catches
            .iter()
            .map(|c| (c.line, c.commented))
            .collect();
        assert_eq!(got, [(2, false), (3, true)]);
        assert_eq!(found.env_reads, [1, 5, 6, 6, 7, 7]);
    }

    #[test]
    fn unvalidated_json_casts_and_boundary_calls_are_found() {
        let found = facts(
            "export async function load(id: string, base: string) {\n  const res = await apiFetch(`/api/sessions/${id}`, { method: 'GET' });\n  const bad = (await res.json()) as Session;\n  const ok = await res.json() as unknown;\n  await fetch(`${base}/api/debug/replay`, { method: 'POST' });\n  return bad;\n}\n",
            "client.ts",
        );
        assert_eq!(found.unvalidated_json_casts, [3]);
        assert_eq!(
            found.boundary_calls,
            [
                BoundaryCall {
                    line: 2,
                    transport: "apiFetch".to_owned(),
                    method: "GET".to_owned(),
                    path: "/api/sessions/{param}".to_owned(),
                    dynamic: false,
                },
                BoundaryCall {
                    line: 5,
                    transport: "fetch".to_owned(),
                    method: "POST".to_owned(),
                    path: "/api/debug/replay".to_owned(),
                    dynamic: false,
                },
            ]
        );
    }

    #[test]
    fn a_syntax_error_is_an_error() {
        assert!(read("function (", "x.js").is_err());
    }

    #[test]
    fn physical_lines_count_like_an_editor() {
        assert_eq!(physical_lines(""), 0);
        assert_eq!(physical_lines("a"), 1);
        assert_eq!(physical_lines("a\n"), 1);
        assert_eq!(physical_lines("a\nb"), 2);
    }
}
