//! `css.a11y.contrast`: the declared foreground and background custom
//! properties reach the WCAG 2.2 contrast ratio in every declared theme.
//!
//! A theme is a selector such as `:root` or `[data-theme=dark]`. Its
//! definitions are the custom properties declared by the rules with that
//! selector, outside any `@media` or `@container`, later rules winning. The
//! first listed theme is the base: a property a later theme does not define
//! resolves through the base, the way a cascade falls back to `:root`.
//! `var()` references resolve through a theme, with their fallbacks, up to
//! sixteen links deep. Any value that does not become one opaque or
//! translucent sRGB color is invalid input and never a pass. A translucent
//! foreground is composited over its opaque background; a translucent
//! background has no known backdrop and is invalid.

use crate::config::{ContrastKind, ContrastPair};
use crate::rules::{self, Rgba, Rule};
use overtruss_core::catalog::Finding;
use std::collections::HashMap;

/// The ratio text needs, and the ratio a user interface component needs.
const TEXT_RATIO: f64 = 4.5;
const UI_RATIO: f64 = 3.0;

/// The longest `var()` chain followed before a value counts as a cycle.
const MAX_DEPTH: usize = 16;

/// The relative luminance of an sRGB color, WCAG 2.2 section 1.4.3.
pub fn luminance(red: u8, green: u8, blue: u8) -> f64 {
    let linear = |channel: u8| {
        let value = f64::from(channel) / 255.0;
        if value <= 0.04045 {
            value / 12.92
        } else {
            ((value + 0.055) / 1.055).powf(2.4)
        }
    };
    0.2126 * linear(red) + 0.7152 * linear(green) + 0.0722 * linear(blue)
}

/// The contrast ratio of two relative luminances, lighter over darker.
pub fn ratio(a: f64, b: f64) -> f64 {
    let (lighter, darker) = if a >= b { (a, b) } else { (b, a) };
    (lighter + 0.05) / (darker + 0.05)
}

/// A color composited over an opaque backdrop.
fn composite(top: Rgba, under: Rgba) -> (u8, u8, u8) {
    let mix = |over: u8, below: u8| {
        (f64::from(over) * top.alpha + f64::from(below) * (1.0 - top.alpha)).round() as u8
    };
    (
        mix(top.red, under.red),
        mix(top.green, under.green),
        mix(top.blue, under.blue),
    )
}

/// A selector as theme names compare: lowercase, without quotes or spaces.
pub(crate) fn normalize(selector: &str) -> String {
    selector
        .chars()
        .filter(|c| !c.is_whitespace() && *c != '"' && *c != '\'')
        .collect::<String>()
        .to_ascii_lowercase()
}

#[derive(Clone)]
pub(crate) struct Definition {
    pub(crate) value: String,
    pub(crate) file: String,
    pub(crate) line: u32,
}

pub(crate) type Definitions = HashMap<String, Definition>;

