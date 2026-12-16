//! The `css.a11y` checks that read style rules without configuration:
//! `css.a11y.focus-visible` and `css.a11y.reduced-motion`. Both work on the
//! rules view in `rules.rs` and match selectors as canonical text, which is
//! precise where a selector is written the same way twice and silent where
//! two different selectors happen to match the same element. The matching
//! rules are stated on each check and in docs/web-and-css.md.

use crate::catalog::Truss;
use crate::contrast::{self, Definition, Definitions};
use crate::css::SlotFinding;
use crate::rules::{self, Rule};
use overtruss_core::catalog::Finding;
use std::collections::HashSet;

/// Reads every sheet's rules in path order and runs both checks.
pub fn scan(sheets: &[(String, String)], themes: &[String]) -> Result<Vec<SlotFinding>, String> {
    let mut all = Vec::new();
    for (file, source) in sheets {
        all.extend(rules::read(source, file)?);
    }
    Ok(scan_rules(&all, themes))
}

pub fn scan_rules(all: &[Rule], themes: &[String]) -> Vec<SlotFinding> {
    let mut findings = focus_visible(all);
    findings.extend(reduced_motion(all, themes));
    findings.sort_by(|a, b| {
        (&a.finding.file, a.finding.line, &a.finding.text).cmp(&(
            &b.finding.file,
            b.finding.line,
            &b.finding.text,
        ))
    });
    findings
}

fn finding(truss: Truss, rule: &Rule, message: String) -> SlotFinding {
    SlotFinding {
        truss,
        finding: Finding {
            file: Some(rule.file.clone()),
            line: rule.line,
            text: format!("{}:{} {message}", rule.file, rule.line),
            module: None,
            key: None,
        },
    }
}

// ---------------------------------------------------------------- selectors

/// A selector split into the part that identifies what it styles and the
/// focus states it names on its subject (its last compound selector).
#[derive(Debug, PartialEq)]
struct Selector {
    /// The selector with the focus pseudo-classes taken off its subject,
    /// and `*` for a subject left bare.
    remainder: String,
    /// The subject names `:focus` or `:focus-within`.
    focus: bool,
    /// The subject names `:focus-visible`.
    focus_visible: bool,
    /// The subject excludes keyboard focus with `:not(:focus-visible)`.
    mouse_only: bool,
    /// The subject is, or can only match, an interactive element.
    interactive: bool,
    /// The subject styles a pseudo-element.
    pseudo_element: bool,
}

/// The subject compound: the text after the last top-level combinator.
fn split_subject(selector: &str) -> (&str, &str) {
    let mut depth = 0usize;
    let mut cut = 0usize;
    let bytes = selector.as_bytes();
    for (index, byte) in bytes.iter().enumerate() {
        match byte {
            b'(' | b'[' => depth += 1,
            b')' | b']' => depth = depth.saturating_sub(1),
            b' ' | b'>' | b'+' | b'~' if depth == 0 => cut = index + 1,
            _ => {}
        }
    }
    selector.split_at(cut)
}

/// Removes every `:name` pseudo-class that is not a longer name and returns
/// whether one was there.
fn take_pseudo(compound: &mut String, name: &str) -> bool {
    let pattern = format!(":{name}");
    let mut found = false;
    let mut from = 0;
    while let Some(at) = compound[from..].find(&pattern) {
        let start = from + at;
        let end = start + pattern.len();
        let next = compound[end..].chars().next();
        let longer = next.is_some_and(|c| c.is_ascii_alphanumeric() || c == '-' || c == '_');
        let pseudo_element = start > 0 && compound[..start].ends_with(':');
        if longer || pseudo_element {
            from = end;
            continue;
        }
        compound.replace_range(start..end, "");
        found = true;
        from = start;
    }
    found
}

const INTERACTIVE_TYPES: &[&str] = &["a", "button", "input", "select", "textarea", "summary"];

