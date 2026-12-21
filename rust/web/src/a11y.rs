//! The `html.a11y` checks: structural conformance of final documents to the
//! parts of WCAG 2.2 level AA a screen reader depends on and a static read
//! of the markup can decide. A document is parsed once into the DOM a
//! browser would build and every check reads that tree.
//!
//! The input is final markup: static pages or snapshots a project renders
//! in its own tests. A document that still holds a template marker is not
//! final, so it is invalid input and the run reports it instead of
//! guessing; it is never skipped silently.

use crate::accname::{self, Source};
use crate::aria;
use crate::catalog::Truss;
use crate::css::SlotFinding;
use crate::html::{Dom, Element, Namespace, NodeId};
use overtruss_core::catalog::Finding;
use std::collections::BTreeMap;

/// What one scan of the documents concluded: the findings of every
/// `html.a11y` truss, and one error per document that is not final markup.
#[derive(Debug, Default)]
pub struct Scanned {
    pub findings: Vec<SlotFinding>,
    pub errors: Vec<String>,
}

/// Scans every `(root-relative path, source)` document. A document with an
/// unrendered template marker reports an error and no findings.
pub fn scan(documents: &[(String, String)]) -> Scanned {
    let mut scanned = Scanned::default();
    for (file, source) in documents {
        let dom = Dom::parse(source);
        if let Some((line, marker)) = template_marker(&dom) {
            scanned.errors.push(format!(
                "{file}:{line}: unrendered template marker {marker}; a11y-documents names final rendered documents, not templates"
            ));
            continue;
        }
        let mut sink = Sink {
            file,
            findings: Vec::new(),
        };
        check_document(&dom, &mut sink);
        scanned.findings.extend(sink.findings);
    }
    scanned.findings.sort_by(|a, b| {
        (&a.finding.file, a.finding.line, &a.finding.text).cmp(&(
            &b.finding.file,
            b.finding.line,
            &b.finding.text,
        ))
    });
    scanned
}

/// The first template marker in text outside code and preformatted content,
/// or in an attribute value, with its line: `{{`, `{%`, `<%` and a `{#` that
/// a later `#}` closes. A `<pre>`, `<code>`, `<samp>` or `<kbd>` subtree is
/// final content that *shows* template syntax (documentation, examples), so a
/// marker there is displayed text, not an unrendered page.
fn template_marker(dom: &Dom) -> Option<(u32, &'static str)> {
    let marker_in = |text: &str| -> Option<&'static str> {
        if text.contains("{{") {
            Some("`{{`")
        } else if text.contains("{%") {
            Some("`{%`")
        } else if text.contains("<%") {
            Some("`<%`")
        } else if text.find("{#").is_some_and(|at| text[at..].contains("#}")) {
            Some("`{#`")
        } else {
            None
        }
    };
    for id in dom.descendants(dom.document()) {
        if let Some(element) = dom.element(id) {
            for (_, value) in &element.attributes {
                if let Some(marker) = marker_in(value) {
                    return Some((element.line, marker));
                }
            }
        } else if let Some((text, line)) = dom.text(id) {
            let in_code = dom.ancestors(id).any(|ancestor| {
                dom.element(ancestor).is_some_and(|element| {
                    matches!(
                        element.name.as_str(),
                        "script" | "style" | "pre" | "code" | "samp" | "kbd"
                    )
                })
            });
            if !in_code && let Some(marker) = marker_in(text) {
                return Some((line, marker));
            }
        }
    }
    None
}

struct Sink<'a> {
    file: &'a str,
    findings: Vec<SlotFinding>,
}

impl Sink<'_> {
    fn report(&mut self, truss: Truss, line: u32, message: String) {
        self.findings.push(SlotFinding {
            truss,
            finding: Finding {
                file: Some(self.file.to_owned()),
                line,
                text: format!("{}:{line} {message}", self.file),
                module: None,
                key: None,
            },
        });
    }
}

