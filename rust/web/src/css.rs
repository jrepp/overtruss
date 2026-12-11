//! The CSS structural checks. Each stylesheet is parsed into typed
//! declarations; the raw font sizes and weights they write — as longhands or
//! inside the `font` shorthand — are held to the scale and weight set the
//! project declares in its config. A `var()` slot is read structurally from
//! the token list: what its name resolves to in the tree's definitions
//! judges first and the reference's fallback is dead code; when the name
//! carries no value, a single-value fallback is judged as always; when the
//! value never becomes one readable size or weight, the slot passes
//! silently. The same parse also yields the custom-property facts
//! `css.design.tokens-defined` reads: the names and values the sheet
//! defines and the `var()` references it writes.

use crate::catalog::Truss;
use crate::config::{
    CLAMP_PREFIX, Config, RadiusUnit, SizeUnit, normalize_clamp, normalize_color, number,
};
use crate::names::{Reference, TokenFacts};
use lightningcss::declaration::DeclarationBlock;
use lightningcss::printer::PrinterOptions;
use lightningcss::properties::custom::{
    CustomPropertyName, Function, Token, TokenList, TokenOrValue, Variable,
};
use lightningcss::properties::font::{AbsoluteFontWeight, FontSize, FontWeight};
use lightningcss::properties::{Property, PropertyId};
use lightningcss::rules::{CssRule, Location};
use lightningcss::stylesheet::{ParserOptions, StyleSheet};
use lightningcss::traits::{ParseWithOptions, ToCss};
use lightningcss::values::length::LengthValue;
use lightningcss::values::percentage::{DimensionPercentage, Percentage};
use overtruss_core::catalog::Finding;
use std::collections::{BTreeMap, BTreeSet};

/// One finding and the truss that owns its slot. One scan reads both
/// design checks; `check` reports the code that was asked for and the audit
/// splits the scan between the two outcomes.
#[derive(Debug)]
pub struct SlotFinding {
    pub truss: Truss,
    pub finding: Finding,
}

/// Scans a tree of stylesheets against the config. One pre-pass collects
/// the custom-property definitions every sheet declares, then each sheet is
/// scanned against the whole: a `var()` slot resolves through a definition
/// in its own sheet or another, and a sheet scanned alone resolves nothing.
/// `file` is each sheet's audit-root-relative path, forward-slash separated,
/// naming the finding's file and the first half of its baseline key. A
/// sheet must parse; an invalid sheet is an input error, not a finding.
pub fn scan_tree(sheets: &[(String, String)], config: &Config) -> Result<Vec<SlotFinding>, String> {
    let mut definitions = Definitions::default();
    for (file, source) in sheets {
        definitions.merge(&token_facts(source, file)?);
    }
    let mut findings = Vec::new();
    for (file, source) in sheets {
        findings.extend(scan_with(source, file, config, &definitions)?);
    }
    Ok(findings)
}