fn parse_selector(selector: &str) -> Selector {
    let selector = selector.trim();
    let (prefix, subject) = split_subject(selector);
    let mut compound = subject.to_owned();
    let mouse_only = compound.contains(":not(:focus-visible)");
    compound = compound.replace(":not(:focus-visible)", "");
    let focus_visible = take_pseudo(&mut compound, "focus-visible");
    let within = take_pseudo(&mut compound, "focus-within");
    let plain = take_pseudo(&mut compound, "focus");
    let pseudo_element = compound.contains("::");
    let leading: String = compound
        .chars()
        .take_while(|c| c.is_ascii_alphanumeric() || *c == '-')
        .collect();
    let universal = compound.is_empty() || compound.starts_with('*');
    let interactive_attribute = compound.contains("[href")
        || compound.contains("[tabindex")
        || [
            "button", "link", "checkbox", "menuitem", "tab", "switch", "radio", "option",
        ]
        .iter()
        .any(|role| {
            compound.contains(&format!("[role=\"{role}\""))
                || compound.contains(&format!("[role={role}"))
        });
    let interactive = INTERACTIVE_TYPES.contains(&leading.as_str())
        || interactive_attribute
        || (universal && !pseudo_element);
    let bare = if compound.is_empty() {
        "*"
    } else {
        compound.as_str()
    };
    Selector {
        remainder: format!("{prefix}{bare}"),
        focus: within || plain,
        focus_visible,
        mouse_only,
        interactive,
        pseudo_element,
    }
}

// -------------------------------------------------------------- focus-visible

/// Outline state after a block's declarations, applied in order.
#[derive(Default)]
struct Outline {
    /// `Some(true)` once the style is set to none or hidden, `Some(false)`
    /// once it is set to a drawn style, `None` while it is the default,
    /// which is none.
    style_none: Option<bool>,
    width_zero: bool,
}

impl Outline {
    fn of(rule: &Rule) -> Outline {
        let mut outline = Outline::default();
        for declaration in &rule.declarations {
            match declaration.name.as_str() {
                "outline" => {
                    let tokens: Vec<&str> = declaration.value.split_whitespace().collect();
                    let style = tokens.iter().find(|token| {
                        matches!(
                            **token,
                            "none"
                                | "hidden"
                                | "auto"
                                | "solid"
                                | "dotted"
                                | "dashed"
                                | "double"
                                | "groove"
                                | "ridge"
                                | "inset"
                                | "outset"
                        )
                    });
                    outline.style_none = Some(matches!(style, None | Some(&"none" | &"hidden")));
                    outline.width_zero = tokens.iter().any(|token| is_zero_length(token));
                }
                "outline-style" => {
                    outline.style_none =
                        Some(matches!(declaration.value.as_str(), "none" | "hidden"));
                }
                "outline-width" => outline.width_zero = is_zero_length(declaration.value.trim()),
                _ => {}
            }
        }
        outline
    }

    /// The outline does not draw: its style is none or its width is zero.
    fn removed(&self) -> bool {
        self.style_none == Some(true) || self.width_zero
    }

    /// The outline draws: a drawn style and a width that is not zero.
    fn drawn(&self) -> bool {
        self.style_none == Some(false) && !self.width_zero
    }
}

fn is_zero_length(token: &str) -> bool {
    let number: String = token
        .chars()
        .take_while(|c| c.is_ascii_digit() || *c == '.')
        .collect();
    !number.is_empty()
        && number.parse::<f64>().is_ok_and(|value| value == 0.0)
        && token[number.len()..]
            .chars()
            .all(|c| c.is_ascii_alphabetic() || c == '%')
}

/// The rule draws an indicator of its own: an outline, or a `box-shadow`
/// that is not `none`.
fn draws_indicator(rule: &Rule) -> bool {
    Outline::of(rule).drawn()
        || rule
            .declared("box-shadow")
            .is_some_and(|value| value != "none")
}

/// `css.a11y.focus-visible`.
///
/// A rule *removes* the focus indicator when it sets an outline to none or
/// zero width and one of its selectors names a focus state (`:focus`,
/// `:focus-within`, `:focus-visible`) on its subject, or styles an
/// interactive subject: `a`, `button`, `input`, `select`, `textarea`,
/// `summary`, `*`, or a subject with `[href]`, `[tabindex]` or an
/// interactive `[role]`. A selector that excludes keyboard focus with
/// `:not(:focus-visible)` does not remove it. A class alone is not known to
/// be interactive, so `.card { outline: none }` is not read as a removal.
///
/// The removal is *covered* when its own declarations draw an indicator
/// (a `box-shadow` other than `none`, or a drawn outline), or when another
/// rule has a selector with `:focus-visible` on its subject whose remainder
/// equals the removal's remainder, and that rule draws an indicator. The
/// remainder is the selector with the focus pseudo-classes taken off its
/// subject, so `.btn:focus` and `.btn:focus-visible` match, and a global
/// `:focus-visible` rule covers only a removal on a bare `:focus`. A less
/// specific replacement does not cover a more specific removal, because the
/// removal outranks it. Both rules are matched whatever `@media` they sit
/// in.
fn focus_visible(all: &[Rule]) -> Vec<SlotFinding> {
    let mut replacements: Vec<String> = Vec::new();
    for rule in all {
        if !draws_indicator(rule) {
            continue;
        }
        for selector in &rule.selectors {
            let parsed = parse_selector(selector);
            if parsed.focus_visible {
                replacements.push(parsed.remainder);
            }
        }
    }
    let mut findings = Vec::new();
    for rule in all {
        if !Outline::of(rule).removed() {
            continue;
        }
        let covered_here = rule
            .declared("box-shadow")
            .is_some_and(|value| value != "none");
        for selector in &rule.selectors {
            let parsed = parse_selector(selector);
            let focus_state = parsed.focus || parsed.focus_visible;
            let applies =
                !parsed.mouse_only && !parsed.pseudo_element && (focus_state || parsed.interactive);
            if applies && !covered_here && !replacements.contains(&parsed.remainder) {
                findings.push(finding(
                    Truss::FocusVisible,
                    rule,
                    format!(
                        "{selector} removes the focus outline and no :focus-visible rule draws one for {}",
                        parsed.remainder
                    ),
                ));
            }
        }
    }
    findings
}