fn check_document(dom: &Dom, sink: &mut Sink) {
    let elements = dom.elements();
    let html = elements
        .iter()
        .copied()
        .find(|id| dom.element(*id).is_some_and(|e| e.is("html")));
    let html_line = html.and_then(|id| dom.element(id)).map_or(1, |e| e.line);
    document_language(dom, html, html_line, sink);
    document_title(dom, &elements, html_line, sink);
    landmarks(dom, &elements, html_line, sink);
    heading_order(dom, &elements, html_line, sink);
    controls(dom, &elements, sink);
    image_alternative(dom, &elements, sink);
    references(dom, &elements, sink);
    roles(dom, &elements, sink);
    focusable_hidden(dom, &elements, sink);
    tabindex(dom, &elements, sink);
    nested_interactive(dom, &elements, sink);
    table_headers(dom, &elements, sink);
}

/// `<tag id="x">`: the element as a finding names it.
fn describe(element: &Element) -> String {
    match element.attr("id").filter(|id| !id.is_empty()) {
        Some(id) => format!("<{} id=\"{id}\">", element.name),
        None => format!("<{}>", element.name),
    }
}

fn document_language(dom: &Dom, html: Option<NodeId>, line: u32, sink: &mut Sink) {
    let lang = html
        .and_then(|id| dom.element(id))
        .and_then(|element| element.attr("lang"));
    match lang {
        None => sink.report(
            Truss::DocumentLanguage,
            line,
            "html element has no lang attribute".to_owned(),
        ),
        Some(value) if value.trim().is_empty() => sink.report(
            Truss::DocumentLanguage,
            line,
            "html element has an empty lang attribute".to_owned(),
        ),
        Some(_) => {}
    }
}

fn document_title(dom: &Dom, elements: &[NodeId], html_line: u32, sink: &mut Sink) {
    let title = elements
        .iter()
        .copied()
        .find(|id| dom.element(*id).is_some_and(|e| e.is("title")));
    match title {
        None => sink.report(
            Truss::DocumentTitle,
            html_line,
            "document has no title element".to_owned(),
        ),
        Some(id) => {
            let text: String = dom
                .children(id)
                .iter()
                .filter_map(|child| dom.text(*child).map(|(text, _)| text))
                .collect();
            if text.trim().is_empty() {
                let line = dom.element(id).map_or(html_line, |e| e.line);
                sink.report(
                    Truss::DocumentTitle,
                    line,
                    "title element is empty".to_owned(),
                );
            }
        }
    }
}

fn is_main(element: &Element) -> bool {
    match aria::role(element) {
        Some(role) => role == "main",
        None => element.is("main"),
    }
}

fn landmarks(dom: &Dom, elements: &[NodeId], html_line: u32, sink: &mut Sink) {
    let mains: Vec<NodeId> = elements
        .iter()
        .copied()
        .filter(|id| {
            dom.element(*id).is_some_and(is_main)
                && !aria::hidden_from_assistive_technology(dom, *id)
        })
        .collect();
    match mains.as_slice() {
        [] => {
            let line = elements
                .iter()
                .filter_map(|id| dom.element(*id))
                .find(|e| e.is("body"))
                .map_or(html_line, |e| e.line);
            sink.report(
                Truss::Landmarks,
                line,
                "document has no main landmark".to_owned(),
            );
        }
        [_] => {}
        [first, rest @ ..] => {
            let first_line = dom.element(*first).map_or(1, |e| e.line);
            for id in rest {
                let element = dom.element(*id).expect("a main landmark is an element");
                sink.report(
                    Truss::Landmarks,
                    element.line,
                    format!(
                        "{} is a second main landmark; the first is on line {first_line}",
                        describe(element)
                    ),
                );
            }
        }
    }
    let first_focusable = elements.iter().copied().find(|id| {
        dom.element(*id).is_some_and(aria::is_focusable)
            && !aria::hidden_from_assistive_technology(dom, *id)
    });
    if let Some(id) = first_focusable
        && let Some(element) = dom.element(id)
        && element.is("a")
        && let Some(href) = element.attr("href")
        && let Some(target) = href.strip_prefix('#')
        && !target.is_empty()
        && target != "top"
    {
        let resolves = dom.by_id(target).is_some()
            || elements
                .iter()
                .filter_map(|e| dom.element(*e))
                .any(|e| e.is("a") && e.attr("name") == Some(target));
        if !resolves {
            sink.report(
                Truss::Landmarks,
                element.line,
                format!("skip link href=\"#{target}\" names no element in the document"),
            );
        }
    }
}

