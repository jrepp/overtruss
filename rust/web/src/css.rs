//! The CSS structural checks. Each stylesheet is parsed into typed
//! declarations; the raw font sizes and weights they write — as longhands or
//! inside the `font` shorthand — are held to the scale and weight set the
//! project declares in its config. A `var()` reference is read structurally
//! from the token list, never resolved: its fallback is checked when one is
//! written, and an unverifiable slot passes silently. The same parse also
//! yields the custom-property facts `css.design.tokens-defined` reads: the
//! names the sheet defines and the `var()` references it writes.

use crate::catalog::Truss;
use crate::config::{CLAMP_PREFIX, Config, SizeUnit, normalize_clamp, number};
use crate::names::{Reference, TokenFacts};
use lightningcss::declaration::DeclarationBlock;
use lightningcss::printer::PrinterOptions;
use lightningcss::properties::custom::{
    CustomPropertyName, Function, Token, TokenOrValue, Variable,
};
use lightningcss::properties::font::{AbsoluteFontWeight, FontSize, FontWeight};
use lightningcss::properties::{Property, PropertyId};
use lightningcss::rules::{CssRule, Location};
use lightningcss::stylesheet::{ParserOptions, StyleSheet};
use lightningcss::traits::ToCss;
use lightningcss::values::length::LengthValue;
use lightningcss::values::percentage::{DimensionPercentage, Percentage};
use overtruss_core::catalog::Finding;

/// One finding and the truss that owns its slot. One scan reads both
/// design checks; `check` reports the code that was asked for and the audit
/// splits the scan between the two outcomes.
#[derive(Debug)]
pub struct SlotFinding {
    pub truss: Truss,
    pub finding: Finding,
}

/// Scans one stylesheet held in memory. `file` is the audit-root-relative
/// path, forward-slash separated, and names both the finding's file and the
/// first half of its baseline key. The sheet must parse; an invalid sheet is
/// an input error, not a finding.
pub fn scan(source: &str, file: &str, config: &Config) -> Result<Vec<SlotFinding>, String> {
    let sheet = StyleSheet::parse(source, ParserOptions::default())
        .map_err(|error| format!("{file}: {error}"))?;
    let mut findings = Vec::new();
    let mut visit = |block: &DeclarationBlock, loc: Location| {
        visit_block(block, loc, file, config, &mut findings);
    };
    for_each_block(&sheet.rules.0, &mut visit);
    findings
        .sort_by(|a, b| (a.finding.line, &a.finding.text).cmp(&(b.finding.line, &b.finding.text)));
    Ok(findings)
}

/// The custom-property facts of one stylesheet held in memory: the names
/// its `--name:` declarations define, and the `var(--name)` references its
/// declaration values write, each at its rule line. The parser leaves a
/// `var()` in a raw token list — an unparsed property's value or a custom
/// property's — and both are searched, nested functions and fallbacks
/// included. An invalid sheet is an input error, not a finding.
pub fn token_facts(source: &str, file: &str) -> Result<TokenFacts, String> {
    let sheet = StyleSheet::parse(source, ParserOptions::default())
        .map_err(|error| format!("{file}: {error}"))?;
    let mut facts = TokenFacts::for_file(file);
    let mut visit = |block: &DeclarationBlock, loc: Location| {
        let line = loc.line + 1;
        for property in block
            .important_declarations
            .iter()
            .chain(&block.declarations)
        {
            match property {
                Property::Custom(custom) => {
                    // A name the parser cannot make a custom property of
                    // (`-x:`) is outside the token vocabulary.
                    if let CustomPropertyName::Custom(name) = &custom.name {
                        facts.definitions.insert(name.as_ref().to_owned());
                    }
                    var_references(&custom.value.0, line, &mut facts.references);
                }
                // A value with a `var()` in it stays unparsed; its token
                // list is where the references live.
                Property::Unparsed(unparsed) => {
                    var_references(&unparsed.value.0, line, &mut facts.references);
                }
                _ => {}
            }
        }
    };
    for_each_block(&sheet.rules.0, &mut visit);
    Ok(facts)
}

/// The `var(--name)` names in a token list, recursing into function
/// arguments and fallbacks, where the parser nests them.
fn var_references<'i>(tokens: &[TokenOrValue<'i>], line: u32, references: &mut Vec<Reference>) {
    for token in tokens {
        match token {
            TokenOrValue::Var(variable) => {
                references.push(Reference {
                    name: variable.name.ident.as_ref().to_owned(),
                    line,
                });
                if let Some(fallback) = &variable.fallback {
                    var_references(&fallback.0, line, references);
                }
            }
            TokenOrValue::Function(function) => {
                var_references(&function.arguments.0, line, references);
            }
            _ => {}
        }
    }
}