// -------------------------------------------------------------- reduced-motion

/// The motion preference a rule applies under.
#[derive(Clone, Copy, PartialEq, Eq, Debug)]
enum Setting {
    Always,
    Reduce,
    Free,
}

fn setting(rule: &Rule) -> Setting {
    let mut found = Setting::Always;
    for condition in &rule.conditions {
        if !condition.contains("prefers-reduced-motion") {
            continue;
        }
        let negated = condition.contains("not ");
        found = match (
            condition.contains("no-preference"),
            condition.contains("reduce"),
            negated,
        ) {
            (true, _, false) | (_, true, true) => Setting::Free,
            (_, true, false) | (true, _, true) => Setting::Reduce,
            _ => found,
        };
    }
    found
}

#[derive(Clone, Copy, PartialEq, Eq, Debug)]
enum Kind {
    Animation,
    Transition,
}

impl Kind {
    fn word(self) -> &'static str {
        match self {
            Kind::Animation => "animation",
            Kind::Transition => "transition",
        }
    }
}

/// How long a rule's declarations of one kind run for, once the cascade
/// inside the rule is applied.
#[derive(Debug, PartialEq)]
enum Motion {
    /// The rule does not declare this kind.
    Undeclared,
    /// The rule declares it and nothing runs longer than a millisecond.
    Still,
    /// The longest duration in milliseconds.
    Runs(f64),
    /// A duration written through `var()` or another form that is not read.
    Unknown,
}

/// The longest a motion may last and still be treated as no motion: the
/// conventional `0.01ms` reset keeps events firing and must pass.
const STILL_MS: f64 = 1.0;

fn time_ms(token: &str) -> Option<f64> {
    let (number, scale) = if let Some(number) = token.strip_suffix("ms") {
        (number, 1.0)
    } else {
        (token.strip_suffix('s')?, 1000.0)
    };
    number.parse::<f64>().ok().map(|value| value * scale)
}

/// Splits on commas that are not inside parentheses.
fn split_layers(value: &str) -> Vec<&str> {
    let mut layers = Vec::new();
    let mut depth = 0usize;
    let mut start = 0;
    for (index, byte) in value.bytes().enumerate() {
        match byte {
            b'(' => depth += 1,
            b')' => depth = depth.saturating_sub(1),
            b',' if depth == 0 => {
                layers.push(value[start..index].trim());
                start = index + 1;
            }
            _ => {}
        }
    }
    layers.push(value[start..].trim());
    layers
}

fn motion_of(rule: &Rule, kind: Kind, zeroed: &Tokens) -> Motion {
    let shorthand = kind.word();
    let duration = format!("{shorthand}-duration");
    let none_name = match kind {
        Kind::Animation => "animation-name",
        Kind::Transition => "transition-property",
    };
    let mut declared = false;
    let mut longest: Option<f64> = None;
    let mut unknown = false;
    let mut all_none = false;
    for declaration in &rule.declarations {
        let value = declaration.value.as_str();
        if declaration.name == shorthand {
            declared = true;
            all_none = false;
            (longest, unknown) = judge(value, zeroed, 0);
        } else if declaration.name == duration {
            declared = true;
            longest = None;
            unknown = false;
            for item in split_layers(value) {
                match time_ms(item) {
                    Some(ms) => longest = Some(longest.map_or(ms, |current: f64| current.max(ms))),
                    None if var_name(item).is_some_and(|name| zeroed.contains(name)) => {
                        longest = Some(longest.unwrap_or(0.0));
                    }
                    None => unknown = true,
                }
            }
        } else if declaration.name == none_name {
            declared = true;
            all_none = split_layers(value).iter().all(|item| *item == "none");
        }
    }
    if !declared {
        return Motion::Undeclared;
    }
    if all_none {
        return Motion::Still;
    }
    if unknown {
        return Motion::Unknown;
    }
    match longest {
        Some(ms) if ms > STILL_MS => Motion::Runs(ms),
        _ => Motion::Still,
    }
}