/// The level a heading element or `role="heading"` element has.
fn heading_level(element: &Element) -> Option<u32> {
    if let Some(level) = aria::heading_level(element) {
        return Some(level);
    }
    if aria::role(element).as_deref() == Some("heading") {
        return element.attr("aria-level")?.trim().parse().ok();
    }
    None
}

fn is_heading(element: &Element) -> bool {
    aria::heading_level(element).is_some() || aria::role(element).as_deref() == Some("heading")
}

fn heading_order(dom: &Dom, elements: &[NodeId], html_line: u32, sink: &mut Sink) {
    let headings: Vec<NodeId> = elements
        .iter()
        .copied()
        .filter(|id| {
            dom.element(*id).is_some_and(is_heading)
                && !aria::hidden_from_assistive_technology(dom, *id)
        })
        .collect();
    let h1s: Vec<&Element> = headings
        .iter()
        .filter_map(|id| dom.element(*id))
        .filter(|e| heading_level(e) == Some(1))
        .collect();
    match h1s.as_slice() {
        [] => sink.report(
            Truss::HeadingOrder,
            html_line,
            "document has no level-1 heading".to_owned(),
        ),
        [_] => {}
        [first, rest @ ..] => {
            for element in rest {
                sink.report(
                    Truss::HeadingOrder,
                    element.line,
                    format!(
                        "{} is a second level-1 heading; the first is on line {}",
                        describe(element),
                        first.line
                    ),
                );
            }
        }
    }
    let mut previous: Option<u32> = None;
    for id in headings {
        let element = dom.element(id).expect("a heading is an element");
        if accname::compute(dom, id).is_empty() {
            sink.report(
                Truss::HeadingOrder,
                element.line,
                format!("{} has no text", describe(element)),
            );
        }
        let Some(level) = heading_level(element) else {
            continue;
        };
        if let Some(before) = previous
            && level > before + 1
        {
            sink.report(
                Truss::HeadingOrder,
                element.line,
                format!(
                    "{} is level {level} after level {before}; a level is skipped",
                    describe(element)
                ),
            );
        }
        previous = Some(level);
    }
}

/// The accessible-name and label-in-name checks over every interactive
/// element a screen reader reaches.
fn controls(dom: &Dom, elements: &[NodeId], sink: &mut Sink) {
    for id in elements.iter().copied() {
        let Some(element) = dom.element(id) else {
            continue;
        };
        if !aria::is_interactive(element) || aria::hidden_from_assistive_technology(dom, id) {
            continue;
        }
        let name = accname::compute(dom, id);
        if name.is_empty() {
            sink.report(
                Truss::AccessibleName,
                element.line,
                format!("{} has no accessible name", describe(element)),
            );
            continue;
        }
        if !matches!(name.source, Source::Labelledby | Source::AriaLabel) {
            continue;
        }
        let visible = accname::visible_label(dom, id);
        if visible.is_empty() {
            continue;
        }
        if !fold(&name.text).contains(&fold(&visible)) {
            sink.report(
                Truss::LabelInName,
                element.line,
                format!(
                    "{} has the accessible name \"{}\", which does not contain its visible label \"{visible}\"",
                    describe(element),
                    name.text
                ),
            );
        }
    }
}

/// Case and whitespace folding for label-in-name containment.
fn fold(text: &str) -> String {
    accname::collapse(&text.to_lowercase())
}