fn scan_with(
    source: &str,
    file: &str,
    config: &Config,
    definitions: &Definitions,
) -> Result<Vec<SlotFinding>, String> {
    let sheet = StyleSheet::parse(source, ParserOptions::default())
        .map_err(|error| format!("{file}: {error}"))?;
    let mut findings = Vec::new();
    let mut visit = |block: &DeclarationBlock, loc: Location| {
        visit_block(block, loc, file, config, definitions, &mut findings);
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
                        // The value as the sheet writes it, canonicalized
                        // by the printer that renders findings. A `var()`
                        // in it stays symbolic and resolves later, through
                        // the tree's definitions. A value that cannot
                        // render records the name only, the way a script's
                        // definition does.
                        if let Ok(value) = property.value_to_css_string(PrinterOptions::default()) {
                            facts.values.insert(name.as_ref().to_owned(), value);
                        }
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

/// The custom-property values the audited tree's stylesheets define:
/// `--name` → the value text as the sheets write it. A script defines names
/// only — a value set from TypeScript or JavaScript is not readable here —
/// so its definitions never enter this map, and a name two sheets define
/// with different values has no single value at all.
#[derive(Debug, Default)]
struct Definitions {
    values: BTreeMap<String, String>,
    conflicted: BTreeSet<String>,
}

impl Definitions {
    /// Adds one file's definition values. A name the tree already gave a
    /// different value is conflicted: it resolves to no single value.
    fn merge(&mut self, facts: &TokenFacts) {
        for (name, value) in &facts.values {
            match self.values.get(name) {
                Some(existing) if existing != value => {
                    self.conflicted.insert(name.clone());
                }
                Some(_) => {}
                None => {
                    self.values.insert(name.clone(), value.clone());
                }
            }
        }
    }

    /// Whether the tree's stylesheets define the name at all.
    fn defined(&self, name: &str) -> bool {
        self.values.contains_key(name)
    }

    /// The one value a name resolves to: its definition's value with every
    /// `var()` inside it substituted the same way, so a `--a: var(--b)`
    /// chain follows to the plain tokens it ends in. A cycle, a chain
    /// deeper than `MAX_RESOLVE_DEPTH`, and a conflicted name end the walk;
    /// the fallback a passing reference writes is dead code and drops out.
    fn resolve(&self, name: &str) -> Option<String> {
        self.walk(name, &mut BTreeSet::new(), 0)
    }

    fn walk(&self, name: &str, active: &mut BTreeSet<String>, depth: u32) -> Option<String> {
        // Re-entering a name on the walk is a cycle; the depth bounds a
        // chain that substitution cannot finish.
        if depth > MAX_RESOLVE_DEPTH || !active.insert(name.to_owned()) {
            return None;
        }
        if self.conflicted.contains(name) {
            return None;
        }
        let text = self.values.get(name)?;
        // The definition's value re-parses into the same typed tokens the
        // sheet parse holds, so substitution reads `var()` structurally and
        // a string can never hide one.
        let list = TokenList::parse_string_with_options(text, ParserOptions::default()).ok()?;
        let substituted = substitute(&list.0, self, active, depth + 1);
        active.remove(name);
        substituted
    }
}

/// A definition chain nests at most this deep before its value counts as
/// unreadable: real token systems chain a link or two.
const MAX_RESOLVE_DEPTH: u32 = 8;

/// The text one definition value renders to with its `var()` references
/// replaced by the values their names resolve to. None when the value can
/// never become one readable value: a reference that resolves to nothing,
/// or a token the check does not render — a string, a color, an `env()` —
/// none of which is one judgeable size or weight.
fn substitute(
    tokens: &[TokenOrValue],
    definitions: &Definitions,
    active: &mut BTreeSet<String>,
    depth: u32,
) -> Option<String> {
    let mut out = String::new();
    for token in tokens {
        match token {
            TokenOrValue::Var(variable) => {
                // The reference's fallback is dead code: the name has a
                // value or the walk ends here either way.
                out.push_str(&definitions.walk(variable.name.ident.as_ref(), active, depth)?);
            }
            TokenOrValue::Function(function) => {
                out.push_str(&function.name);
                out.push('(');
                out.push_str(&substitute(
                    &function.arguments.0,
                    definitions,
                    active,
                    depth,
                )?);
                out.push(')');
            }
            TokenOrValue::Length(unit) => out.push_str(&css(unit)),
            TokenOrValue::Token(Token::WhiteSpace(_)) => out.push(' '),
            TokenOrValue::Token(Token::Comment(_)) => {}
            TokenOrValue::Token(Token::Delim(ch)) => out.push(*ch),
            TokenOrValue::Token(Token::Comma) => out.push_str(", "),
            TokenOrValue::Token(Token::Ident(word)) => out.push_str(word),
            TokenOrValue::Token(Token::Number {
                value, int_value, ..
            }) => {
                push_number(&mut out, *value, *int_value);
            }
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
            // Every other kind — strings, colors, other dimensions, `env()`
            // — makes the value one no size or weight slot can take.
            _ => return None,
        }
    }
    Some(out)
}

/// The raw value a slot wrote or resolved to, before the declared scale
/// judges it.
struct Candidate {
    property: &'static str,
    /// The value as judged, canonicalized the way CSS writes it.
    value: String,
    /// What the baseline key carries in place of the value: the value
    /// itself, or the `var(--name)` reference a resolved value came
    /// through — the key stays site-stable while the definition changes.
    key: String,
    /// The reference's name when the value was resolved, not written.
    via: Option<String>,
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

/// A slot value the sheet itself wrote: the key carries the value, and
/// nothing was resolved.
fn judged(property: &'static str, value: String, numeric: Option<Numeric>) -> Candidate {
    Candidate {
        property,
        key: value.clone(),
        via: None,
        value,
        numeric,
    }
}

/// Where a slot holds no numeric value — a keyword size, a percentage, a
/// non-clamp() function such as a `calc()` over a variable, or the relative
/// `bolder` and `lighter` weights — it can only be outside a declared scale
/// or weight set.
fn off(property: &'static str, value: String) -> Candidate {
    judged(property, value, None)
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
    definitions: &Definitions,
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
                PropertyId::Font => {
                    font_slot_candidates(&unparsed.value.0, definitions, &mut candidates)
                }
                PropertyId::FontSize => {
                    slot_candidates(&unparsed.value.0, "font-size", definitions, &mut candidates)
                }
                PropertyId::FontWeight => slot_candidates(
                    &unparsed.value.0,
                    "font-weight",
                    definitions,
                    &mut candidates,
                ),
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
    visit_design_extensions(block, line, file, config, definitions, findings);
}

/// Checks the four opt-in design-system rules (`spacing-scale`, `color-palette`,
/// `border-radius`, and `grid-ratio`) over one declaration block. Each check is
/// a no-op when its config section is omitted from `overtruss-web.json`.
fn visit_design_extensions(
    block: &DeclarationBlock,
    line: u32,
    file: &str,
    config: &Config,
    definitions: &Definitions,
    findings: &mut Vec<SlotFinding>,
) {
    let check_spacing = config.spacing_unit.is_some();
    let check_colors = config.color_palette.is_some();
    let check_radii = config.border_radii.is_some();
    let check_grid = config.grid_ratios.is_some();
    if !check_spacing && !check_colors && !check_radii && !check_grid {
        return;
    }

    let mut seen: BTreeSet<(&'static str, String)> = BTreeSet::new();
    for property in block
        .important_declarations
        .iter()
        .chain(&block.declarations)
    {
        if matches!(property, Property::Custom(_)) {
            continue;
        }
        let prop_id = property.property_id();

        if check_spacing && let Some(prop_name) = spacing_property_name(&prop_id) {
            for (raw_val, value, unit, via) in extract_lengths(property, definitions, true) {
                if !config.allows_spacing(value, unit) {
                    let key_val = via
                        .as_ref()
                        .map(|n| format!("var({n})"))
                        .unwrap_or_else(|| raw_val.clone());
                    if seen.insert((prop_name, key_val.clone())) {
                        let text = match via {
                            Some(name) => format!(
                                "{prop_name} var({name}) resolves to {raw_val}, which is off the declared spacing-unit grid"
                            ),
                            None => format!(
                                "{prop_name} {raw_val} is off the declared spacing-unit grid"
                            ),
                        };
                        findings.push(SlotFinding {
                            truss: Truss::SpacingScale,
                            finding: Finding {
                                file: Some(file.to_owned()),
                                line,
                                text,
                                module: None,
                                key: Some(format!("{file} {prop_name}:{key_val}")),
                            },
                        });
                    }
                }
            }
        }

        if check_colors && let Some(prop_name) = color_property_name(&prop_id) {
            let strict_named = is_color_only_property(&prop_id);
            for raw_color in extract_raw_colors(property, strict_named) {
                let norm = normalize_color(&raw_color);
                if !config.allows_color(&norm) && seen.insert((prop_name, norm.clone())) {
                    findings.push(SlotFinding {
                        truss: Truss::ColorPalette,
                        finding: Finding {
                            file: Some(file.to_owned()),
                            line,
                            text: format!(
                                "{prop_name} {norm} is not in the declared color-palette"
                            ),
                            module: None,
                            key: Some(format!("{file} {prop_name}:{norm}")),
                        },
                    });
                }
            }
        }

        if check_radii && let Some(prop_name) = radius_property_name(&prop_id) {
            for (raw_val, value, unit, via) in extract_radii(property, definitions) {
                if !config.allows_radius(value, unit) {
                    let key_val = via
                        .as_ref()
                        .map(|n| format!("var({n})"))
                        .unwrap_or_else(|| raw_val.clone());
                    if seen.insert((prop_name, key_val.clone())) {
                        let text = match via {
                            Some(name) => format!(
                                "{prop_name} var({name}) resolves to {raw_val}, which is not in the declared border-radii"
                            ),
                            None => {
                                format!("{prop_name} {raw_val} is not in the declared border-radii")
                            }
                        };
                        findings.push(SlotFinding {
                            truss: Truss::BorderRadius,
                            finding: Finding {
                                file: Some(file.to_owned()),
                                line,
                                text,
                                module: None,
                                key: Some(format!("{file} {prop_name}:{key_val}")),
                            },
                        });
                    }
                }
            }
        }

        if check_grid && let Some(prop_name) = grid_property_name(&prop_id) {
            for ratio in extract_grid_fr_ratios(property, definitions) {
                if !config.allows_grid_ratio(ratio) {
                    let rendered = format!("{}fr", number(ratio));
                    if seen.insert((prop_name, rendered.clone())) {
                        findings.push(SlotFinding {
                            truss: Truss::GridRatio,
                            finding: Finding {
                                file: Some(file.to_owned()),
                                line,
                                text: format!(
                                    "{prop_name} {rendered} is not in the declared grid-ratios"
                                ),
                                module: None,
                                key: Some(format!("{file} {prop_name}:{rendered}")),
                            },
                        });
                    }
                }
            }
        }
    }
}

fn spacing_property_name(id: &PropertyId) -> Option<&'static str> {
    match id {
        PropertyId::Padding => Some("padding"),
        PropertyId::PaddingTop => Some("padding-top"),
        PropertyId::PaddingRight => Some("padding-right"),
        PropertyId::PaddingBottom => Some("padding-bottom"),
        PropertyId::PaddingLeft => Some("padding-left"),
        PropertyId::Margin => Some("margin"),
        PropertyId::MarginTop => Some("margin-top"),
        PropertyId::MarginRight => Some("margin-right"),
        PropertyId::MarginBottom => Some("margin-bottom"),
        PropertyId::MarginLeft => Some("margin-left"),
        PropertyId::Gap => Some("gap"),
        PropertyId::RowGap => Some("row-gap"),
        PropertyId::ColumnGap => Some("column-gap"),
        _ => None,
    }
}

fn color_property_name(id: &PropertyId) -> Option<&'static str> {
    match id {
        PropertyId::Color => Some("color"),
        PropertyId::BackgroundColor => Some("background-color"),
        PropertyId::Background => Some("background"),
        PropertyId::BorderColor => Some("border-color"),
        PropertyId::Border => Some("border"),
        PropertyId::BorderTop => Some("border-top"),
        PropertyId::BorderRight => Some("border-right"),
        PropertyId::BorderBottom => Some("border-bottom"),
        PropertyId::BorderLeft => Some("border-left"),
        PropertyId::BorderTopColor => Some("border-top-color"),
        PropertyId::BorderRightColor => Some("border-right-color"),
        PropertyId::BorderBottomColor => Some("border-bottom-color"),
        PropertyId::BorderLeftColor => Some("border-left-color"),
        PropertyId::OutlineColor => Some("outline-color"),
        PropertyId::Outline => Some("outline"),
        PropertyId::Fill => Some("fill"),
        PropertyId::Stroke => Some("stroke"),
        _ => None,
    }
}

fn is_color_only_property(id: &PropertyId) -> bool {
    matches!(
        id,
        PropertyId::Color
            | PropertyId::BackgroundColor
            | PropertyId::BorderColor
            | PropertyId::BorderTopColor
            | PropertyId::BorderRightColor
            | PropertyId::BorderBottomColor
            | PropertyId::BorderLeftColor
            | PropertyId::OutlineColor
            | PropertyId::Fill
            | PropertyId::Stroke
    )
}

fn radius_property_name(id: &PropertyId) -> Option<&'static str> {
    match id {
        PropertyId::BorderRadius(_) => Some("border-radius"),
        PropertyId::BorderTopLeftRadius(_) => Some("border-top-left-radius"),
        PropertyId::BorderTopRightRadius(_) => Some("border-top-right-radius"),
        PropertyId::BorderBottomLeftRadius(_) => Some("border-bottom-left-radius"),
        PropertyId::BorderBottomRightRadius(_) => Some("border-bottom-right-radius"),
        _ => None,
    }
}

fn grid_property_name(id: &PropertyId) -> Option<&'static str> {
    match id {
        PropertyId::GridTemplateColumns => Some("grid-template-columns"),
        PropertyId::GridTemplateRows => Some("grid-template-rows"),
        _ => None,
    }
}

