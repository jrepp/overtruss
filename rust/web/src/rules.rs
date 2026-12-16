//! The style rules of a stylesheet as plain data: each rule's selectors as
//! canonical text, its declarations as property and value text, and the
//! conditional rules it sits inside. The accessibility checks for focus,
//! motion and contrast read this view, so the parser's types stay in this
//! module. Nested rules are flattened with their `&` replaced by each
//! parent selector, the way a browser resolves them.

use lightningcss::declaration::DeclarationBlock;
use lightningcss::printer::PrinterOptions;
use lightningcss::rules::CssRule;
use lightningcss::stylesheet::{ParserOptions, StyleSheet};
use lightningcss::traits::{Parse, ToCss};
use lightningcss::values::color::CssColor;

/// One declaration: the property name as written in lowercase, and its
/// value as the stylesheet printer renders it.
#[derive(Debug, Clone, PartialEq)]
pub struct Declaration {
    pub name: String,
    pub value: String,
}

/// One style rule.
#[derive(Debug, Clone, PartialEq)]
pub struct Rule {
    pub file: String,
    /// The 1-based line the rule starts on.
    pub line: u32,
    /// Each complex selector of the rule's selector list, canonical text.
    pub selectors: Vec<String>,
    pub declarations: Vec<Declaration>,
    /// The prelude of every enclosing `@media` and `@container` rule,
    /// outermost first, lowercase. Only these change when a declaration
    /// applies; `@supports` and cascade layers are read through.
    pub conditions: Vec<String>,
}

impl Rule {
    /// The value of the last declaration of a property, which wins within
    /// one rule.
    pub fn declared(&self, name: &str) -> Option<&str> {
        self.declarations
            .iter()
            .rev()
            .find(|declaration| declaration.name == name)
            .map(|declaration| declaration.value.as_str())
    }
}

/// Reads one stylesheet's style rules in source order. A sheet that does
/// not parse is an input error, never a finding.
pub fn read(source: &str, file: &str) -> Result<Vec<Rule>, String> {
    let sheet = StyleSheet::parse(source, ParserOptions::default())
        .map_err(|error| format!("{file}: {error}"))?;
    let mut rules = Vec::new();
    walk(&sheet.rules.0, file, &[], None, &mut rules);
    Ok(rules)
}

fn print<T: ToCss>(value: &T) -> Option<String> {
    value.to_css_string(PrinterOptions::default()).ok()
}

fn walk(
    list: &[CssRule],
    file: &str,
    conditions: &[String],
    parent: Option<&[String]>,
    out: &mut Vec<Rule>,
) {
    for rule in list {
        match rule {
            CssRule::Style(style) => {
                let selectors = resolve(
                    style.selectors.0.iter().filter_map(print).map(canonical),
                    parent,
                );
                out.push(Rule {
                    file: file.to_owned(),
                    line: style.loc.line + 1,
                    selectors: selectors.clone(),
                    declarations: declarations(&style.declarations),
                    conditions: conditions.to_vec(),
                });
                walk(&style.rules.0, file, conditions, Some(&selectors), out);
            }
            CssRule::Nesting(nesting) => {
                let selectors = resolve(
                    nesting
                        .style
                        .selectors
                        .0
                        .iter()
                        .filter_map(print)
                        .map(canonical),
                    parent,
                );
                out.push(Rule {
                    file: file.to_owned(),
                    line: nesting.style.loc.line + 1,
                    selectors: selectors.clone(),
                    declarations: declarations(&nesting.style.declarations),
                    conditions: conditions.to_vec(),
                });
                walk(
                    &nesting.style.rules.0,
                    file,
                    conditions,
                    Some(&selectors),
                    out,
                );
            }
            CssRule::Media(media) => {
                let mut inner = conditions.to_vec();
                inner.push(print(&media.query).unwrap_or_default().to_ascii_lowercase());
                walk(&media.rules.0, file, &inner, parent, out);
            }
            CssRule::Container(container) => {
                let mut inner = conditions.to_vec();
                inner.push(
                    format!(
                        "container {}",
                        print(&container.condition).unwrap_or_default()
                    )
                    .to_ascii_lowercase(),
                );
                walk(&container.rules.0, file, &inner, parent, out);
            }
            CssRule::Supports(group) => walk(&group.rules.0, file, conditions, parent, out),
            CssRule::LayerBlock(group) => walk(&group.rules.0, file, conditions, parent, out),
            CssRule::Scope(group) => walk(&group.rules.0, file, conditions, parent, out),
            CssRule::StartingStyle(group) => walk(&group.rules.0, file, conditions, parent, out),
            _ => {}
        }
    }
}

/// The printer writes `::before` as `:before` and drops the `*` of a bare
/// pseudo-element; both are restored, so a selector reads the way it is
/// written in a style guide: `*::before`.
fn canonical(selector: String) -> String {
    let mut text = selector.to_ascii_lowercase();
    for legacy in ["before", "after", "first-line", "first-letter"] {
        let single = format!(":{legacy}");
        let mut out = String::new();
        let mut rest = text.as_str();
        while let Some(at) = rest.find(&single) {
            let preceded = rest[..at].ends_with(':');
            out.push_str(&rest[..at]);
            if !preceded {
                out.push(':');
            }
            out.push_str(&single);
            rest = &rest[at + single.len()..];
        }
        out.push_str(rest);
        text = out;
    }
    let mut out = String::new();
    let mut depth = 0usize;
    let mut compound_start = true;
    for (index, character) in text.char_indices() {
        match character {
            '(' | '[' => depth += 1,
            ')' | ']' => depth = depth.saturating_sub(1),
            _ => {}
        }
        // A compound that opens with `::` styles a pseudo-element of any
        // element.
        if compound_start && depth == 0 && text[index..].starts_with("::") {
            out.push('*');
        }
        compound_start = depth == 0 && matches!(character, ' ' | '>' | '+' | '~');
        out.push(character);
    }
    out
}