fn image_alternative(dom: &Dom, elements: &[NodeId], sink: &mut Sink) {
    for id in elements.iter().copied() {
        let Some(element) = dom.element(id) else {
            continue;
        };
        if aria::hidden_from_assistive_technology(dom, id) {
            continue;
        }
        let role = aria::role(element);
        let presentational = matches!(role.as_deref(), Some("presentation" | "none"));
        if element.is("img") {
            if element.attr("alt").is_none() && !presentational {
                sink.report(
                    Truss::ImageAlternative,
                    element.line,
                    format!("{} has no alt attribute", describe(element)),
                );
            }
        } else if element.namespace == Namespace::Svg
            && element.name == "svg"
            && !dom.ancestors(id).any(|a| {
                dom.element(a)
                    .is_some_and(|e| e.namespace == Namespace::Svg && e.name == "svg")
            })
            && !presentational
        {
            let is_image = matches!(
                role.as_deref(),
                Some("img" | "graphics-document" | "graphics-symbol")
            );
            if !is_image {
                sink.report(
                    Truss::ImageAlternative,
                    element.line,
                    "<svg> is neither aria-hidden nor role=\"img\" with a name".to_owned(),
                );
            } else if accname::compute(dom, id).is_empty() {
                sink.report(
                    Truss::ImageAlternative,
                    element.line,
                    "<svg role=\"img\"> has no accessible name".to_owned(),
                );
            }
        }
    }
}

/// The attributes whose value is a list of ids.
const ID_LISTS: &[&str] = &[
    "aria-labelledby",
    "aria-describedby",
    "aria-controls",
    "aria-owns",
    "aria-details",
    "aria-errormessage",
    "aria-activedescendant",
];

fn references(dom: &Dom, elements: &[NodeId], sink: &mut Sink) {
    let mut first: BTreeMap<&str, u32> = BTreeMap::new();
    for id in elements.iter().copied() {
        let Some(element) = dom.element(id) else {
            continue;
        };
        if let Some(value) = element.attr("id").filter(|value| !value.is_empty()) {
            match first.get(value) {
                Some(line) => sink.report(
                    Truss::AriaReferences,
                    element.line,
                    format!("id \"{value}\" is used twice; it is first used on line {line}"),
                ),
                None => {
                    first.insert(value, element.line);
                }
            }
        }
        for attribute in ID_LISTS {
            let Some(value) = element.attr(attribute) else {
                continue;
            };
            for reference in value.split_ascii_whitespace() {
                if dom.by_id(reference).is_none() {
                    sink.report(
                        Truss::AriaReferences,
                        element.line,
                        format!(
                            "{} {attribute} names id \"{reference}\", which does not exist",
                            describe(element)
                        ),
                    );
                }
            }
        }
        if element.is("label")
            && let Some(target) = element.attr("for").filter(|value| !value.is_empty())
            && dom.by_id(target).is_none()
        {
            sink.report(
                Truss::AriaReferences,
                element.line,
                format!("<label> for names id \"{target}\", which does not exist"),
            );
        }
    }
}

fn roles(dom: &Dom, elements: &[NodeId], sink: &mut Sink) {
    for id in elements.iter().copied() {
        let Some(element) = dom.element(id) else {
            continue;
        };
        let tokens = aria::roles(element);
        for token in &tokens {
            if !aria::is_role(token) {
                sink.report(
                    Truss::AriaRoles,
                    element.line,
                    format!(
                        "{} role \"{token}\" is not a WAI-ARIA 1.2 role",
                        describe(element)
                    ),
                );
            }
        }
        let Some(first) = tokens.first().filter(|token| aria::is_role(token)) else {
            continue;
        };
        if aria::natively_supplies(element, first) {
            continue;
        }
        for required in aria::required_attributes(first) {
            let present = element
                .attr(required)
                .is_some_and(|value| !value.trim().is_empty());
            if !present {
                sink.report(
                    Truss::AriaRoles,
                    element.line,
                    format!("{} role \"{first}\" requires {required}", describe(element)),
                );
            }
        }
    }
}

fn focusable_hidden(dom: &Dom, elements: &[NodeId], sink: &mut Sink) {
    for id in elements.iter().copied() {
        let Some(element) = dom.element(id) else {
            continue;
        };
        if !aria::is_focusable(element) || aria::not_rendered(dom, id) || inert(dom, id) {
            continue;
        }
        if aria::aria_hidden(dom, id) {
            sink.report(
                Truss::FocusableHidden,
                element.line,
                format!(
                    "{} is focusable inside aria-hidden=\"true\"",
                    describe(element)
                ),
            );
        }
    }
}