/// The raw value a slot wrote, before the declared scale judges it.
struct Candidate {
    property: &'static str,
    /// The value as the sheet wrote it, canonicalized the way CSS writes it.
    value: String,
    /// The slot's numeric meaning, when it has one: a px, rem or em size,
    /// a weight, or a clamp() literal's normalized text.
    numeric: Option<Numeric>,
}

enum Numeric {
    Size(f32, SizeUnit),
    Weight(f32),
    /// A `clamp()` size, held as its whitespace-collapsed literal.
    Clamp(String),
}

/// Where a slot holds no numeric value — a keyword size, a percentage, a
/// non-clamp() function such as a `calc()` over a variable, or the relative
/// `bolder` and `lighter` weights — it can only be outside a declared scale
/// or weight set.
fn off(property: &'static str, value: String) -> Candidate {
    Candidate {
        property,
        value,
        numeric: None,
    }
}

/// Walks every style declaration block in the sheet — including blocks
/// inside media, supports, document, layer, container, scope and
/// starting-style rules, nesting and keyframes — and hands each block with
/// its rule's location to `visit`.
fn for_each_block<'i>(
    rules: &[CssRule<'i>],
    visit: &mut impl FnMut(&DeclarationBlock<'i>, Location),
) {
    for rule in rules {
        match rule {
            CssRule::Style(style) => {
                visit(&style.declarations, style.loc);
                for_each_block(&style.rules.0, visit);
            }
            CssRule::Nesting(nesting) => {
                visit(&nesting.style.declarations, nesting.style.loc);
                for_each_block(&nesting.style.rules.0, visit);
            }
            CssRule::Media(rule) => for_each_block(&rule.rules.0, visit),
            CssRule::Supports(rule) => for_each_block(&rule.rules.0, visit),
            CssRule::MozDocument(rule) => for_each_block(&rule.rules.0, visit),
            CssRule::LayerBlock(rule) => for_each_block(&rule.rules.0, visit),
            CssRule::Container(rule) => for_each_block(&rule.rules.0, visit),
            CssRule::Scope(rule) => for_each_block(&rule.rules.0, visit),
            CssRule::StartingStyle(rule) => for_each_block(&rule.rules.0, visit),
            CssRule::Keyframes(rule) => {
                for frame in &rule.keyframes {
                    visit(&frame.declarations, rule.loc);
                }
            }
            _ => {}
        }
    }
}

/// Reports against one declaration block. The parser exposes no
/// per-declaration position, so every finding of the block carries the
/// block's rule line: the best line available.
fn visit_block(
    block: &DeclarationBlock,
    loc: Location,
    file: &str,
    config: &Config,
    findings: &mut Vec<SlotFinding>,
) {
    let line = loc.line + 1;
    let mut candidates = Vec::new();
    for property in block
        .important_declarations
        .iter()
        .chain(&block.declarations)
    {
        match property {
            Property::FontSize(size) => size_candidates(size, &mut candidates),
            Property::FontWeight(weight) => weight_candidates(weight, &mut candidates),
            Property::Font(font) => {
                size_candidates(&font.size, &mut candidates);
                weight_candidates(&font.weight, &mut candidates);
            }
            // A value with a `var()` in it stays unparsed; its token list
            // still names the slots. The `font` shorthand is read with the
            // positional grammar, the longhands take the single slot.
            Property::Unparsed(unparsed) => match &unparsed.property_id {
                PropertyId::Font => font_slot_candidates(&unparsed.value.0, &mut candidates),
                PropertyId::FontSize => {
                    slot_candidates(&unparsed.value.0, "font-size", &mut candidates)
                }
                PropertyId::FontWeight => {
                    slot_candidates(&unparsed.value.0, "font-weight", &mut candidates)
                }
                _ => {}
            },
            _ => {}
        }
    }
    for candidate in dedupe(candidates) {
        let outside = match &candidate.numeric {
            Some(Numeric::Size(value, unit)) => !config.allows_size(*value, *unit),
            Some(Numeric::Weight(weight)) => !config.allows_weight(*weight),
            Some(Numeric::Clamp(literal)) => !config.allows_clamp(literal),
            None => true,
        };
        if outside {
            findings.push(slot_finding(candidate, file, line));
        }
    }
}

fn slot_finding(candidate: Candidate, file: &str, line: u32) -> SlotFinding {
    let allowed = match candidate.property {
        "font-size" => "the declared type scale",
        _ => "the declared weight set",
    };
    let truss = match candidate.property {
        "font-size" => Truss::TypeScale,
        _ => Truss::TypeWeightSet,
    };
    SlotFinding {
        truss,
        finding: Finding {
            file: Some(file.to_owned()),
            line,
            text: format!(
                "{} {} is not in {allowed}",
                candidate.property, candidate.value
            ),
            module: None,
            key: Some(format!(
                "{} {}:{}",
                file, candidate.property, candidate.value
            )),
        },
    }
}

/// One finding per distinct slot value, however often a declaration wrote it.
fn dedupe(candidates: Vec<Candidate>) -> Vec<Candidate> {
    let mut seen = std::collections::BTreeSet::new();
    let mut kept = Vec::new();
    for candidate in candidates {
        let id = (candidate.property, candidate.value.clone());
        if seen.insert(id) {
            kept.push(candidate);
        }
    }
    kept
}

/// Typed font-size values: a px, rem or em dimension is judged on the
/// declared scale, and a `clamp()` on its normalized text; every other
/// form — keywords, percentages, non-clamp() math functions, other units —
/// is outside by construction.
fn size_candidates(size: &FontSize, candidates: &mut Vec<Candidate>) {
    let property = "font-size";
    match size {
        FontSize::Length(DimensionPercentage::Dimension(unit)) => {
            let value = match unit {
                LengthValue::Px(value) => Some((value, SizeUnit::Px)),
                LengthValue::Rem(value) => Some((value, SizeUnit::Rem)),
                LengthValue::Em(value) => Some((value, SizeUnit::Em)),
                _ => None,
            };
            candidates.push(Candidate {
                property,
                value: css(unit),
                numeric: value.map(|(value, unit)| Numeric::Size(*value, unit)),
            });
        }
        FontSize::Length(DimensionPercentage::Percentage(Percentage(value))) => {
            candidates.push(off(property, format!("{}%", number(*value * 100.0))));
        }
        FontSize::Length(DimensionPercentage::Calc(_)) => {
            candidates.push(size_text_candidate(property, css(size)));
        }
        // Absolute and relative size keywords, such as `large` or `larger`.
        _ => candidates.push(off(property, css(size))),
    }
}

/// Typed font-weight values: `400`-style weights are judged on the declared
/// set; `bolder` and `lighter` depend on the parent weight and are outside
/// any numeric set.
fn weight_candidates(weight: &FontWeight, candidates: &mut Vec<Candidate>) {
    let property = "font-weight";
    let candidate = match weight {
        FontWeight::Absolute(AbsoluteFontWeight::Weight(value)) => Candidate {
            property,
            value: number(*value),
            numeric: Some(Numeric::Weight(*value)),
        },
        FontWeight::Absolute(AbsoluteFontWeight::Normal) => Candidate {
            property,
            value: "400".to_owned(),
            numeric: Some(Numeric::Weight(400.0)),
        },
        FontWeight::Absolute(AbsoluteFontWeight::Bold) => Candidate {
            property,
            value: "700".to_owned(),
            numeric: Some(Numeric::Weight(700.0)),
        },
        FontWeight::Bolder => off(property, "bolder".to_owned()),
        FontWeight::Lighter => off(property, "lighter".to_owned()),
    };
    candidates.push(candidate);
}

/// The positional `font` shorthand grammar over a `var()`-bearing token
/// list: optional style, variant, stretch and weight prefixes, then the size
/// slot, then an optional `/` line height, then the family. A `var()` whose
/// fallback names one value is read as that value; one without a usable
/// fallback leaves its slot unverifiable and passes silently.
fn font_slot_candidates<'i>(tokens: &[TokenOrValue<'i>], candidates: &mut Vec<Candidate>) {
    let slots = meaningful(tokens);
    let mut index = 0;
    while index < slots.len() {
        let item = slots[index];
        index += 1;
        match item {
            TokenOrValue::Token(Token::Number { value, .. }) => {
                candidates.push(weight_of(*value));
            }
            TokenOrValue::Token(Token::Ident(word)) => {
                if let Some(candidate) = prefix_word(word) {
                    candidates.push(candidate);
                    continue;
                }
                if let Some(candidate) = size_word(word) {
                    candidates.push(candidate);
                    break;
                }
                // A word the grammar cannot place — the family, most likely.
                break;
            }
            TokenOrValue::Token(Token::Delim('/')) => break,
            TokenOrValue::Length(unit) => {
                candidates.push(size_length(unit));
                break;
            }
            TokenOrValue::Token(Token::Percentage {
                unit_value,
                int_value,
                ..
            }) => {
                candidates.push(size_percent(*unit_value, *int_value));
                break;
            }
            TokenOrValue::Function(function) => {
                candidates.push(size_text_candidate("font-size", render_function(function)));
                break;
            }
            TokenOrValue::Var(variable) => {
                let size_slot = matches!(
                    slots.get(index),
                    Some(TokenOrValue::Token(Token::Delim('/')))
                );
                match slot_value(variable, size_slot) {
                    // The `/` after the variable starts the line height; the
                    // family follows it, so the scan stops either way.
                    Some(candidate) => candidates.push(candidate),
                    // The slot could be a prefix (style, stretch, variant)
                    // or an unverifiable size or weight; read on.
                    None => continue,
                }
                break;
            }
            _ => break,
        }
    }
}