fn with_property_tokens(property: &Property, f: impl FnOnce(&[TokenOrValue])) {
    if let Ok(text) = property.value_to_css_string(PrinterOptions::default())
        && let Ok(list) = TokenList::parse_string_with_options(&text, ParserOptions::default())
    {
        f(&list.0);
    }
}

fn with_parsed_tokens(text: &str, f: impl FnOnce(&[TokenOrValue])) {
    if let Ok(list) = TokenList::parse_string_with_options(text, ParserOptions::default()) {
        f(&list.0);
    }
}

fn extract_lengths(
    property: &Property,
    definitions: &Definitions,
    resolve_vars: bool,
) -> Vec<(String, f32, SizeUnit, Option<String>)> {
    let mut out = Vec::new();
    if let Property::Unparsed(unparsed) = property {
        collect_lengths_from_tokens(&unparsed.value.0, definitions, resolve_vars, None, &mut out);
        return out;
    }
    with_property_tokens(property, |tokens| {
        collect_lengths_from_tokens(tokens, definitions, resolve_vars, None, &mut out);
    });
    out
}

fn collect_lengths_from_tokens(
    tokens: &[TokenOrValue],
    definitions: &Definitions,
    resolve_vars: bool,
    via: Option<&str>,
    out: &mut Vec<(String, f32, SizeUnit, Option<String>)>,
) {
    for token in tokens {
        match token {
            TokenOrValue::Length(unit) => {
                if let Some((v, u)) = length_value_unit(unit) {
                    out.push((css(unit), v, u, via.map(str::to_owned)));
                }
            }
            TokenOrValue::Token(Token::Dimension { value, unit, .. }) => {
                let u = match unit.to_ascii_lowercase().as_str() {
                    "px" => Some(SizeUnit::Px),
                    "rem" => Some(SizeUnit::Rem),
                    "em" => Some(SizeUnit::Em),
                    _ => None,
                };
                if let Some(u) = u {
                    out.push((
                        format!("{}{}", number(*value), unit.to_ascii_lowercase()),
                        *value,
                        u,
                        via.map(str::to_owned),
                    ));
                }
            }
            TokenOrValue::Var(variable) if resolve_vars => {
                let name = variable.name.ident.as_ref();
                if let SlotResolution::Value(resolved) = resolve_slot(definitions, name) {
                    if let Ok(Property::PaddingTop(lp)) = Property::parse_string(
                        PropertyId::PaddingTop,
                        &resolved,
                        ParserOptions::default(),
                    ) && let Ok(rendered) =
                        Property::PaddingTop(lp).value_to_css_string(PrinterOptions::default())
                    {
                        with_parsed_tokens(&rendered, |toks| {
                            collect_lengths_from_tokens(toks, definitions, false, Some(name), out);
                        });
                        continue;
                    }
                    with_parsed_tokens(&resolved, |toks| {
                        collect_lengths_from_tokens(toks, definitions, false, Some(name), out);
                    });
                }
            }
            _ => {}
        }
    }
}