/// Splits a layer on whitespace outside parentheses.
fn split_tokens(layer: &str) -> Vec<&str> {
    let mut tokens = Vec::new();
    let mut depth = 0usize;
    let mut start = None;
    for (index, byte) in layer.bytes().enumerate() {
        match byte {
            b'(' => depth += 1,
            b')' => depth = depth.saturating_sub(1),
            _ => {}
        }
        let space = byte.is_ascii_whitespace() && depth == 0;
        match (start, space) {
            (None, false) => start = Some(index),
            (Some(from), true) => {
                tokens.push(&layer[from..index]);
                start = None;
            }
            _ => {}
        }
    }
    if let Some(from) = start {
        tokens.push(&layer[from..]);
    }
    tokens
}

/// The name of the first custom property a token reads: `--x` in
/// `var(--x)`, `var(--x, 1s)` and `calc(var(--x) * 2)`.
fn var_name(token: &str) -> Option<&str> {
    let inner = &token[token.find("var(")? + 4..];
    let end = inner.find([',', ')'])?;
    let name = inner[..end].trim();
    name.starts_with("--").then_some(name)
}

/// A duration in milliseconds: a time, a bare `0`, or a `calc()` of a time
/// times a number.
fn duration_ms(text: &str) -> Option<f64> {
    let text = text.trim();
    if text == "0" {
        return Some(0.0);
    }
    let inner = text
        .strip_prefix("calc(")
        .and_then(|rest| rest.strip_suffix(')'))
        .unwrap_or(text)
        .trim();
    if let Some((left, right)) = inner.split_once('*') {
        let (left, right) = (left.trim(), right.trim());
        return match (
            duration_ms(left),
            duration_ms(right),
            left.parse::<f64>(),
            right.parse::<f64>(),
        ) {
            (Some(time), _, _, Ok(factor)) | (_, Some(time), Ok(factor), _) => Some(time * factor),
            _ => None,
        };
    }
    time_ms(inner)
}

/// What the root rules say about custom properties: the ones set to a
/// millisecond or less under reduce, and the definitions the whole-value
/// substitution reads.
struct Tokens {
    zeroed: HashSet<String>,
    reduce: Definitions,
    base: Definitions,
}

impl Tokens {
    fn contains(&self, name: &str) -> bool {
        self.zeroed.contains(name)
    }
}

/// The longest duration of a shorthand value in milliseconds, and whether
/// some duration could not be read. A layer is judged by its literal time,
/// else by a token zeroed under reduce. A layer that is one `var(--t)` is
/// replaced by the definition of `--t`, which is judged the same way, to a
/// depth of eight, which also ends a cycle; `--t` redefined under reduce to
/// durations of a millisecond or less, or to `none`, is not motion.
fn judge(value: &str, tokens: &Tokens, depth: usize) -> (Option<f64>, bool) {
    let mut longest: Option<f64> = None;
    let mut unknown = false;
    let mut take = |ms: f64| longest = Some(longest.map_or(ms, |current: f64| current.max(ms)));
    for layer in split_layers(value) {
        let words = split_tokens(layer);
        if words == ["none"] {
            continue;
        }
        if let Some(ms) = words.iter().find_map(|word| time_ms(word)) {
            take(ms);
        } else if words
            .iter()
            .any(|word| var_name(word).is_some_and(|name| tokens.contains(name)))
        {
            take(0.0);
        } else if let [word] = words.as_slice()
            && word.starts_with("var(")
            && let Some(name) = var_name(word)
        {
            let redefined = tokens
                .reduce
                .get(name)
                .map(|d| judge(&d.value, tokens, depth + 1));
            let resolved = redefined.or_else(|| {
                tokens
                    .base
                    .get(name)
                    .filter(|_| depth < 8)
                    .map(|d| judge(&d.value, tokens, depth + 1))
            });
            match resolved {
                Some((found, open)) if depth < 8 => {
                    if let Some(ms) = found {
                        take(ms);
                    }
                    unknown |= open;
                }
                _ => unknown = true,
            }
        } else if layer.contains("var(") {
            unknown = true;
        }
    }
    (longest, unknown)
}