/// A `font-size` or `font-weight` longhand that stayed unparsed: the list
/// holds the one value slot.
fn slot_candidates<'i>(
    tokens: &[TokenOrValue<'i>],
    property: &'static str,
    candidates: &mut Vec<Candidate>,
) {
    for item in meaningful(tokens) {
        let candidate = match item {
            TokenOrValue::Length(unit) => Some(size_length(unit)),
            TokenOrValue::Token(Token::Percentage {
                unit_value,
                int_value,
                ..
            }) => Some(size_percent(*unit_value, *int_value)),
            TokenOrValue::Token(Token::Dimension { value, unit, .. }) => {
                Some(size_dimension(*value, unit))
            }
            TokenOrValue::Function(function) => {
                Some(size_text_candidate(property, render_function(function)))
            }
            TokenOrValue::Var(variable) => slot_value(variable, property == "font-size"),
            TokenOrValue::Token(Token::Number { value, .. }) if property == "font-weight" => {
                Some(weight_of(*value))
            }
            TokenOrValue::Token(Token::Ident(word)) => {
                if property == "font-size" {
                    size_word(word)
                } else {
                    weight_word(word)
                }
            }
            _ => None,
        };
        match candidate {
            Some(candidate) => candidates.push(candidate),
            None => break,
        }
    }
}