fn length_value_unit(unit: &LengthValue) -> Option<(f32, SizeUnit)> {
    match unit {
        LengthValue::Px(v) => Some((*v, SizeUnit::Px)),
        LengthValue::Rem(v) => Some((*v, SizeUnit::Rem)),
        LengthValue::Em(v) => Some((*v, SizeUnit::Em)),
        _ => None,
    }
}

fn extract_raw_colors(property: &Property, strict_named: bool) -> Vec<String> {
    let mut out = Vec::new();
    if let Property::Unparsed(unparsed) = property {
        collect_colors_from_tokens(&unparsed.value.0, strict_named, &mut out);
        return out;
    }
    with_property_tokens(property, |tokens| {
        collect_colors_from_tokens(tokens, strict_named, &mut out);
    });
    out
}

fn collect_colors_from_tokens(tokens: &[TokenOrValue], strict_named: bool, out: &mut Vec<String>) {
    for token in tokens {
        match token {
            // A `var()` uses a design-system token; skip its arguments.
            TokenOrValue::Var(_) => {}
            TokenOrValue::Color(color) => {
                let rendered = css(color);
                if !rendered.is_empty() {
                    out.push(rendered);
                }
            }
            TokenOrValue::Token(Token::Hash(h) | Token::IDHash(h)) => {
                out.push(format!("#{h}"));
            }
            TokenOrValue::Function(function) => {
                let lower = function.name.to_ascii_lowercase();
                if matches!(
                    lower.as_str(),
                    "rgb" | "rgba" | "hsl" | "hsla" | "hwb" | "lab" | "lch" | "oklab" | "oklch"
                ) {
                    out.push(render_function(function));
                } else {
                    collect_colors_from_tokens(&function.arguments.0, false, out);
                }
            }
            TokenOrValue::Token(Token::Ident(word)) if strict_named => {
                let lower = word.to_ascii_lowercase();
                if !matches!(
                    lower.as_str(),
                    "transparent"
                        | "currentcolor"
                        | "inherit"
                        | "initial"
                        | "unset"
                        | "revert"
                        | "none"
                        | "auto"
                ) {
                    out.push(lower);
                }
            }
            _ => {}
        }
    }
}