fn inert(dom: &Dom, id: NodeId) -> bool {
    std::iter::once(id)
        .chain(dom.ancestors(id))
        .filter_map(|node| dom.element(node))
        .any(|element| element.attr("inert").is_some())
}

fn tabindex(dom: &Dom, elements: &[NodeId], sink: &mut Sink) {
    for id in elements.iter().copied() {
        let Some(element) = dom.element(id) else {
            continue;
        };
        if let Some(index) = aria::tabindex(element)
            && index > 0
        {
            sink.report(
                Truss::Tabindex,
                element.line,
                format!("{} has tabindex=\"{index}\"", describe(element)),
            );
        }
    }
}

fn nested_interactive(dom: &Dom, elements: &[NodeId], sink: &mut Sink) {
    for id in elements.iter().copied() {
        let Some(element) = dom.element(id) else {
            continue;
        };
        if !aria::is_interactive(element) || aria::hidden_from_assistive_technology(dom, id) {
            continue;
        }
        let container = dom.ancestors(id).find_map(|ancestor| {
            let candidate = dom.element(ancestor)?;
            let holds = candidate.is("button")
                || candidate.is("summary")
                || (candidate.is("a") && candidate.attr("href").is_some());
            holds.then_some(candidate)
        });
        if let Some(container) = container {
            sink.report(
                Truss::NestedInteractive,
                element.line,
                format!(
                    "{} is inside {} from line {}",
                    describe(element),
                    describe(container),
                    container.line
                ),
            );
        }
    }
}

fn table_headers(dom: &Dom, elements: &[NodeId], sink: &mut Sink) {
    for table in elements.iter().copied() {
        let Some(element) = dom.element(table).filter(|e| e.is("table")) else {
            continue;
        };
        if matches!(
            aria::role(element).as_deref(),
            Some("presentation" | "none")
        ) || aria::hidden_from_assistive_technology(dom, table)
        {
            continue;
        }
        let cells: Vec<NodeId> = dom
            .descendants(table)
            .into_iter()
            .filter(|id| {
                dom.element(*id).is_some_and(|e| e.is("th"))
                    && dom
                        .ancestors(*id)
                        .find(|a| dom.element(*a).is_some_and(|e| e.is("table")))
                        == Some(table)
            })
            .collect();
        if cells.is_empty() {
            sink.report(
                Truss::TableHeaders,
                element.line,
                format!("{} has no th header cell", describe(element)),
            );
        }
        for cell in cells {
            let header = dom.element(cell).expect("a header cell is an element");
            let in_head = dom
                .ancestors(cell)
                .take_while(|a| *a != table)
                .any(|a| dom.element(a).is_some_and(|e| e.is("thead")));
            if in_head {
                continue;
            }
            match header
                .attr("scope")
                .map(|value| value.trim().to_ascii_lowercase())
            {
                None => sink.report(
                    Truss::TableHeaders,
                    header.line,
                    "<th> outside a thead has no scope".to_owned(),
                ),
                Some(scope)
                    if !matches!(scope.as_str(), "col" | "row" | "colgroup" | "rowgroup") =>
                {
                    sink.report(
                        Truss::TableHeaders,
                        header.line,
                        format!("<th> scope \"{scope}\" is not col, row, colgroup or rowgroup"),
                    );
                }
                Some(_) => {}
            }
        }
    }
}

#[cfg(test)]
mod tests {
    use super::*;

    /// The findings of one truss over a body fragment wrapped in a document
    /// that is otherwise clean, as `line message` rows.
    fn rows(truss: Truss, body: &str) -> Vec<String> {
        let source = format!(
            "<!doctype html>\n<html lang=en>\n<head><title>T</title></head>\n<body>\n<main><h1>Page</h1>\n{body}\n</main>\n</body>\n</html>\n"
        );
        scan_one(truss, &source)
    }

    fn scan_one(truss: Truss, source: &str) -> Vec<String> {
        let scanned = scan(&[("page.html".to_owned(), source.to_owned())]);
        assert!(scanned.errors.is_empty(), "{:?}", scanned.errors);
        scanned
            .findings
            .into_iter()
            .filter(|slot| slot.truss == truss)
            .map(|slot| slot.finding.text)
            .collect()
    }