/// Reads one slot's value from a `var()` node: the fallback, when written as
/// a single value, stands for the slot.
fn slot_value<'i>(variable: &Variable<'i>, size_slot: bool) -> Option<Candidate> {
    let fallback = variable.fallback.as_ref()?;
    let values = meaningful(&fallback.0);
    let [single] = values.as_slice() else {
        return None;
    };
    match single {
        TokenOrValue::Length(unit) => Some(size_length(unit)),
        TokenOrValue::Token(Token::Percentage {
            unit_value,
            int_value,
            ..
        }) if size_slot => Some(size_percent(*unit_value, *int_value)),
        TokenOrValue::Token(Token::Dimension { value, unit, .. }) if size_slot => {
            Some(size_dimension(*value, unit))
        }
        TokenOrValue::Token(Token::Number { value, .. }) if !size_slot => Some(weight_of(*value)),
        TokenOrValue::Token(Token::Ident(word)) => {
            if size_slot {
                size_word(word)
            } else {
                weight_word(word)
            }
        }
        _ => None,
    }
}

/// The words a `font` shorthand may write before its size slot, and the slot
/// they fill. `normal` is valid for style, variant, stretch and weight at
/// once; the grammar reads it as the weight, the slot a scale can forbid.
fn prefix_word(word: &str) -> Option<Candidate> {
    match word.to_ascii_lowercase().as_str() {
        "italic" | "oblique" | "small-caps" => None,
        "condensed" | "expanded" | "extra-condensed" | "extra-expanded" | "semi-condensed"
        | "semi-expanded" | "ultra-condensed" | "ultra-expanded" => None,
        "normal" => Some(Candidate {
            property: "font-weight",
            value: "400".to_owned(),
            numeric: Some(Numeric::Weight(400.0)),
        }),
        _ => weight_word(word),
    }
}

fn weight_word(word: &str) -> Option<Candidate> {
    match word.to_ascii_lowercase().as_str() {
        "bold" => Some(Candidate {
            property: "font-weight",
            value: "700".to_owned(),
            numeric: Some(Numeric::Weight(700.0)),
        }),
        "bolder" | "lighter" => Some(off("font-weight", word.to_ascii_lowercase())),
        _ => None,
    }
}

fn size_word(word: &str) -> Option<Candidate> {
    match word.to_ascii_lowercase().as_str() {
        "xx-small" | "x-small" | "small" | "medium" | "large" | "x-large" | "xx-large"
        | "xxx-large" | "smaller" | "larger" => Some(off("font-size", word.to_ascii_lowercase())),
        _ => None,
    }
}

fn weight_of(value: f32) -> Candidate {
    Candidate {
        property: "font-weight",
        value: number(value),
        numeric: Some(Numeric::Weight(value)),
    }
}

fn size_length(unit: &LengthValue) -> Candidate {
    let value = match unit {
        LengthValue::Px(value) => Some((*value, SizeUnit::Px)),
        LengthValue::Rem(value) => Some((*value, SizeUnit::Rem)),
        LengthValue::Em(value) => Some((*value, SizeUnit::Em)),
        _ => None,
    };
    Candidate {
        property: "font-size",
        value: css(unit),
        numeric: value.map(|(value, unit)| Numeric::Size(value, unit)),
    }
}

fn size_dimension(value: f32, unit: &str) -> Candidate {
    let unit = unit.to_ascii_lowercase();
    let numeric = match unit.as_str() {
        "px" => Some(Numeric::Size(value, SizeUnit::Px)),
        "rem" => Some(Numeric::Size(value, SizeUnit::Rem)),
        "em" => Some(Numeric::Size(value, SizeUnit::Em)),
        _ => None,
    };
    Candidate {
        property: "font-size",
        value: format!("{}{unit}", number(value)),
        numeric,
    }
}

