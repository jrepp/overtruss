//! The TypeScript and JavaScript side of the token facts, behind one
//! facade: the oxc parser crates have no stable API, so this module is the
//! only one that names an oxc type — the way `rust/src/facts.rs`
//! quarantines the rust-analyzer crates — and everything it exports is a
//! domain record. A scan reads no names out of aliases, imports or
//! expressions: only the literal strings a source writes.

use crate::names::{Reference, TokenFacts, is_name_byte};
use oxc_allocator::Allocator;
use oxc_ast::ast::{StringLiteral, TemplateLiteral};
use oxc_ast_visit::{Visit, walk};
use oxc_parser::Parser;
use oxc_span::SourceType;

/// The custom-property facts of one script held in memory. `file` is the
/// audit-root-relative path, forward-slash separated, and names the file
/// in any parse error. The extension picks the dialect: `.ts`, `.tsx`,
/// `.js` and `.jsx` are read; a block embedded in a component or document
/// file carries its host's extension, which is no script dialect of its
/// own, so it reads as TSX — the form plain scripts, TypeScript
/// component scripts and JSX scripts all parse as.
pub fn token_facts(source: &str, file: &str) -> Result<TokenFacts, String> {
    let extension = file
        .rsplit_once('.')
        .map(|(_, extension)| extension)
        .unwrap_or_default();
    let source_type = SourceType::from_extension(extension)
        .map_err(|error| format!("{file}: {error}"))
        .unwrap_or_else(|_| SourceType::tsx());
    let allocator = Allocator::default();
    let parsed = Parser::new(&allocator, source, source_type).parse();
    // The parser recovers into a partial AST, so an AST being present
    // proves nothing: a diagnostic means the file's facts are incomplete
    // and the outcome is not run, the way the JVM and TypeScript
    // frontends report a syntax error.
    if let Some(error) = parsed.diagnostics.first() {
        return Err(format!("{file}: {error}"));
    }
    let mut collector = Collector {
        source,
        facts: TokenFacts::for_file(file),
    };
    collector.visit_program(&parsed.program);
    Ok(collector.facts)
}

/// Collects definitions and references from every string the AST holds:
/// string literals — object keys, `setProperty` arguments, JSX attribute
/// values — and template-literal quasis. Aliases are never resolved, so a
/// literal counts wherever it is written.
struct Collector<'s> {
    source: &'s str,
    facts: TokenFacts,
}

impl Visit<'_> for Collector<'_> {
    fn visit_string_literal(&mut self, literal: &StringLiteral<'_>) {
        let value = literal.value.as_str();
        self.facts.define(value);
        self.record_references(value, literal.span.start);
    }

    fn visit_template_literal(&mut self, literal: &TemplateLiteral<'_>) {
        // A template with expressions builds its name at run time, so its
        // quasis define nothing.
        let runtime_built = !literal.expressions.is_empty();
        for quasi in &literal.quasis {
            // Cooked is None only when the escapes are invalid; the raw
            // text still names what the source wrote.
            let text = match quasi.value.cooked.as_ref() {
                Some(cooked) => cooked.as_str(),
                None => quasi.value.raw.as_str(),
            };
            if !runtime_built {
                self.facts.define(text);
            }
            self.record_references(text, quasi.span.start);
        }
        // The expressions may hold literals of their own.
        walk::walk_template_literal(self, literal);
    }
}

impl Collector<'_> {
    /// The `var(--name` occurrences in one piece of string content, each
    /// with the line it is written on. A name that runs to the end of the
    /// content — its `)` lives beyond a template expression, or the string
    /// is truncated — is template-built or malformed and is skipped, as is
    /// the empty name of a bare `var()`.
    fn record_references(&mut self, content: &str, offset: u32) {
        let bytes = content.as_bytes();
        let base_line = line_at(self.source, offset);
        let mut index = 0;
        while index + CALL.len() <= bytes.len() {
            // Match on bytes, never on a str slice: a multi-byte character
            // anywhere in the match window would put a slice end inside it
            // and panic. Byte comparison cannot split a character.
            if !bytes[index..index + CALL.len()].eq_ignore_ascii_case(CALL) {
                index += 1;
                continue;
            }
            let mut cursor = index + CALL.len();
            while matches!(
                bytes.get(cursor),
                Some(b' ' | b'\t' | b'\n' | b'\r' | b'\x0c')
            ) {
                cursor += 1;
            }
            if !bytes[cursor..].starts_with(b"--") {
                index += 1;
                continue;
            }
            let start = cursor;
            let mut end = cursor + 2;
            while end < bytes.len() && is_name_byte(bytes[end]) {
                end += 1;
            }
            if end > start + 2 && end < bytes.len() {
                let line = base_line
                    + content[..start]
                        .bytes()
                        .filter(|byte| *byte == b'\n')
                        .count() as u32;
                self.facts.references.push(Reference {
                    name: content[start..end].to_owned(),
                    line,
                });
            }
            index = end;
        }
    }
}