/// The custom properties a `prefers-reduced-motion: reduce` rule on a root
/// selector sets to a duration of a millisecond or less, so a transition or
/// animation that reads one is neutralized. A root selector is `:root`,
/// `html` or a `contrast-themes` selector. The value follows `var()` chains
/// through the reduce definitions first and then the unconditional root
/// definitions, with fallbacks.
fn zeroed_tokens(all: &[Rule], themes: &[String]) -> Tokens {
    let mut roots = vec![":root".to_owned(), "html".to_owned()];
    roots.extend(themes.iter().map(|theme| contrast::normalize(theme)));
    let mut reduce = Definitions::new();
    let mut base = Definitions::new();
    for rule in all {
        if !rule
            .selectors
            .iter()
            .any(|selector| roots.contains(&contrast::normalize(selector)))
        {
            continue;
        }
        let target = match setting(rule) {
            Setting::Reduce => &mut reduce,
            Setting::Always if rule.conditions.is_empty() => &mut base,
            _ => continue,
        };
        for declaration in &rule.declarations {
            if declaration.name.starts_with("--") {
                target.insert(
                    declaration.name.clone(),
                    Definition {
                        value: declaration.value.clone(),
                        file: rule.file.clone(),
                        line: rule.line,
                    },
                );
            }
        }
    }
    let zeroed = reduce
        .iter()
        .filter(|(_, definition)| {
            contrast::substitute(&definition.value, &reduce, &base, 0)
                .ok()
                .and_then(|text| duration_ms(&text))
                .is_some_and(|ms| ms <= STILL_MS)
        })
        .map(|(name, _)| name.clone())
        .collect();
    Tokens {
        zeroed,
        reduce,
        base,
    }
}

/// Whether a neutralizing selector covers a motion selector: the same
/// text, or a universal subject (`*`, `*::before`, `*::after`) with the
/// same pseudo-element, optionally under `html`, `:root` or `body`.
fn covers(neutralizer: &str, selector: &str) -> bool {
    if neutralizer == selector {
        return true;
    }
    let (prefix, subject) = split_subject(neutralizer);
    let scope = prefix.trim();
    if !matches!(scope, "" | "html" | ":root" | "body") {
        return false;
    }
    let Some(pseudo) = subject.strip_prefix('*') else {
        return false;
    };
    let (_, target) = split_subject(selector);
    match target.find("::") {
        Some(at) => &target[at..] == pseudo,
        None => pseudo.is_empty(),
    }
}

/// `css.a11y.reduced-motion`.
///
/// A rule is *motion* of a kind (`animation` or `transition`) when it
/// declares it with a duration above one millisecond, or with a duration
/// written through `var()`, which is not read statically and so counts. A
/// rule that sets `animation: none`, `animation-name: none`,
/// `transition: none` or `transition-property: none`, or a duration of one
/// millisecond or less, is not motion; the conventional `0.01ms` reset is
/// therefore a neutralizer. Motion in a rule under
/// `@media (prefers-reduced-motion: no-preference)`, or under a negation of
/// `reduce`, is exempt, and so is a declaration under `reduce`, which is
/// the author's own reduced-motion design.
///
/// The motion is *neutralized* when a rule under
/// `@media (prefers-reduced-motion: reduce)` declares the same kind without
/// motion and has a selector that covers the motion rule's selector: the
/// same selector text, or a universal subject with the same pseudo-element
/// such as `*`, `*::before` or `html *`. Selectors are matched as text, so
/// `.btn` does not cover `.btn:hover` and `.btn.on`.
///
/// A duration may instead be neutralized through a token. A duration written
/// as `var(--x)`, `var(--x, fallback)` or `calc(var(--x) * n)` is not motion
/// when a rule under `prefers-reduced-motion: reduce` on `:root`, `html` or a
/// `contrast-themes` selector sets `--x` to a duration of a millisecond or
/// less, directly or through a `var()` chain. A token that is never zeroed
/// under `reduce` keeps the duration unknown, which counts as motion.
fn reduced_motion(all: &[Rule], themes: &[String]) -> Vec<SlotFinding> {
    let zeroed = zeroed_tokens(all, themes);
    let mut findings = Vec::new();
    for kind in [Kind::Animation, Kind::Transition] {
        let neutralizers: Vec<&String> = all
            .iter()
            .filter(|rule| setting(rule) == Setting::Reduce)
            .filter(|rule| motion_of(rule, kind, &zeroed) == Motion::Still)
            .flat_map(|rule| &rule.selectors)
            .collect();
        for rule in all {
            if setting(rule) != Setting::Always {
                continue;
            }
            let lasting = match motion_of(rule, kind, &zeroed) {
                Motion::Runs(ms) => format!("lasts {}", milliseconds(ms)),
                Motion::Unknown => "has a duration written through var()".to_owned(),
                Motion::Undeclared | Motion::Still => continue,
            };
            let uncovered: Vec<&str> = rule
                .selectors
                .iter()
                .filter(|selector| {
                    !neutralizers
                        .iter()
                        .any(|neutralizer| covers(neutralizer, selector))
                })
                .map(String::as_str)
                .collect();
            if !uncovered.is_empty() {
                findings.push(finding(
                    Truss::ReducedMotion,
                    rule,
                    format!(
                        "{} {} {lasting}, and no prefers-reduced-motion: reduce rule neutralizes it",
                        uncovered.join(", "),
                        kind.word()
                    ),
                ));
            }
        }
    }
    findings
}