fn size_percent(unit_value: f32, int_value: Option<i32>) -> Candidate {
    let percent = match int_value {
        Some(exact) => format!("{exact}%"),
        None => format!("{}%", number(unit_value * 100.0)),
    };
    off("font-size", percent)
}

/// A size slot the parser left as text: a `clamp()` literal is judged
/// against the declared clamp members by normalized text, so how the author
/// spaced the value does not decide the match; every other form — a
/// percentage, a `calc()` over a variable — is outside the scale by
/// construction. Weight slots have no clamp form and keep their finding.
fn size_text_candidate(property: &'static str, text: String) -> Candidate {
    let normalized = normalize_clamp(&text);
    if property == "font-size" && normalized.starts_with(CLAMP_PREFIX) {
        Candidate {
            property,
            value: text,
            numeric: Some(Numeric::Clamp(normalized)),
        }
    } else {
        off(property, text)
    }
}

/// Renders a custom function, such as a `calc()` the parser could not type,
/// from its token list. Unrenderable token kinds do not appear in the size
/// and weight slots and are left out.
fn render_function(function: &Function) -> String {
    format!(
        "{}({})",
        &*function.name,
        render_tokens(&function.arguments.0)
    )
}

fn render_tokens<'i>(tokens: &[TokenOrValue<'i>]) -> String {
    let mut out = String::new();
    for token in tokens {
        match token {
            TokenOrValue::Token(Token::WhiteSpace(_)) => out.push(' '),
            TokenOrValue::Token(Token::Delim(ch)) => out.push(*ch),
            TokenOrValue::Token(Token::Comma) => out.push_str(", "),
            TokenOrValue::Token(Token::Ident(word)) => out.push_str(word),
            TokenOrValue::Token(Token::Number {
                value, int_value, ..
            }) => push_number(&mut out, *value, *int_value),
            TokenOrValue::Token(Token::Percentage {
                unit_value,
                int_value,
                ..
            }) => {
                push_number(&mut out, *unit_value * 100.0, *int_value);
                out.push('%');
            }
            TokenOrValue::Token(Token::Dimension {
                value,
                int_value,
                unit,
                ..
            }) => {
                push_number(&mut out, *value, *int_value);
                out.push_str(unit);
            }
            TokenOrValue::Length(unit) => out.push_str(&css(unit)),
            TokenOrValue::Var(variable) => {
                out.push_str("var(");
                out.push_str(&variable.name.ident);
                if let Some(fallback) = &variable.fallback {
                    out.push_str(", ");
                    out.push_str(&render_tokens(&fallback.0));
                }
                out.push(')');
            }
            TokenOrValue::Function(function) => out.push_str(&render_function(function)),
            _ => {}
        }
    }
    out
}

fn push_number(out: &mut String, value: f32, int_value: Option<i32>) {
    match int_value {
        Some(exact) => out.push_str(&exact.to_string()),
        None => out.push_str(&number(value)),
    }
}

/// Tokens a slot ignores: layout between the values it reads.
fn meaningful<'i, 'a>(tokens: &'a [TokenOrValue<'i>]) -> Vec<&'a TokenOrValue<'i>> {
    tokens
        .iter()
        .filter(|item| {
            !matches!(
                item,
                TokenOrValue::Token(Token::WhiteSpace(_)) | TokenOrValue::Token(Token::Comment(_))
            )
        })
        .collect()
}

/// Renders a typed value the way CSS writes it, for the finding's text.
fn css(value: &impl ToCss) -> String {
    value
        .to_css_string(PrinterOptions::default())
        .unwrap_or_default()
}

#[cfg(test)]
mod tests {
    use super::*;
    use crate::catalog::Truss;

    fn config(text: &str) -> Config {
        Config::parse(text).unwrap()
    }

    fn scanned(source: &str, config: &Config) -> Vec<Finding> {
        scan(source, "site.css", config)
            .unwrap()
            .into_iter()
            .map(|slot| slot.finding)
            .collect()
    }

    fn rows(findings: &[Finding]) -> Vec<String> {
        findings
            .iter()
            .map(|finding| finding.text.clone())
            .collect()
    }

    fn keys(findings: &[Finding]) -> Vec<String> {
        findings
            .iter()
            .map(|finding| finding.key.clone().unwrap())
            .collect()
    }

    const SCALE: &str = r#"{"font-sizes": ["12px", "14px", "16px", "1rem", "0.875rem"], "font-weights": [400, 600, 700]}"#;

    #[test]
    fn a_static_longhand_outside_the_scale_is_one_finding() {
        let findings = scanned(".title { font-size: 19px; }", &config(SCALE));
        assert_eq!(
            rows(&findings),
            ["font-size 19px is not in the declared type scale"]
        );
        assert_eq!(findings[0].line, 1);
        assert_eq!(findings[0].file.as_deref(), Some("site.css"));
        assert_eq!(keys(&findings), ["site.css font-size:19px"]);
    }