fn extract_radii(
    property: &Property,
    definitions: &Definitions,
) -> Vec<(String, f32, RadiusUnit, Option<String>)> {
    let mut out = Vec::new();
    if let Property::Unparsed(unparsed) = property {
        collect_radii_from_tokens(&unparsed.value.0, definitions, true, None, &mut out);
        return out;
    }
    with_property_tokens(property, |tokens| {
        collect_radii_from_tokens(tokens, definitions, true, None, &mut out);
    });
    out
}

fn collect_radii_from_tokens(
    tokens: &[TokenOrValue],
    definitions: &Definitions,
    resolve_vars: bool,
    via: Option<&str>,
    out: &mut Vec<(String, f32, RadiusUnit, Option<String>)>,
) {
    for token in tokens {
        match token {
            TokenOrValue::Length(unit) => {
                let pair = match unit {
                    LengthValue::Px(v) => Some((*v, RadiusUnit::Px)),
                    LengthValue::Rem(v) => Some((*v, RadiusUnit::Rem)),
                    LengthValue::Em(v) => Some((*v, RadiusUnit::Em)),
                    _ => None,
                };
                if let Some((v, u)) = pair {
                    out.push((css(unit), v, u, via.map(str::to_owned)));
                }
            }
            TokenOrValue::Token(Token::Number { value, .. }) if value.abs() < 1e-4 => {
                out.push(("0".to_owned(), 0.0, RadiusUnit::Px, via.map(str::to_owned)));
            }
            TokenOrValue::Token(Token::Percentage {
                unit_value,
                int_value,
                ..
            }) => {
                let pct = unit_value * 100.0;
                let rendered = match int_value {
                    Some(exact) => format!("{exact}%"),
                    None => format!("{}%", number(pct)),
                };
                out.push((rendered, pct, RadiusUnit::Percent, via.map(str::to_owned)));
            }
            TokenOrValue::Token(Token::Dimension { value, unit, .. }) => {
                let u = match unit.to_ascii_lowercase().as_str() {
                    "px" => Some(RadiusUnit::Px),
                    "rem" => Some(RadiusUnit::Rem),
                    "em" => Some(RadiusUnit::Em),
                    _ => None,
                };
                if let Some(u) = u {
                    out.push((
                        format!("{}{}", number(*value), unit.to_ascii_lowercase()),
                        *value,
                        u,
                        via.map(str::to_owned),
                    ));
                }
            }
            TokenOrValue::Var(variable) if resolve_vars => {
                let name = variable.name.ident.as_ref();
                if let SlotResolution::Value(resolved) = resolve_slot(definitions, name) {
                    with_parsed_tokens(&resolved, |toks| {
                        collect_radii_from_tokens(toks, definitions, false, Some(name), out);
                    });
                }
            }
            _ => {}
        }
    }
}

fn extract_grid_fr_ratios(property: &Property, definitions: &Definitions) -> Vec<f32> {
    let mut out = Vec::new();
    if let Property::Unparsed(unparsed) = property {
        collect_fr_from_tokens(&unparsed.value.0, definitions, true, &mut out);
        return out;
    }
    with_property_tokens(property, |tokens| {
        collect_fr_from_tokens(tokens, definitions, true, &mut out);
    });
    out
}