/// The 1-based line a byte offset falls on.
fn line_at(source: &str, offset: u32) -> u32 {
    1 + source.as_bytes()[..offset as usize]
        .iter()
        .filter(|byte| **byte == b'\n')
        .count() as u32
}

/// The function that writes a custom-property reference. CSS function
/// names are case-insensitive, so `VAR(--x)` reads the same. Matched in
/// the byte domain; see `record_references`.
const CALL: &[u8] = b"var(";

#[cfg(test)]
mod tests {
    use super::*;

    /// A multi-byte character inside or beside the `var(` match window used
    /// to split the match slice at a non-boundary byte index and panic the
    /// audit. Named failing inputs before the byte-domain fix, passing
    /// after; the real file this reproduced on joins labels with a `·`.
    #[test]
    fn a_multibyte_character_near_the_call_never_panics() {
        let referenced_names = |source: &str| -> Vec<String> {
            facts("src/labels.ts", source)
                .references
                .into_iter()
                .map(|reference| reference.name)
                .collect()
        };
        // The character inside the match window: no match, and no panic.
        assert!(referenced_names("const a = \"var·(--x)\";").is_empty());
        assert_eq!(referenced_names("const b = \"·var(--x)\";"), ["--x"]);
        assert_eq!(
            referenced_names("const c = `join: · var(--x, ·) end`;"),
            ["--x"]
        );
        assert_eq!(
            referenced_names("const d = \"label · var(--spacing)\";"),
            ["--spacing"]
        );
    }

    fn facts(file: &str, source: &str) -> TokenFacts {
        token_facts(source, file).unwrap()
    }

    fn defined(facts: &TokenFacts) -> Vec<&str> {
        facts.definitions.iter().map(String::as_str).collect()
    }

    fn referenced(facts: &TokenFacts) -> Vec<(&str, u32)> {
        facts
            .references
            .iter()
            .map(|reference| (reference.name.as_str(), reference.line))
            .collect()
    }

    #[test]
    fn a_quoted_object_key_is_a_definition() {
        let facts = facts(
            "src/tokens.ts",
            "export const theme = {\n  '--color-canvas': 'white',\n};\n",
        );
        assert_eq!(defined(&facts), ["--color-canvas"]);
    }

    #[test]
    fn set_property_and_alias_arguments_are_definitions() {
        // The literal names the token wherever it sits; the alias the call
        // passes through is irrelevant.
        let facts = facts(
            "src/set.ts",
            "const name = '--font-display';\nel.style.setProperty(name, '16px');\n",
        );
        assert_eq!(defined(&facts), ["--font-display"]);
    }

    #[test]
    fn a_template_without_expressions_is_a_definition() {
        let facts = facts("src/t.ts", "const key = `--space-4`;\n");
        assert_eq!(defined(&facts), ["--space-4"]);
    }

    #[test]
    fn a_template_built_name_is_never_a_definition() {
        for source in [
            "const key = `--space-${index}`;\n",
            "const key = `${prefix}--space-4`;\n",
        ] {
            let facts = facts("src/t.ts", source);
            assert!(facts.definitions.is_empty(), "{source}");
        }
    }

    #[test]
    fn a_string_reference_is_read_with_its_line() {
        let facts = facts(
            "src/card.ts",
            "const a = 'var(--color-canvas)';\nconst b = \"var(--color-ink, black)\";\n",
        );
        assert_eq!(
            referenced(&facts),
            [("--color-canvas", 1), ("--color-ink", 2)]
        );
    }

