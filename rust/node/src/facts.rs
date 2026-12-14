//! The facts of one JavaScript or TypeScript source, behind one facade. The
//! oxc crates have no stable API, so this is the only module that names an
//! oxc type, the way `rust/src/facts.rs` quarantines rust-analyzer. Every
//! record it returns is plain data: the rules never see an AST.

use oxc_allocator::Allocator;
use oxc_ast::ast::{
    Argument, CallExpression, CatchClause, ExportAllDeclaration, ExportFromDeclaration, Expression,
    FormalParameterKind, FormalParameters, ImportDeclaration, ImportDeclarationSpecifier,
    ImportExpression, ImportOrExportKind, StaticMemberExpression,
};
use oxc_ast_visit::{Visit, walk};
use oxc_parser::Parser;
use oxc_span::SourceType;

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

/// One module specifier a source writes as a literal.
#[derive(Clone, Debug, PartialEq, Eq)]
pub struct Import {
    pub specifier: String,
    pub line: u32,
    pub kind: ImportKind,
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

struct Collector<'s> {
    source: &'s str,
    starts: Vec<u32>,
    facts: FileFacts,
}

impl Collector<'_> {
    fn line(&self, offset: u32) -> u32 {
        let index = self.starts.partition_point(|start| *start <= offset);
        u32::try_from(index).unwrap_or(u32::MAX)
    }

    fn import(&mut self, specifier: &str, offset: u32, kind: ImportKind) {
        let line = self.line(offset);
        self.facts.imports.push(Import {
            specifier: specifier.to_owned(),
            line,
            kind,
        });
    }
}

fn kind_of(kind: ImportOrExportKind) -> ImportKind {
    if kind.is_type() {
        ImportKind::TypeOnly
    } else {
        ImportKind::Static
    }
}

impl<'a> Visit<'a> for Collector<'_> {
    fn visit_import_declaration(&mut self, it: &ImportDeclaration<'a>) {
        let kind = kind_of(it.import_kind);
        let source = it.source.value.as_str();
        self.import(source, it.span.start, kind);
        if kind != ImportKind::TypeOnly
            && matches!(source, "process" | "node:process")
            && let Some(specifiers) = &it.specifiers
        {
            for spec in specifiers {
                if let ImportDeclarationSpecifier::ImportSpecifier(named) = spec
                    && named.import_kind != ImportOrExportKind::Type
                    && named.imported.name() == "env"
                {
                    let line = self.line(named.span.start);
                    self.facts.env_reads.push(line);
                }
            }
        }
        walk::walk_import_declaration(self, it);
    }

    fn visit_export_from_declaration(&mut self, it: &ExportFromDeclaration<'a>) {
        self.import(
            it.source.value.as_str(),
            it.span.start,
            kind_of(it.export_kind),
        );
        walk::walk_export_from_declaration(self, it);
    }

    fn visit_export_all_declaration(&mut self, it: &ExportAllDeclaration<'a>) {
        self.import(
            it.source.value.as_str(),
            it.span.start,
            kind_of(it.export_kind),
        );
        walk::walk_export_all_declaration(self, it);
    }

    fn visit_import_expression(&mut self, it: &ImportExpression<'a>) {
        if let Expression::StringLiteral(literal) = &it.source {
            self.import(literal.value.as_str(), it.span.start, ImportKind::Dynamic);
        }
        walk::walk_import_expression(self, it);
    }

    fn visit_call_expression(&mut self, it: &CallExpression<'a>) {
        if it.callee.is_specific_id("require")
            && it.arguments.len() == 1
            && let Some(Argument::StringLiteral(literal)) = it.arguments.first()
        {
            self.import(literal.value.as_str(), it.span.start, ImportKind::Static);
        }
        walk::walk_call_expression(self, it);
    }

    fn visit_formal_parameters(&mut self, it: &FormalParameters<'a>) {
        // A TypeScript call signature or declared function type names no
        // function a caller can reach.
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