fn collect_fr_from_tokens(
    tokens: &[TokenOrValue],
    definitions: &Definitions,
    resolve_vars: bool,
    out: &mut Vec<f32>,
) {
    for token in tokens {
        match token {
            TokenOrValue::Token(Token::Dimension { value, unit, .. })
                if unit.eq_ignore_ascii_case("fr") =>
            {
                out.push(*value);
            }
            TokenOrValue::Function(function) => {
                collect_fr_from_tokens(&function.arguments.0, definitions, resolve_vars, out);
            }
            TokenOrValue::Var(variable) if resolve_vars => {
                let name = variable.name.ident.as_ref();
                if let SlotResolution::Value(resolved) = resolve_slot(definitions, name) {
                    with_parsed_tokens(&resolved, |toks| {
                        collect_fr_from_tokens(toks, definitions, false, out);
                    });
                }
            }
            _ => {}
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
    // A resolved value names the reference it came through, so the row
    // reads at the site that must change; a written value names itself.
    let text = match &candidate.via {
        Some(name) => format!(
            "{} var({name}) resolves to {}, which is not in {allowed}",
            candidate.property, candidate.value
        ),
        None => format!(
            "{} {} is not in {allowed}",
            candidate.property, candidate.value
        ),
    };
    SlotFinding {
        truss,
        finding: Finding {
            file: Some(file.to_owned()),
            line,
            text,
            module: None,
            key: Some(format!("{} {}:{}", file, candidate.property, candidate.key)),
        },
    }
}

/// One finding per distinct slot, however often a declaration wrote it: a
/// written value is one slot, and a resolved value is one per reference.
fn dedupe(candidates: Vec<Candidate>) -> Vec<Candidate> {
    let mut seen = std::collections::BTreeSet::new();
    let mut kept = Vec::new();
    for candidate in candidates {
        let id = (candidate.property, candidate.key.clone());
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
            candidates.push(judged(
                property,
                css(unit),
                value.map(|(value, unit)| Numeric::Size(*value, unit)),
            ));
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
        FontWeight::Absolute(AbsoluteFontWeight::Weight(value)) => {
            judged(property, number(*value), Some(Numeric::Weight(*value)))
        }
        FontWeight::Absolute(AbsoluteFontWeight::Normal) => {
            judged(property, "400".to_owned(), Some(Numeric::Weight(400.0)))
        }
        FontWeight::Absolute(AbsoluteFontWeight::Bold) => {
            judged(property, "700".to_owned(), Some(Numeric::Weight(700.0)))
        }
        FontWeight::Bolder => off(property, "bolder".to_owned()),
        FontWeight::Lighter => off(property, "lighter".to_owned()),
    };
    candidates.push(candidate);
}

/// The positional `font` shorthand grammar over a `var()`-bearing token
/// list: optional style, variant, stretch and weight prefixes, then the size
/// slot, then an optional `/` line height, then the family. A slot's
/// `var()` resolves through the tree's definitions first — its fallback is
/// dead code then — and a name no stylesheet values reads its written
/// single-value fallback; a slot neither answers leaves unverifiable and
/// passes silently.
fn font_slot_candidates<'i>(
    tokens: &[TokenOrValue<'i>],
    definitions: &Definitions,
    candidates: &mut Vec<Candidate>,
) {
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
                // A `/` after the variable marks the size slot; before one,
                // the grammar only allows style, variant, stretch or weight
                // prefixes, which is what the slot is judged as.
                let size_slot = matches!(
                    slots.get(index),
                    Some(TokenOrValue::Token(Token::Delim('/')))
                );
                let property = if size_slot {
                    "font-size"
                } else {
                    "font-weight"
                };
                let judged = match resolve_slot(definitions, variable.name.ident.as_ref()) {
                    // The value the name resolves to judges first; the
                    // reference's fallback is dead code.
                    SlotResolution::Value(text) => {
                        resolved_candidate(&text, variable.name.ident.as_ref(), property)
                    }
                    // A defined value that never becomes one readable value
                    // leaves the slot unverifiable, fallback dead.
                    SlotResolution::Opaque => None,
                    // No stylesheet values the name: a written fallback
                    // stands for the slot, as it always has.
                    SlotResolution::Missing => slot_value(variable, size_slot),
                };
                match judged {
                    Some(candidate) => candidates.push(candidate),
                    // The slot could be a prefix (style, stretch, variant)
                    // or an unverifiable size or weight; read on.
                    None => continue,
                }
                if size_slot {
                    // The `/` starts the line height and the family follows
                    // it; the scan stops either way.
                    break;
                }
                // A judged weight prefix leaves the size slot ahead.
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
    definitions: &Definitions,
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
            TokenOrValue::Var(variable) => var_slot(definitions, variable, property),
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

/// What one `var()` slot's name yields from the tree's definitions.
enum SlotResolution {
    /// The name resolves to one fully substituted value; the reference's
    /// own fallback is dead code.
    Value(String),
    /// The name is defined tree-wide, but its value never becomes one
    /// readable value: a chain that breaks, a cycle, a conflict, or a
    /// value of several tokens. The slot passes silently and its
    /// fallback is dead.
    Opaque,
    /// No stylesheet defines the name's value anywhere in the tree, so a
    /// single-value fallback on the reference stands for the slot, as it
    /// always has.
    Missing,
}

fn resolve_slot(definitions: &Definitions, name: &str) -> SlotResolution {
    match definitions.resolve(name) {
        Some(text) => SlotResolution::Value(text),
        None if definitions.defined(name) => SlotResolution::Opaque,
        None => SlotResolution::Missing,
    }
}

/// Reads one `var()` slot of a longhand: what the name resolves to judges
/// first, a defined-but-unreadable value leaves the slot silent, and a name
/// no stylesheet values judges the written fallback, as it always has.
fn var_slot<'i>(
    definitions: &Definitions,
    variable: &Variable<'i>,
    property: &'static str,
) -> Option<Candidate> {
    match resolve_slot(definitions, variable.name.ident.as_ref()) {
        SlotResolution::Value(text) => {
            resolved_candidate(&text, variable.name.ident.as_ref(), property)
        }
        SlotResolution::Opaque => None,
        SlotResolution::Missing => slot_value(variable, property == "font-size"),
    }
}

/// Judges one resolved value for a slot exactly as a static value is
/// judged: the value text is parsed as the slot's property, and the typed
/// result decides scale or set membership. A value the parser rejects —
/// several tokens, a keyword the slot cannot take — leaves the slot
/// unverifiable.
fn resolved_candidate(text: &str, name: &str, property: &'static str) -> Option<Candidate> {
    let mut candidate = judged_value(text, property)?;
    // The key names the reference the slot wrote, so it stays stable while
    // the definition's value changes; the finding site is this slot.
    candidate.key = format!("var({name})");
    candidate.via = Some(name.to_owned());
    Some(candidate)
}

fn judged_value(text: &str, property: &'static str) -> Option<Candidate> {
    let property_id = match property {
        "font-size" => PropertyId::FontSize,
        _ => PropertyId::FontWeight,
    };
    let typed = Property::parse_string(property_id, text, ParserOptions::default()).ok()?;
    let mut slots = Vec::new();
    match typed {
        Property::FontSize(size) if property == "font-size" => size_candidates(&size, &mut slots),
        Property::FontWeight(weight) if property == "font-weight" => {
            weight_candidates(&weight, &mut slots)
        }
        _ => return None,
    }
    slots.into_iter().next()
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
        "normal" => Some(judged(
            "font-weight",
            "400".to_owned(),
            Some(Numeric::Weight(400.0)),
        )),
        _ => weight_word(word),
    }
}

fn weight_word(word: &str) -> Option<Candidate> {
    match word.to_ascii_lowercase().as_str() {
        "bold" => Some(judged(
            "font-weight",
            "700".to_owned(),
            Some(Numeric::Weight(700.0)),
        )),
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
    judged("font-weight", number(value), Some(Numeric::Weight(value)))
}

fn size_length(unit: &LengthValue) -> Candidate {
    let value = match unit {
        LengthValue::Px(value) => Some((*value, SizeUnit::Px)),
        LengthValue::Rem(value) => Some((*value, SizeUnit::Rem)),
        LengthValue::Em(value) => Some((*value, SizeUnit::Em)),
        _ => None,
    };
    judged(
        "font-size",
        css(unit),
        value.map(|(value, unit)| Numeric::Size(value, unit)),
    )
}

fn size_dimension(value: f32, unit: &str) -> Candidate {
    let unit = unit.to_ascii_lowercase();
    let numeric = match unit.as_str() {
        "px" => Some(Numeric::Size(value, SizeUnit::Px)),
        "rem" => Some(Numeric::Size(value, SizeUnit::Rem)),
        "em" => Some(Numeric::Size(value, SizeUnit::Em)),
        _ => None,
    };
    judged("font-size", format!("{}{unit}", number(value)), numeric)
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
            key: text.clone(),
            via: None,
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

    /// Scans a tree of sheets, the way the checks run over an audit root:
    /// definitions from every sheet are in scope for every slot.
    fn sheets_scanned(sources: &[(&str, &str)], config: &Config) -> Vec<Finding> {
        let sheets: Vec<(String, String)> = sources
            .iter()
            .map(|(file, source)| ((*file).to_owned(), (*source).to_owned()))
            .collect();
        scan_tree(&sheets, config)
            .unwrap()
            .into_iter()
            .map(|slot| slot.finding)
            .collect()
    }

    fn scanned(source: &str, config: &Config) -> Vec<Finding> {
        sheets_scanned(&[("site.css", source)], config)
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
    fn a_var_slot_resolves_to_its_own_sheet_s_definition() {
        let findings = scanned(
            ":root {
  --scale-display: 21px;
}

.title {
  font-size: var(--scale-display);
}
",
            &config(SCALE),
        );
        // The row names the value that judged, at the referencing rule's
        // line; the key names the reference, not the value.
        assert_eq!(
            rows(&findings),
            [
                "font-size var(--scale-display) resolves to 21px, which is not in the declared type scale"
            ]
        );
        assert_eq!(findings[0].line, 5);
        assert_eq!(findings[0].file.as_deref(), Some("site.css"));
        assert_eq!(keys(&findings), ["site.css font-size:var(--scale-display)"]);
        // An on-scale definition passes at every site that names it.
        let findings = scanned(
            ":root {
  --scale-body: 1rem;
}

.title {
  font-size: var(--scale-body);
}
",
            &config(SCALE),
        );
        assert!(findings.is_empty());
    }

    #[test]
    fn a_var_slot_resolves_to_a_definition_in_another_file() {
        let findings = sheets_scanned(
            &[
                (
                    "styles/tokens.css",
                    ":root {\n  --scale-display: 21px;\n}\n",
                ),
                (
                    "src/card.astro",
                    ".display {\n  font-size: var(--scale-display);\n}\n",
                ),
            ],
            &config(SCALE),
        );
        assert_eq!(
            rows(&findings),
            [
                "font-size var(--scale-display) resolves to 21px, which is not in the declared type scale"
            ]
        );
        // The finding stands at the referencing rule, in the file that
        // references the token, not where the token is defined.
        assert_eq!(findings[0].file.as_deref(), Some("src/card.astro"));
        assert_eq!(findings[0].line, 1);
        assert_eq!(
            keys(&findings),
            ["src/card.astro font-size:var(--scale-display)"]
        );
    }

    #[test]
    fn resolved_shorthand_slots_are_judged_through_the_positional_grammar() {
        let findings = scanned(
            ":root {
  --scale-label: 21px;
  --mono: monospace;
}

.card {
  font: 550 var(--scale-label)/1.5 var(--mono);
}
",
            &config(SCALE),
        );
        assert_eq!(
            rows(&findings),
            [
                "font-size var(--scale-label) resolves to 21px, which is not in the declared type scale",
                "font-weight 550 is not in the declared weight set",
            ]
        );
        // The size slot's key names its reference; the written weight
        // still keys by its value.
        assert_eq!(
            keys(&findings),
            [
                "site.css font-size:var(--scale-label)",
                "site.css font-weight:550"
            ]
        );
    }

    #[test]
    fn a_chain_of_definitions_resolves_to_the_tokens_it_ends_in() {
        let findings = scanned(
            ":root {
  --scale-display: var(--scale-base);
  --scale-base: 23px;
}

.title {
  font-size: var(--scale-display);
}
",
            &config(SCALE),
        );
        assert_eq!(
            rows(&findings),
            [
                "font-size var(--scale-display) resolves to 23px, which is not in the declared type scale"
            ]
        );
        // The key names the reference the slot wrote, not the chain's end.
        assert_eq!(keys(&findings), ["site.css font-size:var(--scale-display)"]);
    }

    #[test]
    fn a_cycle_passes_silently_and_returns() {
        let findings = scanned(
            ":root {
  --a: var(--b);
  --b: var(--a);
  --c: var(--c);
}

.title {
  font-size: var(--a);
}

.body {
  font-weight: var(--c);
}
",
            &config(SCALE),
        );
        assert!(findings.is_empty());
    }

    #[test]
    fn a_chain_resolves_to_the_depth_cap_and_no_further() {
        let chained = |links: usize| -> String {
            let mut source = String::from(":root {\n");
            for step in 1..links {
                source.push_str(&format!("  --d{step}: var(--d{});\n", step + 1));
            }
            source.push_str(&format!(
                "  --d{links}: 21px;\n}}\n\n.title {{\n  font-size: var(--d1);\n}}\n"
            ));
            source
        };
        // Eight substitutions are the cap: nine links still resolve.
        let findings = sheets_scanned(&[("site.css", &chained(9))], &config(SCALE));
        assert_eq!(findings.len(), 1);
        let findings = sheets_scanned(&[("site.css", &chained(10))], &config(SCALE));
        assert!(findings.is_empty());
    }

    #[test]
    fn a_fallback_is_dead_once_the_name_resolves() {
        // The fallback names an off-scale size the resolved value never uses.
        let findings = scanned(
            ":root {
  --scale-body: 16px;
}

.title {
  font-size: var(--scale-body, 21px);
}
",
            &config(SCALE),
        );
        assert!(findings.is_empty());
        // The same slot with a resolved off-scale value reports that value.
        let findings = scanned(
            ":root {
  --scale-body: 21px;
}