fn milliseconds(ms: f64) -> String {
    if ms >= 1000.0 && (ms / 1000.0).fract() == 0.0 {
        format!("{}s", ms / 1000.0)
    } else {
        format!("{}ms", ms)
    }
}

#[cfg(test)]
mod tests {
    use super::*;

    fn run(source: &str) -> Vec<String> {
        scan(&[("a.css".to_owned(), source.to_owned())], &[])
            .unwrap()
            .into_iter()
            .map(|slot| slot.finding.text)
            .collect()
    }

    fn only(truss: Truss, source: &str) -> Vec<String> {
        scan(&[("a.css".to_owned(), source.to_owned())], &[])
            .unwrap()
            .into_iter()
            .filter(|slot| slot.truss == truss)
            .map(|slot| slot.finding.text)
            .collect()
    }

    #[test]
    fn selectors_split_into_a_remainder_and_focus_states() {
        let parsed = parse_selector(".nav a:focus");
        assert_eq!(parsed.remainder, ".nav a");
        assert!(parsed.focus && !parsed.focus_visible && parsed.interactive);
        let parsed = parse_selector(".btn:focus-visible");
        assert_eq!(parsed.remainder, ".btn");
        assert!(parsed.focus_visible && !parsed.focus);
        let parsed = parse_selector(":focus");
        assert_eq!(parsed.remainder, "*");
        assert!(parse_selector("button:not(:focus-visible)").mouse_only);
        assert!(!parse_selector(".card").interactive);
        assert!(parse_selector("[role=\"button\"]").interactive);
        assert!(parse_selector("a::before").pseudo_element);
        assert_eq!(
            parse_selector(".menu:focus-within a").remainder,
            ".menu:focus-within a"
        );
    }

    #[test]
    fn a_removed_outline_needs_a_focus_visible_rule_for_the_same_selector() {
        assert_eq!(
            only(Truss::FocusVisible, "a:focus {\n outline: none;\n}\n"),
            [
                "a.css:1 a:focus removes the focus outline and no :focus-visible rule draws one for a"
            ]
        );
        assert!(
            only(
                Truss::FocusVisible,
                "a:focus { outline: none }\na:focus-visible { outline: 2px solid blue }"
            )
            .is_empty()
        );
        // A different selector does not cover it, and neither does a rule
        // that draws nothing.
        assert_eq!(
            only(
                Truss::FocusVisible,
                "a:focus { outline: 0 }\nbutton:focus-visible { outline: 2px solid red }"
            )
            .len(),
            1
        );
        assert_eq!(
            only(
                Truss::FocusVisible,
                "a:focus { outline: 0 }\na:focus-visible { color: red }"
            )
            .len(),
            1
        );
    }

    #[test]
    fn longhands_zero_width_and_interactive_subjects_are_removals() {
        for source in [
            "button { outline-style: none }",
            "input { outline-width: 0 }",
            ".x:focus { outline: 0 }",
            "* { outline: none }",
            "[role=button] { outline: none }",
            "summary { outline: red }",
        ] {
            assert_eq!(only(Truss::FocusVisible, source).len(), 1, "{source}");
        }
        for source in [
            ".card { outline: none }",
            "button:not(:focus-visible) { outline: none }",
            "a { outline: 2px solid red }",
            "a::before { outline: none }",
            "button:focus { outline: none; box-shadow: 0 0 0 2px blue }",
        ] {
            assert!(only(Truss::FocusVisible, source).is_empty(), "{source}");
        }
    }

    #[test]
    fn a_box_shadow_replacement_covers_and_a_global_rule_covers_only_a_bare_removal() {
        assert!(
            only(
                Truss::FocusVisible,
                "button:focus { outline: none }\nbutton:focus-visible { box-shadow: 0 0 0 3px blue }"
            )
            .is_empty()
        );
        assert!(
            only(
                Truss::FocusVisible,
                ":focus { outline: none }\n:focus-visible { outline: 2px solid }"
            )
            .is_empty()
        );
        assert_eq!(
            only(
                Truss::FocusVisible,
                "button:focus { outline: none }\n:focus-visible { outline: 2px solid }"
            )
            .len(),
            1
        );
    }