fn definitions(all: &[Rule], theme: &str) -> Definitions {
    let wanted = normalize(theme);
    let mut found = Definitions::new();
    for rule in all {
        if !rule.conditions.is_empty() || !rule.selectors.iter().any(|s| normalize(s) == wanted) {
            continue;
        }
        for declaration in &rule.declarations {
            if declaration.name.starts_with("--") {
                found.insert(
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
    found
}

/// The index of the `)` that closes the `(` at `open`.
fn close_of(text: &str, open: usize) -> Option<usize> {
    let mut depth = 0usize;
    for (index, byte) in text.bytes().enumerate().skip(open) {
        match byte {
            b'(' => depth += 1,
            b')' => {
                depth -= 1;
                if depth == 0 {
                    return Some(index);
                }
            }
            _ => {}
        }
    }
    None
}

/// The value with every `var()` replaced by what it resolves to.
pub(crate) fn substitute(
    text: &str,
    own: &Definitions,
    base: &Definitions,
    depth: usize,
) -> Result<String, String> {
    if depth > MAX_DEPTH {
        return Err(format!(
            "`{text}` nests var() more than {MAX_DEPTH} deep or cycles"
        ));
    }
    let mut out = String::new();
    let mut rest = text;
    while let Some(at) = rest.find("var(") {
        out.push_str(&rest[..at]);
        let open = at + 3;
        let close =
            close_of(rest, open).ok_or_else(|| format!("`{text}` has an unbalanced var()"))?;
        let inner = &rest[open + 1..close];
        let (name, fallback) = match inner.split_once(',') {
            Some((name, fallback)) => (name.trim(), Some(fallback.trim())),
            None => (inner.trim(), None),
        };
        let resolved = match own.get(name).or_else(|| base.get(name)) {
            Some(definition) => substitute(&definition.value, own, base, depth + 1)?,
            None => match fallback {
                Some(fallback) => substitute(fallback, own, base, depth + 1)?,
                None => return Err(format!("{name} is not defined")),
            },
        };
        out.push_str(&resolved);
        rest = &rest[close + 1..];
    }
    out.push_str(rest);
    Ok(out)
}

struct Resolved {
    color: Rgba,
    file: String,
    line: u32,
}

fn resolve(
    name: &str,
    theme: &str,
    own: &Definitions,
    base: &Definitions,
) -> Result<Resolved, String> {
    let definition = own.get(name).or_else(|| base.get(name)).ok_or_else(|| {
        format!("theme {theme}: {name} is defined by neither the theme nor the base theme")
    })?;
    let text = substitute(&definition.value, own, base, 0)
        .map_err(|reason| format!("theme {theme}: {name}: {reason}"))?;
    let color = rules::parse_color(&text).ok_or_else(|| {
        format!("theme {theme}: {name} resolves to `{text}`, which is not a static sRGB color")
    })?;
    Ok(Resolved {
        color,
        file: definition.file.clone(),
        line: definition.line,
    })
}

/// Measures every pair in every theme. An error is invalid input: a theme
/// that no rule defines, a name that is not defined, or a value that is not
/// a static color.
pub fn scan(
    all: &[Rule],
    pairs: &[ContrastPair],
    themes: &[String],
) -> Result<Vec<Finding>, String> {
    let sets: Vec<Definitions> = themes.iter().map(|theme| definitions(all, theme)).collect();
    for (theme, set) in themes.iter().zip(&sets) {
        if set.is_empty() {
            return Err(format!(
                "contrast-themes: {theme} matches no rule outside @media that defines a custom property"
            ));
        }
    }
    let mut findings = Vec::new();
    for (theme, own) in themes.iter().zip(&sets) {
        let base = &sets[0];
        for pair in pairs {
            let foreground = resolve(&pair.foreground, theme, own, base)?;
            let background = resolve(&pair.background, theme, own, base)?;
            if background.color.alpha < 1.0 {
                return Err(format!(
                    "theme {theme}: {} is translucent, so {} has no known backdrop",
                    pair.background, pair.foreground
                ));
            }
            let (red, green, blue) = composite(foreground.color, background.color);
            let measured = ratio(
                luminance(red, green, blue),
                luminance(
                    background.color.red,
                    background.color.green,
                    background.color.blue,
                ),
            );
            let (needed, kind) = match pair.kind {
                ContrastKind::Text => (TEXT_RATIO, "text"),
                ContrastKind::Ui => (UI_RATIO, "ui"),
            };
            if measured < needed {
                findings.push(Finding {
                    file: Some(foreground.file.clone()),
                    line: foreground.line,
                    text: format!(
                        "{}:{} {theme} {} on {} is {:.2}:1, below the {needed}:1 {kind} minimum",
                        foreground.file,
                        foreground.line,
                        pair.foreground,
                        pair.background,
                        (measured * 100.0).floor() / 100.0,
                    ),
                    module: None,
                    key: None,
                });
            }
        }
    }
    findings.sort_by(|a, b| (&a.file, a.line, &a.text).cmp(&(&b.file, b.line, &b.text)));
    Ok(findings)
}

#[cfg(test)]
mod tests {
    use super::*;

    fn pair(foreground: &str, background: &str, kind: ContrastKind) -> ContrastPair {
        ContrastPair {
            foreground: foreground.to_owned(),
            background: background.to_owned(),
            kind,
        }
    }

    fn themes(names: &[&str]) -> Vec<String> {
        names.iter().map(|name| (*name).to_owned()).collect()
    }

    fn rules_of(source: &str) -> Vec<Rule> {
        rules::read(source, "t.css").unwrap()
    }

    #[test]
    fn luminance_matches_the_wcag_definition() {
        assert!((luminance(255, 255, 255) - 1.0).abs() < 1e-12);
        assert!(luminance(0, 0, 0).abs() < 1e-12);
        // The sRGB mid grey 119 is 0.1845 relative luminance.
        assert!((luminance(119, 119, 119) - 0.184_475).abs() < 1e-5);
        assert!((luminance(255, 0, 0) - 0.2126).abs() < 1e-12);
    }

    #[test]
    fn the_ratio_is_symmetric_and_spans_one_to_twenty_one() {
        assert!((ratio(1.0, 0.0) - 21.0).abs() < 1e-9);
        assert!((ratio(0.0, 1.0) - 21.0).abs() < 1e-9);
        assert!((ratio(0.5, 0.5) - 1.0).abs() < 1e-12);
    }

    #[test]
    fn known_pairs_land_on_their_published_ratios() {
        let grey = luminance(0x76, 0x76, 0x76);
        // #767676 on white is the classic 4.54:1 pass; #777 is 4.48:1.
        assert!((ratio(grey, 1.0) - 4.54).abs() < 0.01);
        assert!(ratio(grey, 1.0) >= TEXT_RATIO);
        assert!(ratio(luminance(0x77, 0x77, 0x77), 1.0) < TEXT_RATIO);
    }

    #[test]
    fn a_failing_pair_in_one_theme_is_a_finding_for_that_theme() {
        let all = rules_of(
            ":root { --fg: #767676; --bg: #fff; }\n[data-theme=dark] { --fg: #777; --bg: #fff; }\n",
        );
        let found = scan(
            &all,
            &[pair("--fg", "--bg", ContrastKind::Text)],
            &themes(&[":root", "[data-theme=dark]"]),
        )
        .unwrap();
        assert_eq!(found.len(), 1, "{found:?}");
        assert_eq!(
            found[0].text,
            "t.css:2 [data-theme=dark] --fg on --bg is 4.47:1, below the 4.5:1 text minimum"
        );
    }

    #[test]
    fn ui_pairs_need_three_to_one() {
        let all = rules_of(":root { --line: #949494; --bg: #fff; }");
        assert!(
            scan(
                &all,
                &[pair("--line", "--bg", ContrastKind::Ui)],
                &themes(&[":root"])
            )
            .unwrap()
            .is_empty()
        );
        assert_eq!(
            scan(
                &all,
                &[pair("--line", "--bg", ContrastKind::Text)],
                &themes(&[":root"])
            )
            .unwrap()
            .len(),
            1
        );
    }

    #[test]
    fn var_chains_fallbacks_and_color_functions_resolve() {
        let all = rules_of(
            ":root { --ink: var(--base); --base: hsl(0 0% 0%); --paper: rgb(255 255 255);\n\
             --soft: var(--missing, #222); }",
        );
        let pairs = [
            pair("--ink", "--paper", ContrastKind::Text),
            pair("--soft", "--paper", ContrastKind::Text),
        ];
        assert!(scan(&all, &pairs, &themes(&[":root"])).unwrap().is_empty());
    }

    #[test]
    fn a_theme_falls_back_to_the_base_for_what_it_does_not_define() {
        let all =
            rules_of(":root { --fg: #000; --bg: #fff; }\n[data-theme=\"dark\"] { --bg: #000; }");
        let found = scan(
            &all,
            &[pair("--fg", "--bg", ContrastKind::Text)],
            &themes(&[":root", "[data-theme=dark]"]),
        )
        .unwrap();
        assert_eq!(found.len(), 1);
        assert!(
            found[0]
                .text
                .contains("[data-theme=dark] --fg on --bg is 1.00:1")
        );
    }

    #[test]
    fn a_translucent_foreground_composites_over_the_background() {
        let all = rules_of(":root { --fg: rgb(0 0 0 / 40%); --bg: #fff; }");
        let found = scan(
            &all,
            &[pair("--fg", "--bg", ContrastKind::Text)],
            &themes(&[":root"]),
        )
        .unwrap();
        assert_eq!(found.len(), 1, "40% black over white is #999 at 2.85:1");
    }

    #[test]
    fn what_cannot_be_resolved_is_invalid_input() {
        let one = |css: &str, pairs: &[ContrastPair], names: &[&str]| {
            scan(&rules_of(css), pairs, &themes(names)).unwrap_err()
        };
        let p = [pair("--fg", "--bg", ContrastKind::Text)];
        assert!(
            one(":root { --fg: #000; }", &p, &[":root"]).contains("--bg is defined by neither")
        );
        assert!(
            one(":root { --fg: currentcolor; --bg: #fff; }", &p, &[":root"])
                .contains("not a static sRGB color")
        );
        assert!(
            one(
                ":root { --fg: #000; --bg: rgb(0 0 0 / 50%); }",
                &p,
                &[":root"]
            )
            .contains("translucent")
        );
        assert!(one(":root { --fg: var(--fg); --bg: #fff; }", &p, &[":root"]).contains("cycles"));
        assert!(
            one(":root { --fg: #000; --bg: #fff; }", &p, &[":root", ".dark"])
                .contains(".dark matches no rule")
        );
        assert!(
            one(
                "@media (prefers-color-scheme: dark) { :root { --fg: #000; --bg: #fff; } }",
                &p,
                &[":root"]
            )
            .contains(":root matches no rule")
        );
    }
}