    #[test]
    fn a_jsx_attribute_value_is_a_reference() {
        let attribute = facts(
            "src/Card.tsx",
            "export const Card = () =>\n  <div data-theme=\"var(--color-canvas)\" />;\n",
        );
        assert_eq!(referenced(&attribute), [("--color-canvas", 2)]);
        // A JSX attribute whose string is a whole name defines it, like
        // any other literal.
        let named = facts(
            "src/Card.tsx",
            "export const Card = () =>\n  <div title=\"--x\" />;\n",
        );
        assert_eq!(defined(&named), ["--x"]);
    }

    #[test]
    fn a_reference_complete_within_one_quasi_is_read() {
        let facts = facts(
            "src/t.ts",
            "const rule = `background: var(--color-canvas) ${suffix}`;\n",
        );
        assert_eq!(referenced(&facts), [("--color-canvas", 1)]);
    }

    #[test]
    fn a_template_built_reference_is_skipped() {
        // The name spans an expression, so it is not resolved; nothing is
        // defined and nothing referenced.
        let facts = facts(
            "src/t.ts",
            "const rule = `var(--color-${name})`;\nconst rule2 = `var(--${name})`;\n",
        );
        assert!(facts.references.is_empty());
        assert!(facts.definitions.is_empty());
    }

    #[test]
    fn an_empty_name_is_skipped() {
        let facts = facts("src/t.ts", "const a = 'var()';\nconst b = 'var( -- )';\n");
        assert!(facts.references.is_empty());
    }

    #[test]
    fn whitespace_and_case_in_the_call_are_read() {
        let facts = facts(
            "src/t.ts",
            "const a = 'VAR(--x)';\nconst b = 'var( --y , 1px )';\nconst c = 'Var(\\t--z)';\n",
        );
        assert_eq!(referenced(&facts), [("--x", 1), ("--y", 2), ("--z", 3)]);
    }

    #[test]
    fn a_name_stops_at_its_delimiter() {
        let facts = facts("src/t.ts", "const a = 'var(--x)); const b = 1;';\n");
        assert_eq!(referenced(&facts), [("--x", 1)]);
    }

    #[test]
    fn non_ascii_names_are_read_as_written() {
        let facts = facts("src/t.ts", "const a = 'var(--bränd)';\n");
        assert_eq!(referenced(&facts), [("--bränd", 1)]);
    }

    #[test]
    fn non_token_strings_define_nothing() {
        let facts = facts(
            "src/t.ts",
            "const a = 'color-canvas';\nconst b = '--';\nconst c = 'canvas';\n",
        );
        assert!(facts.definitions.is_empty());
        assert!(facts.references.is_empty());
    }

    #[test]
    fn a_literal_inside_an_expression_is_still_read() {
        // The walk descends into template expressions, so a literal the
        // runtime interpolates still names its token.
        let facts = facts("src/t.ts", "const key = `${list['--space-4']}`;\n");
        assert_eq!(defined(&facts), ["--space-4"]);
    }

    #[test]
    fn a_syntax_error_is_an_input_error_naming_the_file() {
        let error = token_facts("const broken = (", "src/broken.ts").unwrap_err();
        assert!(error.starts_with("src/broken.ts:"), "{error}");
    }

    #[test]
    fn the_dialect_follows_the_extension() {
        // A .ts file reads `<div>` as a type assertion, not JSX.
        let error = token_facts(
            "export const Card = () => <div data-theme=\"var(--x)\" />;",
            "src/Card.ts",
        )
        .unwrap_err();
        assert!(error.starts_with("src/Card.ts:"), "{error}");
        // The same source is JSX in a .tsx file.
        let facts = facts(
            "src/Card.tsx",
            "export const Card = () => <div data-theme=\"var(--x)\" />;\n",
        );
        assert_eq!(referenced(&facts), [("--x", 1)]);
    }

    #[test]
    fn a_block_of_a_component_file_reads_as_tsx() {
        // A block embedded in a component or document file has no script
        // extension of its own: it reads as TSX, so a component script
        // with a type annotation and one with JSX both parse.
        let typed = facts("src/Card.astro", "const accent: string = '--x';\n");
        assert_eq!(defined(&typed), ["--x"]);
        let jsx = facts(
            "docs/page.html",
            "export const Card = () => <div data-theme=\"var(--x)\" />;\n",
        );
        assert_eq!(referenced(&jsx), [("--x", 1)]);
    }
}