    #[test]
    fn a_long_transition_needs_a_reduced_motion_neutralizer() {
        assert_eq!(
            only(Truss::ReducedMotion, ".a {\n transition: opacity .3s;\n}\n"),
            [
                "a.css:1 .a transition lasts 300ms, and no prefers-reduced-motion: reduce rule neutralizes it"
            ]
        );
        assert_eq!(
            only(Truss::ReducedMotion, ".a { animation: spin 2s infinite }"),
            [
                "a.css:1 .a animation lasts 2s, and no prefers-reduced-motion: reduce rule neutralizes it"
            ]
        );
        assert_eq!(
            only(Truss::ReducedMotion, ".a { transition: opacity var(--d) }"),
            [
                "a.css:1 .a transition has a duration written through var(), and no prefers-reduced-motion: reduce rule neutralizes it"
            ]
        );
    }

    #[test]
    fn zero_duration_none_and_no_preference_are_not_motion() {
        for source in [
            ".a { transition: none }",
            ".a { transition: opacity 0s }",
            ".a { animation: none }",
            ".a { animation-name: none; animation-duration: 3s }",
            ".a { transition-duration: .01ms }",
            "@media (prefers-reduced-motion: no-preference) { .a { transition: opacity .3s } }",
            "@media not all and (prefers-reduced-motion: reduce) { .a { animation: x 1s } }",
        ] {
            assert!(only(Truss::ReducedMotion, source).is_empty(), "{source}");
        }
    }

    #[test]
    fn a_reduce_rule_for_the_same_or_a_universal_selector_neutralizes_motion() {
        let reduce = |inner: &str| format!("@media (prefers-reduced-motion: reduce) {{ {inner} }}");
        for neutralizer in [
            ".a { transition: none }",
            ".a { transition-duration: 0.01ms }",
            "*, *::before, *::after { transition-duration: 0.01ms !important }",
            "html * { transition: none }",
        ] {
            let source = format!(".a {{ transition: opacity .3s }}\n{}", reduce(neutralizer));
            assert!(only(Truss::ReducedMotion, &source).is_empty(), "{source}");
        }
        // The wrong kind, the wrong selector and a motion-bearing reduce
        // rule do not neutralize.
        for neutralizer in [
            ".a { animation: none }",
            ".b { transition: none }",
            ".a { transition: opacity .3s }",
            ".a:hover { transition: none }",
        ] {
            let source = format!(".a {{ transition: opacity .3s }}\n{}", reduce(neutralizer));
            assert_eq!(only(Truss::ReducedMotion, &source).len(), 1, "{source}");
        }
    }

    #[test]
    fn a_universal_pseudo_element_rule_covers_only_its_own_pseudo_element() {
        let source = ".a::before { transition: opacity .3s }\n\
             @media (prefers-reduced-motion: reduce) { *::before { transition: none } }";
        assert!(only(Truss::ReducedMotion, source).is_empty());
        let source = ".a::after { transition: opacity .3s }\n\
             @media (prefers-reduced-motion: reduce) { *::before { transition: none } }";
        assert_eq!(only(Truss::ReducedMotion, source).len(), 1);
    }

    #[test]
    fn every_selector_of_a_motion_rule_must_be_covered() {
        let source = ".a, .b { transition: opacity .3s }\n\
             @media (prefers-reduced-motion: reduce) { .a { transition: none } }";
        assert_eq!(
            only(Truss::ReducedMotion, source),
            [
                "a.css:1 .b transition lasts 300ms, and no prefers-reduced-motion: reduce rule neutralizes it"
            ]
        );
    }

    #[test]
    fn a_duration_token_zeroed_under_reduce_is_neutralized() {
        let use_it = ".a { transition: color var(--fast) var(--ease); }\n";
        let zero = |inner: &str| {
            format!("@media (prefers-reduced-motion: reduce) {{ :root {{ {inner} }} }}\n")
        };
        for sheet in [
            format!("{use_it}{}", zero("--fast: 0s;")),
            format!(
                ":root {{ --off: 0ms; }}\n{use_it}{}",
                zero("--fast: var(--off);")
            ),
            format!(
                ":root {{ --off: var(--zero); --zero: 0s; }}\n{use_it}{}",
                zero("--fast: var(--off);")
            ),
            format!(
                "{}.a {{ animation: x var(--fast, 1s) }}\n{}",
                "",
                zero("--fast: 0.01ms;")
            ),
            format!(
                ".a {{ transition: color calc(var(--fast) * 2) }}\n{}",
                zero("--fast: 0s;")
            ),
            format!(
                ".a {{ transition-duration: var(--fast) }}\n{}",
                zero("--fast: 0;")
            ),
        ] {
            assert!(only(Truss::ReducedMotion, &sheet).is_empty(), "{sheet}");
        }
        let html =
            format!("{use_it}@media (prefers-reduced-motion: reduce) {{ html {{ --fast: 0s; }} }}");
        assert!(only(Truss::ReducedMotion, &html).is_empty());
    }