    #[test]
    fn a_clean_document_has_no_findings_in_any_truss() {
        let scanned = scan(&[(
            "page.html".to_owned(),
            "<!doctype html><html lang=en><head><title>T</title></head><body>\
             <a href=#m>Skip</a><main id=m><h1>Page</h1><h2>Part</h2>\
             <button>Save</button><img src=a alt=''></main></body></html>"
                .to_owned(),
        )]);
        assert!(scanned.errors.is_empty());
        assert!(
            scanned.findings.is_empty(),
            "{:?}",
            scanned
                .findings
                .iter()
                .map(|f| &f.finding.text)
                .collect::<Vec<_>>()
        );
    }

    #[test]
    fn a_template_marker_is_invalid_input_and_never_a_finding() {
        for body in [
            "<p>{{ name }}</p>",
            "<p title='{% x %}'>a</p>",
            "<p><%= x %></p>",
            "<p>{# c #}</p>",
        ] {
            let scanned = scan(&[(
                "t.html".to_owned(),
                format!(
                    "<!doctype html><html lang=en><title>T</title><body><main><h1>x</h1>{body}"
                ),
            )]);
            assert_eq!(scanned.errors.len(), 1, "{body}");
            assert!(scanned.errors[0].starts_with("t.html:"), "{body}");
            assert!(scanned.findings.is_empty(), "{body}");
        }
        // Braces in script and style text are code, and a lone `{#` is text.
        let scanned = scan(&[(
            "t.html".to_owned(),
            "<!doctype html><html lang=en><title>T</title><body><main><h1>x</h1>\
             <script>var a = {{b: 1}};</script><p>issue {#12</p>"
                .to_owned(),
        )]);
        assert!(scanned.errors.is_empty());
    }

    #[test]
    fn language_and_title_are_required_and_non_empty() {
        assert_eq!(
            scan_one(Truss::DocumentLanguage, "<title>T</title><body><main><h1>a"),
            ["page.html:1 html element has no lang attribute"]
        );
        assert_eq!(
            scan_one(
                Truss::DocumentLanguage,
                "<html lang=' '><title>T</title><body>"
            ),
            ["page.html:1 html element has an empty lang attribute"]
        );
        assert_eq!(
            scan_one(
                Truss::DocumentTitle,
                "<html lang=en><body><svg><title>x</title></svg>"
            ),
            ["page.html:1 document has no title element"]
        );
        assert_eq!(
            scan_one(Truss::DocumentTitle, "<html lang=en><title> </title><body>"),
            ["page.html:1 title element is empty"]
        );
    }

    #[test]
    fn exactly_one_visible_main_landmark_is_required() {
        let page = |body: &str| format!("<html lang=en><title>T</title><body>{body}");
        assert_eq!(
            scan_one(Truss::Landmarks, &page("<h1>a</h1>")),
            ["page.html:1 document has no main landmark"]
        );
        assert_eq!(
            scan_one(
                Truss::Landmarks,
                &page("<main>a</main>\n<div role=main>b</div>")
            )
            .len(),
            1
        );
        assert!(
            scan_one(
                Truss::Landmarks,
                &page("<main>a</main><main hidden>b</main>")
            )
            .is_empty()
        );
    }

    #[test]
    fn a_skip_link_must_land_on_an_id() {
        let page = |body: &str| format!("<html lang=en><title>T</title><body>{body}");
        assert!(
            scan_one(
                Truss::Landmarks,
                &page("<a href=#c>Skip</a><main id=c>a</main>")
            )
            .is_empty()
        );
        assert_eq!(
            scan_one(
                Truss::Landmarks,
                &page("<a href=#gone>Skip</a><main>a</main>")
            ),
            ["page.html:1 skip link href=\"#gone\" names no element in the document"]
        );
        // Only the first focusable element is a skip link.
        assert!(
            scan_one(
                Truss::Landmarks,
                &page("<button>b</button><a href=#gone>x</a><main>a</main>")
            )
            .is_empty()
        );
    }