.title {
  font-size: var(--scale-body, 16px);
}
",
            &config(SCALE),
        );
        assert_eq!(
            rows(&findings),
            [
                "font-size var(--scale-body) resolves to 21px, which is not in the declared type scale"
            ]
        );
    }

    #[test]
    fn a_defined_value_that_never_becomes_one_size_stays_silent() {
        // A chain that breaks, a value of several tokens, and a value the
        // size slot cannot parse all leave the slot unverifiable — the
        // written fallbacks included: only an undefined name reads one.
        let findings = scanned(
            ":root {
  --broken: var(--missing);
  --two: 21px 19px;
  --word: red;
}

.a { font-size: var(--broken, 21px); }
.b { font-size: var(--two, 21px); }
.c { font-size: var(--word, 21px); }
",
            &config(SCALE),
        );
        assert!(findings.is_empty());
    }

    #[test]
    fn a_name_two_sheets_define_differently_has_no_single_value() {
        let findings = sheets_scanned(
            &[
                ("styles/a.css", ":root {\n  --scale-display: 21px;\n}\n"),
                ("styles/b.css", ":root {\n  --scale-display: 23px;\n}\n"),
                (
                    "site.css",
                    ".title {\n  font-size: var(--scale-display, 19px);\n}\n",
                ),
            ],
            &config(SCALE),
        );
        assert!(findings.is_empty());
    }

    #[test]
    fn a_script_definition_carries_no_value_and_a_template_never_resolves() {
        // TypeScript and JavaScript definitions are name-only: the value
        // they carry is not readable, so a slot stays on its fallback, and
        // a name built from parts is never in the map at all.
        let script = crate::js::token_facts(
            "export const theme = { '--scale-display': '21px' };\nexport const built = `--fs-${n}`;\n",
            "src/theme.ts",
        )
        .unwrap();
        assert!(script.values.is_empty());
        assert!(script.definitions.contains("--scale-display"));
        let findings = scanned(
            ".a { font-size: var(--scale-display, 21px); }\n.b { font-size: var(--fs-1, 21px); }\n",
            &config(SCALE),
        );
        assert_eq!(
            rows(&findings),
            [
                "font-size 21px is not in the declared type scale",
                "font-size 21px is not in the declared type scale",
            ]
        );
        // The rows' keys prove the values came from the written fallbacks,
        // not from the script's unreadable one; the template-built name
        // judges its fallback like any undefined one.
        assert_eq!(keys(&findings), ["site.css font-size:21px"; 2]);
    }

    #[test]
    fn the_resolved_key_is_stable_while_the_definition_changes() {
        let key = |definition: &str| {
            let source = format!(
                ":root {{\n  --scale-display: {definition};\n}}\n\n.title {{\n  font-size: var(--scale-display);\n}}\n"
            );
            let findings = sheets_scanned(&[("site.css", &source)], &config(SCALE));
            assert_eq!(findings.len(), 1, "{definition}");
            findings[0].key.clone().unwrap()
        };
        // The definition moving 23px to 25px keeps the violation's key;
        // fixing it would shrink the row away entirely.
        assert_eq!(key("23px"), key("25px"));
    }

    #[test]
    fn a_resolved_constant_calc_is_judged_by_its_value() {
        let findings = scanned(
            ":root {
  --scale-display: calc(12px + 5px);
}

.title {
  font-size: var(--scale-display);
}
",
            &config(SCALE),
        );
        assert_eq!(
            rows(&findings),
            [
                "font-size var(--scale-display) resolves to 17px, which is not in the declared type scale"
            ]
        );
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
        let error = scan_tree(
            &[("site.css".to_owned(), ".a { font-size".to_owned())],
            &config(SCALE),
        )
        .unwrap_err();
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
    fn a_definition_collects_its_value_for_resolution() {
        let facts = sheet_facts(
            ":root {
  --scale-body: 1rem;
  --scale-label: var(--scale-body);
}
",
        );
        // The value as the sheet writes it, and a var-carrying value stays
        // symbolic: the chain resolves later, through the tree's map.
        assert_eq!(
            facts.values.get("--scale-body").map(String::as_str),
            Some("1rem")
        );
        assert_eq!(
            facts.values.get("--scale-label").map(String::as_str),
            Some("var(--scale-body)")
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