    #[test]
    fn a_token_that_is_not_zeroed_under_reduce_stays_motion() {
        let use_it = ".a { transition: color var(--fast) var(--ease); }\n";
        for sheet in [
            use_it.to_owned(),
            format!(":root {{ --fast: 0s; }}\n{use_it}"),
            format!(
                "{use_it}@media (prefers-reduced-motion: reduce) {{ :root {{ --slow: 0s; }} }}"
            ),
            format!(
                "{use_it}@media (prefers-reduced-motion: reduce) {{ :root {{ --fast: 0.2s; }} }}"
            ),
            format!(
                "{use_it}@media (prefers-reduced-motion: reduce) {{ .card {{ --fast: 0s; }} }}"
            ),
            format!(
                "{use_it}@media (prefers-reduced-motion: reduce) {{ :root {{ --fast: var(--gone); }} }}"
            ),
        ] {
            assert_eq!(only(Truss::ReducedMotion, &sheet).len(), 1, "{sheet}");
        }
    }

    #[test]
    fn a_whole_value_token_is_judged_by_the_durations_inside_it() {
        let whole = ":root { --fast: 120ms; --control: color var(--fast) var(--ease), border-color var(--fast) var(--ease); }\n\
             .btn { transition: var(--control); }\n";
        let reduce = |inner: &str| {
            format!("@media (prefers-reduced-motion: reduce) {{ :root {{ {inner} }} }}\n")
        };
        for sheet in [
            format!("{whole}{}", reduce("--fast: 0s;")),
            format!("{whole}{}", reduce("--control: none;")),
            format!("{whole}{}", reduce("--control: color 0s;")),
            format!(
                ":root {{ --fast: 120ms; --inner: color var(--fast); --control: var(--inner); }}\n\
                 .btn {{ transition: var(--control); }}\n{}",
                reduce("--fast: 0s;")
            ),
            ":root { --control: color 0s; }\n.btn { transition: var(--control); }\n".to_owned(),
        ] {
            assert!(only(Truss::ReducedMotion, &sheet).is_empty(), "{sheet}");
        }
        for sheet in [
            whole.to_owned(),
            format!("{whole}{}", reduce("--other: 0s;")),
            format!("{whole}{}", reduce("--control: color 1s;")),
            // A token that is defined nowhere, a cycle and a chain that
            // is too deep cannot be read, so they stay written through var().
            ".btn { transition: var(--gone); }\n".to_owned(),
            ":root { --a: var(--b); --b: var(--a); }\n.btn { transition: var(--a); }\n".to_owned(),
        ] {
            assert_eq!(only(Truss::ReducedMotion, &sheet).len(), 1, "{sheet}");
        }
    }

    #[test]
    fn a_literal_duration_beside_a_var_easing_is_read_as_written() {
        assert_eq!(
            only(
                Truss::ReducedMotion,
                ".a { transition: opacity .2s var(--ease) }"
            ),
            [
                "a.css:1 .a transition lasts 200ms, and no prefers-reduced-motion: reduce rule neutralizes it"
            ]
        );
    }

    #[test]
    fn theme_selectors_are_roots_too() {
        let sheet = ".a { transition: color var(--fast) }\n\
             @media (prefers-reduced-motion: reduce) { [data-theme=dark] { --fast: 0s } }";
        assert_eq!(only(Truss::ReducedMotion, sheet).len(), 1);
        let found = scan(
            &[("a.css".to_owned(), sheet.to_owned())],
            &["[data-theme=\"dark\"]".to_owned()],
        )
        .unwrap();
        assert!(found.is_empty());
    }

    #[test]
    fn findings_are_sorted_by_file_line_and_text() {
        let found = run(".a { transition: opacity 1s }\nbutton { outline: none }");
        assert_eq!(found.len(), 2);
        assert!(found[0].starts_with("a.css:1 "));
        assert!(found[1].starts_with("a.css:2 "));
    }
}