    #[test]
    fn the_heading_outline_has_one_h1_and_no_skipped_level() {
        assert_eq!(
            rows(Truss::HeadingOrder, "<h3>Deep</h3>"),
            ["page.html:6 <h3> is level 3 after level 1; a level is skipped"]
        );
        assert_eq!(
            rows(Truss::HeadingOrder, "<h1>Again</h1>"),
            ["page.html:6 <h1> is a second level-1 heading; the first is on line 5"]
        );
        assert_eq!(
            rows(
                Truss::HeadingOrder,
                "<div role=heading aria-level=4>Deep</div>"
            )
            .len(),
            1
        );
        assert!(
            rows(
                Truss::HeadingOrder,
                "<h2>A</h2><h3>B</h3><h2>C</h2><h5 hidden>x</h5>"
            )
            .is_empty()
        );
        assert_eq!(
            rows(Truss::HeadingOrder, "<h2></h2>"),
            ["page.html:6 <h2> has no text"]
        );
    }

    #[test]
    fn a_document_without_an_h1_is_a_finding() {
        assert_eq!(
            scan_one(
                Truss::HeadingOrder,
                "<html lang=en><title>T</title><body><main><h2>a</h2></main>"
            ),
            ["page.html:1 document has no level-1 heading"]
        );
    }

    #[test]
    fn every_interactive_element_needs_a_name() {
        assert_eq!(
            rows(Truss::AccessibleName, "<button id=b></button>"),
            ["page.html:6 <button id=\"b\"> has no accessible name"]
        );
        for body in [
            "<a href=x></a>",
            "<input>",
            "<div role=button></div>",
            "<div tabindex=0></div>",
            "<select></select>",
            "<summary></summary>",
        ] {
            assert_eq!(rows(Truss::AccessibleName, body).len(), 1, "{body}");
        }
        for body in [
            "<button aria-label=Go></button>",
            "<label>N <input></label>",
            "<input type=hidden>",
            "<button hidden></button>",
            "<div aria-hidden=true><button></button></div>",
            "<a name=x></a>",
            "<a href=x><img src=i alt=Home></a>",
        ] {
            assert!(rows(Truss::AccessibleName, body).is_empty(), "{body}");
        }
    }

    #[test]
    fn an_aria_name_must_contain_the_visible_label() {
        assert_eq!(
            rows(
                Truss::LabelInName,
                "<button aria-label='Close dialog'>Save</button>"
            ),
            [
                "page.html:6 <button> has the accessible name \"Close dialog\", which does not contain its visible label \"Save\""
            ]
        );
        assert!(
            rows(
                Truss::LabelInName,
                "<button aria-label='  SAVE   draft '>save Draft</button>"
            )
            .is_empty()
        );
        // The visible text only is compared, so an icon-only button passes.
        assert!(
            rows(
                Truss::LabelInName,
                "<button aria-label=Close><svg aria-hidden=true></svg></button>"
            )
            .is_empty()
        );
        assert_eq!(
            rows(
                Truss::LabelInName,
                "<label for=f>Email</label><input id=f aria-label=Address>"
            )
            .len(),
            1
        );
    }

    #[test]
    fn images_and_svg_need_alternatives() {
        assert_eq!(
            rows(Truss::ImageAlternative, "<img src=a>"),
            ["page.html:6 <img> has no alt attribute"]
        );
        assert_eq!(rows(Truss::ImageAlternative, "<svg></svg>").len(), 1);
        assert_eq!(
            rows(Truss::ImageAlternative, "<svg role=img></svg>"),
            ["page.html:6 <svg role=\"img\"> has no accessible name"]
        );
        for body in [
            "<img src=a alt=''>",
            "<img src=a role=presentation>",
            "<svg aria-hidden=true></svg>",
            "<svg role=img aria-label=Chart></svg>",
            "<svg role=img><title>Chart</title></svg>",
            "<svg role=none></svg>",
            "<div aria-hidden=true><img src=a></div>",
        ] {
            assert!(rows(Truss::ImageAlternative, body).is_empty(), "{body}");
        }
    }