/// A nested selector with each `&` replaced by every parent selector; one
/// without `&` is a descendant of the parent.
fn resolve(selectors: impl Iterator<Item = String>, parent: Option<&[String]>) -> Vec<String> {
    let Some(parents) = parent else {
        return selectors.collect();
    };
    let mut out = Vec::new();
    for selector in selectors {
        for outer in parents {
            if selector.contains('&') {
                out.push(selector.replace('&', outer));
            } else {
                out.push(format!("{outer} {selector}"));
            }
        }
    }
    out
}

fn declarations(block: &DeclarationBlock) -> Vec<Declaration> {
    block
        .declarations
        .iter()
        .chain(&block.important_declarations)
        .filter_map(|property| {
            let name = property.property_id().name().to_ascii_lowercase();
            let value = property
                .value_to_css_string(PrinterOptions::default())
                .ok()?;
            Some(Declaration { name, value })
        })
        .collect()
}

/// A color as 8-bit sRGB channels with a fractional alpha.
#[derive(Debug, Clone, Copy, PartialEq)]
pub struct Rgba {
    pub red: u8,
    pub green: u8,
    pub blue: u8,
    pub alpha: f64,
}

/// Parses a CSS color literal to sRGB, or None when the text is not a color
/// the parser can convert: a keyword such as `currentcolor`, a `var()` or
/// a system color.
pub fn parse_color(text: &str) -> Option<Rgba> {
    let parsed = CssColor::parse_string(text.trim()).ok()?;
    match parsed.to_rgb().ok()? {
        CssColor::RGBA(rgba) => Some(Rgba {
            red: rgba.red,
            green: rgba.green,
            blue: rgba.blue,
            alpha: f64::from(rgba.alpha_f32()),
        }),
        _ => None,
    }
}

#[cfg(test)]
mod tests {
    use super::*;

    fn rules(source: &str) -> Vec<Rule> {
        read(source, "a.css").unwrap()
    }

    #[test]
    fn selectors_declarations_and_lines_are_read() {
        let found = rules("a:hover,\nBUTTON.Big {\n  outline: none;\n  --x: #FFF;\n}\n");
        assert_eq!(found.len(), 1);
        assert_eq!(found[0].line, 1);
        assert_eq!(found[0].selectors, ["a:hover", "button.big"]);
        assert_eq!(found[0].declared("outline"), Some("none"));
    }

    #[test]
    fn media_conditions_nest_and_supports_do_not_count() {
        let found = rules(
            "@media (prefers-reduced-motion: reduce) { @supports (display: grid) { a { transition: none } } }",
        );
        assert_eq!(found[0].conditions, ["(prefers-reduced-motion: reduce)"]);
    }

    #[test]
    fn nested_rules_resolve_their_parent_selector() {
        let found = rules(".card { & button, &:hover { outline: none } .x { color: red } }");
        let selectors: Vec<_> = found.iter().flat_map(|r| r.selectors.clone()).collect();
        assert!(selectors.contains(&".card button".to_owned()));
        assert!(selectors.contains(&".card:hover".to_owned()));
        assert!(selectors.contains(&".card .x".to_owned()));
    }

    #[test]
    fn pseudo_elements_read_as_written_in_a_style_guide() {
        let found = rules("a:before, *::after, ::selection, .x > ::before, :root { color: red }");
        assert_eq!(
            found[0].selectors,
            [
                "a::before",
                "*::after",
                "*::selection",
                ".x > *::before",
                ":root"
            ]
        );
    }

    #[test]
    fn colors_convert_to_srgb() {
        assert_eq!(parse_color("#fff").unwrap().red, 255);
        assert_eq!(parse_color("rgb(0 0 128)").unwrap().blue, 128);
        assert_eq!(parse_color("hsl(0 100% 50%)").unwrap().red, 255);
        assert_eq!(parse_color("rebeccapurple").unwrap().red, 102);
        assert!(parse_color("currentcolor").is_none());
        assert!(parse_color("var(--x)").is_none());
        assert!((parse_color("rgb(0 0 0 / 50%)").unwrap().alpha - 0.5).abs() < 0.01);
    }

    #[test]
    fn values_print_in_the_shapes_the_checks_read() {
        let found = rules(
            "a { outline: 0; transition: color .2s ease, opacity 0.01ms; animation: spin 1s linear infinite; \
             animation-duration: var(--d); box-shadow: 0 0 0 2px red; outline-style: none; }",
        );
        let get = |name: &str| found[0].declared(name).unwrap().to_owned();
        assert_eq!(get("outline"), "0");
        assert_eq!(get("transition"), "color .2s, opacity .01ms");
        assert_eq!(get("animation"), "1s linear infinite spin");
        assert_eq!(get("animation-duration"), "var(--d)");
        assert_eq!(get("outline-style"), "none");
    }
}