    #[test]
    fn a_longhand_on_the_scale_passes_in_px_and_rem() {
        let findings = scanned(
            ".a { font-size: 16px; } .b { font-size: 0.875rem; }",
            &config(SCALE),
        );
        assert!(findings.is_empty());
    }

    #[test]
    fn units_the_scale_does_not_declare_are_outside_it() {
        let findings = scanned(
            ".a { font-size: 1.2em; } .b { font-size: 12pt; } .c { font-size: 110%; }",
            &config(SCALE),
        );
        assert_eq!(
            rows(&findings),
            [
                "font-size 1.2em is not in the declared type scale",
                "font-size 110% is not in the declared type scale",
                "font-size 12pt is not in the declared type scale",
            ]
        );
    }

    #[test]
    fn a_declared_em_size_matches_the_written_value_only() {
        let findings = scanned(
            ".a { font-size: .9em; } .b { font-size: 0.9em; } .c { font-size: 1.1em; }",
            &config(r#"{"font-sizes": ["0.9em"], "font-weights": [400]}"#),
        );
        assert_eq!(
            rows(&findings),
            ["font-size 1.1em is not in the declared type scale"]
        );
    }

    #[test]
    fn a_declared_clamp_literal_matches_across_spacing() {
        // The config declares the literal single-spaced; the sheets write it
        // with extra inner whitespace. The match is on the whitespace
        // collapsed text, and the typed and token-rendered paths alike.
        let findings = scanned(
            ".a { font-size: clamp(.85rem,   1.6vw, 1.2rem); } .b { font-size: clamp(.85rem, 1.6vw, 1.2rem); }
            .c { font: 600 clamp(.85rem, 1.6vw,  1.2rem)/1.5 system-ui; }",
            &config(r#"{"font-sizes": ["clamp(.85rem, 1.6vw, 1.2rem)"], "font-weights": [600]}"#),
        );
        assert!(findings.is_empty());
    }

    #[test]
    fn clamp_literals_match_neither_dimension_members_nor_the_reverse() {
        // A clamp candidate is outside a scale of rem members even when its
        // parts are declared, and a dimension candidate is outside a scale
        // of clamp members: the kinds never cross.
        let findings = scanned(
            ".a { font-size: clamp(.85rem, 1.6vw, 1.2rem); }",
            &config(r#"{"font-sizes": ["0.85rem", "1.2rem"], "font-weights": [400]}"#),
        );
        assert_eq!(
            rows(&findings),
            ["font-size clamp(.85rem, 1.6vw, 1.2rem) is not in the declared type scale"]
        );
        let findings = scanned(
            ".a { font-size: .85rem; }",
            &config(r#"{"font-sizes": ["clamp(.85rem, 1.6vw, 1.2rem)"], "font-weights": [400]}"#),
        );
        assert_eq!(
            rows(&findings),
            ["font-size .85rem is not in the declared type scale"]
        );
    }

    #[test]
    fn a_clamp_over_a_variable_matches_its_declared_literal() {
        // The token-rendered path keeps the author's spacing; the collapsed
        // match still holds, and a different literal is a finding.
        let findings = scanned(
            ".a { font-size: clamp(.85rem, var(--vw), 1.2rem); }
            .b { font-size: clamp(.85rem,  var(--vw),  1.2rem); }",
            &config(
                r#"{"font-sizes": ["clamp(.85rem, var(--vw), 1.2rem)"], "font-weights": [400]}"#,
            ),
        );
        assert!(findings.is_empty());
        let findings = scanned(
            ".a { font-size: clamp(.85rem, var(--vw), 1.2rem); }",
            &config(r#"{"font-sizes": ["clamp(.85rem, 1.6vw, 1.2rem)"], "font-weights": [400]}"#),
        );
        assert!(!rows(&findings).is_empty());
    }

    #[test]
    fn size_keywords_are_outside_the_scale_and_calc_is_simplified() {
        // lightningcss simplifies a constant calc to its value, so the check
        // judges the size it computes; `large` stays a keyword.
        let findings = scanned(
            ".a { font-size: large; } .b { font-size: calc(12px + 5px); } .c { font-size: calc(12px + 4px); }",
            &config(SCALE),
        );
        assert_eq!(
            rows(&findings),
            [
                "font-size 17px is not in the declared type scale",
                "font-size large is not in the declared type scale",
            ]
        );
    }

    #[test]
    fn a_static_shorthand_is_read_through_its_typed_slots() {
        let findings = scanned(".hero { font: 600 21px/1.5 system-ui; }", &config(SCALE));
        assert_eq!(
            rows(&findings),
            ["font-size 21px is not in the declared type scale"]
        );
        let findings = scanned(".hero { font: 550 16px/1.5 system-ui; }", &config(SCALE));
        assert_eq!(
            rows(&findings),
            ["font-weight 550 is not in the declared weight set"]
        );
        // Both slots at once.
        let findings = scanned(".hero { font: 300 21px/1.5 system-ui; }", &config(SCALE));
        assert_eq!(
            rows(&findings),
            [
                "font-size 21px is not in the declared type scale",
                "font-weight 300 is not in the declared weight set",
            ]
        );
    }

    #[test]
    fn shorthand_keywords_carry_their_numeric_weights() {
        let findings = scanned(
            ".a { font: bold 16px/1.5 x; } .b { font: normal 16px/1.5 x; }",
            &config(SCALE),
        );
        assert!(findings.is_empty());
    }

    #[test]
    fn a_var_shorthand_is_read_by_the_positional_grammar() {
        // The probe's shape: weight, size, line height and family, where the
        // size and family are variables. The weight slot is checkable.
        let findings = scanned(
            ".card { font: 550 var(--scale-label)/1.5 var(--mono); }",
            &config(SCALE),
        );
        assert_eq!(
            rows(&findings),
            ["font-weight 550 is not in the declared weight set"]
        );
        assert_eq!(keys(&findings), ["site.css font-weight:550"]);
        // An in-set weight and an unverifiable size pass.
        let findings = scanned(
            ".card { font: 600 var(--scale-label)/1.5 var(--mono); }",
            &config(SCALE),
        );
        assert!(findings.is_empty());
    }

    #[test]
    fn a_leading_normal_reads_as_weight_400() {
        let findings = scanned(".a { font: normal 16px/1.5 x; }", &config(SCALE));
        assert!(findings.is_empty());
        let findings = scanned(
            ".a { font: normal 16px/1.5 x; }",
            &config(r#"{"font-sizes": ["16px"], "font-weights": [600]}"#),
        );
        assert_eq!(
            rows(&findings),
            ["font-weight 400 is not in the declared weight set"]
        );
    }

    #[test]
    fn a_var_fallback_stands_for_its_slot() {
        let findings = scanned(
            ".a { font-size: var(--missing, 21px); } .b { font-weight: var(--w, 650); }",
            &config(SCALE),
        );
        assert_eq!(
            rows(&findings),
            [
                "font-size 21px is not in the declared type scale",
                "font-weight 650 is not in the declared weight set",
            ]
        );
        // Declared fallbacks pass.
        let findings = scanned(
            ".a { font-size: var(--missing, 14px); } .b { font-weight: var(--w, 600); }",
            &config(SCALE),
        );
        assert!(findings.is_empty());
    }

    #[test]
    fn a_var_with_no_usable_fallback_leaves_its_slot_unverifiable() {
        let findings = scanned(
            ".a { font-size: var(--scale); } .b { font-weight: var(--w); }",
            &config(SCALE),
        );
        assert!(findings.is_empty());
    }

    #[test]
    fn a_declared_shorthand_size_with_a_var_family_is_one_finding() {
        let findings = scanned(".a { font: 400 21px/1.5 var(--mono); }", &config(SCALE));
        assert_eq!(
            rows(&findings),
            ["font-size 21px is not in the declared type scale"]
        );
    }

    #[test]
    fn minified_input_reports_one_row() {
        let findings = scanned(
            ":root{--x:1px}.m{font-weight:550;font-size:19px}",
            &config(SCALE),
        );
        assert_eq!(
            rows(&findings),
            [
                "font-size 19px is not in the declared type scale",
                "font-weight 550 is not in the declared weight set",
            ]
        );
        assert_eq!(findings.iter().map(|f| f.line).collect::<Vec<_>>(), [1, 1]);
    }

    #[test]
    fn properties_the_checks_do_not_read_are_ignored() {
        let findings = scanned(
            ".a { margin: 19px; line-height: 550; --font-size: 21px; color: red; }",
            &config(SCALE),
        );
        assert!(findings.is_empty());
    }

    #[test]
    fn important_declarations_are_read() {
        let findings = scanned(".a { font-size: 19px !important; }", &config(SCALE));
        assert_eq!(
            rows(&findings),
            ["font-size 19px is not in the declared type scale"]
        );
    }

    #[test]
    fn at_rules_and_nesting_are_walked() {
        let findings = scanned(
            "@media (min-width: 40em) { .a { font-size: 19px; } }\n@supports (color: red) { .b { font-weight: 550; } }\n@layer base { .c { font-size: 19px; } }\n.x { &:hover { font-size: 19px; } }",
            &config(SCALE),
        );
        assert_eq!(findings.len(), 4);
    }

    #[test]
    fn the_line_is_the_rule_line() {
        let findings = scanned(
            ".card {\n  color: red;\n  font-size: 19px;\n}",
            &config(SCALE),
        );
        // The rule starts on line 1; the parser exposes no per-declaration
        // position, and the finding says the property and value, so the row
        // is findable without a fabricated line.
        assert_eq!(findings[0].line, 1);
        assert_eq!(keys(&findings), ["site.css font-size:19px"]);
    }

    #[test]
    fn findings_list_in_source_order() {
        let findings = scanned(
            ".b { font-size: 21px; }\n.a { font-size: 19px; }",
            &config(SCALE),
        );
        assert_eq!(findings.iter().map(|f| f.line).collect::<Vec<_>>(), [1, 2]);
        assert_eq!(
            rows(&findings),
            [
                "font-size 21px is not in the declared type scale",
                "font-size 19px is not in the declared type scale",
            ]
        );
    }

    #[test]
    fn an_invalid_sheet_is_an_input_error() {
        let error = scan(".a { font-size", "site.css", &config(SCALE)).unwrap_err();
        assert!(error.starts_with("site.css:"), "{error}");
    }

    #[test]
    fn a_calc_with_a_var_is_judged_from_its_written_form() {
        // A calc over a variable cannot be simplified, so the value is what
        // the sheet wrote, rendered canonically.
        let findings = scanned(
            ".a { font-size: calc(var(--base, 2px) + 17px); }",
            &config(SCALE),
        );
        assert_eq!(
            rows(&findings),
            ["font-size calc(var(--base, 2px) + 17px) is not in the declared type scale"]
        );
    }

    /// The font checks are ratchets that count by site; the token check is
    /// structural and takes no baseline.
    #[test]
    fn the_ratchets_count_by_site_and_take_a_baseline() {
        assert!(Truss::TypeScale.takes_baseline());
        assert!(Truss::TypeWeightSet.takes_baseline());
        assert!(!Truss::TokensDefined.takes_baseline());
    }

    fn sheet_facts(source: &str) -> TokenFacts {
        token_facts(source, "site.css").unwrap()
    }

    fn names(facts: &TokenFacts) -> Vec<&str> {
        facts.definitions.iter().map(String::as_str).collect()
    }

    fn references(facts: &TokenFacts) -> Vec<(&str, u32)> {
        facts
            .references
            .iter()
            .map(|reference| (reference.name.as_str(), reference.line))
            .collect()
    }

    #[test]
    fn a_custom_property_declaration_is_a_definition() {
        let facts = sheet_facts(
            ":root {
  --scale-body: 1rem;
  --scale-small: 0.875rem;
}
.a { --font-size: 21px; }
",
        );
        // Names come back sorted; `--font-size` is a token like any other,
        // which the font checks rightly ignore.
        assert_eq!(
            names(&facts),
            ["--font-size", "--scale-body", "--scale-small"]
        );
    }

    #[test]
    fn every_var_usage_is_a_reference_at_its_rule_line() {
        let facts = sheet_facts(
            ".a { color: var(--color-canvas); }

.b { font: 600 var(--scale-body)/1.5 var(--mono); }
",
        );
        assert_eq!(
            references(&facts),
            [("--color-canvas", 1), ("--scale-body", 3), ("--mono", 3)]
        );
    }

    #[test]
    fn a_definition_chain_writes_both_facts() {
        // The reference's line is the rule's line — the best the parser
        // exposes — not the declaration's.
        let facts = sheet_facts(
            ":root {
  --space-3: var(--space-base);
}
",
        );
        assert_eq!(names(&facts), ["--space-3"]);
        assert_eq!(references(&facts), [("--space-base", 1)]);
    }

    #[test]
    fn a_fallback_writes_its_reference() {
        let facts = sheet_facts(
            ".a { font-weight: var(--weight, 650); }
.b { margin: var(--space-nested, var(--space-base)); }
",
        );
        assert_eq!(
            references(&facts),
            [("--weight", 1), ("--space-nested", 2), ("--space-base", 2)]
        );
    }

    #[test]
    fn a_var_inside_a_function_is_found() {
        let facts = sheet_facts(
            ".a { font-size: calc(var(--scale-body) + 2px); }
",
        );
        assert_eq!(references(&facts), [("--scale-body", 1)]);
    }

    #[test]
    fn custom_properties_in_nesting_and_keyframes_are_read() {
        let facts = sheet_facts(
            ".x {
  --in-nesting: 1;
  &:hover { color: var(--hover-ink); }
}
@keyframes spin {
  from { --frame: a; color: var(--frame-ink); }
}
@media (min-width: 40em) {
  .y { --in-media: 2; }
}
",
        );
        assert_eq!(names(&facts), ["--frame", "--in-media", "--in-nesting"]);
        // The keyframes frames carry the @keyframes rule's line, the one
        // position the parser exposes for them.
        assert_eq!(references(&facts), [("--hover-ink", 3), ("--frame-ink", 5)]);
    }

    #[test]
    fn an_unparsable_sheet_is_an_input_error_for_the_facts_too() {
        let error = token_facts(".a { font-size", "site.css").unwrap_err();
        assert!(error.starts_with("site.css:"), "{error}");
    }
}