    #[test]
    fn references_must_resolve_and_ids_must_be_unique() {
        let found = rows(
            Truss::AriaReferences,
            "<div id=a></div><div id=a></div>\
             <button id=b aria-describedby='a gone' aria-controls=also>x</button>\
             <label for=missing>L</label>",
        );
        assert_eq!(
            found,
            [
                "page.html:6 <button id=\"b\"> aria-controls names id \"also\", which does not exist",
                "page.html:6 <button id=\"b\"> aria-describedby names id \"gone\", which does not exist",
                "page.html:6 <label> for names id \"missing\", which does not exist",
                "page.html:6 id \"a\" is used twice; it is first used on line 6",
            ]
        );
    }

    #[test]
    fn roles_must_exist_and_carry_their_required_state() {
        let found = rows(
            Truss::AriaRoles,
            "<div role=buton></div><div role=checkbox></div><div role=slider aria-valuenow=3></div>\
             <div role=heading></div><input type=checkbox role=switch><div role=combobox></div>",
        );
        assert_eq!(found.len(), 4, "{found:?}");
        assert!(found[0].contains("role \"buton\" is not a WAI-ARIA 1.2 role"));
        assert!(found[1].contains("role \"checkbox\" requires aria-checked"));
        assert!(found[2].contains("role \"combobox\" requires aria-expanded"));
        assert!(found[3].contains("role \"heading\" requires aria-level"));
        assert!(rows(Truss::AriaRoles, "<h2 role=heading>x</h2>").is_empty());
    }

    #[test]
    fn a_focusable_element_must_not_hide_inside_aria_hidden() {
        assert_eq!(
            rows(
                Truss::FocusableHidden,
                "<div aria-hidden=true><a href=x>y</a></div>"
            ),
            ["page.html:6 <a> is focusable inside aria-hidden=\"true\""]
        );
        for body in [
            "<div aria-hidden=true><a href=x tabindex=-1>y</a></div>",
            "<div aria-hidden=true><button disabled>y</button></div>",
            "<div aria-hidden=true hidden><button>y</button></div>",
            "<div aria-hidden=true inert><button>y</button></div>",
            "<div aria-hidden=true><span>y</span></div>",
        ] {
            assert!(rows(Truss::FocusableHidden, body).is_empty(), "{body}");
        }
    }

    #[test]
    fn a_positive_tabindex_is_a_finding_and_zero_and_negative_are_not() {
        assert_eq!(rows(Truss::Tabindex, "<div tabindex=3></div>").len(), 1);
        assert!(
            rows(
                Truss::Tabindex,
                "<div tabindex=0></div><div tabindex=-1></div>"
            )
            .is_empty()
        );
    }

    #[test]
    fn a_control_must_not_nest_inside_a_link_button_or_summary() {
        assert_eq!(
            rows(
                Truss::NestedInteractive,
                "<button id=o><a href=x>in</a></button>"
            ),
            ["page.html:6 <a> is inside <button id=\"o\"> from line 6"]
        );
        assert_eq!(
            rows(
                Truss::NestedInteractive,
                "<a href=x><input aria-label=q></a>"
            )
            .len(),
            1
        );
        assert_eq!(
            rows(
                Truss::NestedInteractive,
                "<details><summary><button>x</button></summary></details>"
            )
            .len(),
            1
        );
        assert!(
            rows(
                Truss::NestedInteractive,
                "<a href=x><img src=i alt=i></a><a name=n><button>b</button></a>"
            )
            .is_empty()
        );
    }

    #[test]
    fn data_tables_need_header_cells_with_a_scope() {
        let found = rows(
            Truss::TableHeaders,
            "<table><tr><td>a</table>\
             <table><thead><tr><th>h</th></tr></thead><tbody><tr><th>r</th><th scope=bad>b</th><td>c</td></tr></tbody></table>\
             <table role=presentation><tr><td>layout</table>",
        );
        assert_eq!(found.len(), 3, "{found:?}");
        assert!(found[0].contains("<table> has no th header cell"));
        assert!(found[1].contains("<th> outside a thead has no scope"));
        assert!(found[2].contains("scope \"bad\""));
    }
}
