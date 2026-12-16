//! The WAI-ARIA 1.2 vocabulary and the element predicates the accessibility
//! checks share: which role tokens exist, which states a role requires,
//! and which elements are interactive, focusable or hidden. Every predicate
//! reads the markup alone: no style sheet is consulted, so an element is
//! hidden only by an attribute or an inline `style`.

use crate::html::{Dom, Element, NodeId};

/// The roles of WAI-ARIA 1.2, its DPUB and graphics modules; the abstract
/// roles are not here, because an author may not use them.
const ROLES: &[&str] = &[
    "alert",
    "alertdialog",
    "application",
    "article",
    "banner",
    "blockquote",
    "button",
    "caption",
    "cell",
    "checkbox",
    "code",
    "columnheader",
    "combobox",
    "complementary",
    "contentinfo",
    "definition",
    "deletion",
    "dialog",
    "directory",
    "document",
    "emphasis",
    "feed",
    "figure",
    "form",
    "generic",
    "grid",
    "gridcell",
    "group",
    "heading",
    "img",
    "insertion",
    "link",
    "list",
    "listbox",
    "listitem",
    "log",
    "main",
    "marquee",
    "math",
    "menu",
    "menubar",
    "menuitem",
    "menuitemcheckbox",
    "menuitemradio",
    "meter",
    "navigation",
    "none",
    "note",
    "option",
    "paragraph",
    "presentation",
    "progressbar",
    "radio",
    "radiogroup",
    "region",
    "row",
    "rowgroup",
    "rowheader",
    "scrollbar",
    "search",
    "searchbox",
    "separator",
    "slider",
    "spinbutton",
    "status",
    "strong",
    "subscript",
    "superscript",
    "switch",
    "tab",
    "table",
    "tablist",
    "tabpanel",
    "term",
    "textbox",
    "time",
    "timer",
    "toolbar",
    "tooltip",
    "tree",
    "treegrid",
    "treeitem",
    "doc-abstract",
    "doc-acknowledgments",
    "doc-afterword",
    "doc-appendix",
    "doc-backlink",
    "doc-biblioentry",
    "doc-bibliography",
    "doc-biblioref",
    "doc-chapter",
    "doc-colophon",
    "doc-conclusion",
    "doc-cover",
    "doc-credit",
    "doc-credits",
    "doc-dedication",
    "doc-endnote",
    "doc-endnotes",
    "doc-epigraph",
    "doc-epilogue",
    "doc-errata",
    "doc-example",
    "doc-footnote",
    "doc-foreword",
    "doc-glossary",
    "doc-glossref",
    "doc-index",
    "doc-introduction",
    "doc-noteref",
    "doc-notice",
    "doc-pagebreak",
    "doc-pagelist",
    "doc-part",
    "doc-preface",
    "doc-prologue",
    "doc-pullquote",
    "doc-qna",
    "doc-subtitle",
    "doc-tip",
    "doc-toc",
    "graphics-document",
    "graphics-object",
    "graphics-symbol",
];

/// Whether a token names a role an author may use.
pub fn is_role(token: &str) -> bool {
    ROLES.contains(&token)
}

/// The role tokens of an element's `role` attribute, lowercase, in order.
pub fn roles(element: &Element) -> Vec<String> {
    element
        .attr("role")
        .map(|value| {
            value
                .split_ascii_whitespace()
                .map(str::to_ascii_lowercase)
                .collect()
        })
        .unwrap_or_default()
}

/// The first role token, the one an assistive technology uses.
pub fn role(element: &Element) -> Option<String> {
    roles(element).into_iter().next()
}

/// The states and properties a role requires its element to carry.
pub fn required_attributes(role: &str) -> &'static [&'static str] {
    match role {
        "checkbox" | "switch" | "radio" | "menuitemcheckbox" | "menuitemradio" => &["aria-checked"],
        "slider" | "scrollbar" => &["aria-valuenow"],
        "combobox" => &["aria-expanded"],
        "heading" => &["aria-level"],
        "option" => &["aria-selected"],
        _ => &[],
    }
}

/// Whether the element's native semantics already supply the state a role
/// requires, so the explicit role needs no `aria-*` attribute for it.
pub fn natively_supplies(element: &Element, role: &str) -> bool {
    let input_type = element.attr("type").map(str::to_ascii_lowercase);
    let input_type = input_type.as_deref();
    match role {
        "checkbox" | "switch" => element.is("input") && input_type == Some("checkbox"),
        "radio" => element.is("input") && input_type == Some("radio"),
        "slider" => element.is("input") && input_type == Some("range"),
        "heading" => heading_level(element).is_some(),
        "combobox" => element.is("select"),
        "option" => element.is("option"),
        _ => false,
    }
}

/// The level of an `h1` to `h6` element.
pub fn heading_level(element: &Element) -> Option<u32> {
    if element.namespace != crate::html::Namespace::Html {
        return None;
    }
    match element.name.as_str() {
        "h1" => Some(1),
        "h2" => Some(2),
        "h3" => Some(3),
        "h4" => Some(4),
        "h5" => Some(5),
        "h6" => Some(6),
        _ => None,
    }
}

/// The roles whose element is operable with a keyboard or pointer.
const INTERACTIVE_ROLES: &[&str] = &[
    "button",
    "link",
    "checkbox",
    "menuitem",
    "menuitemcheckbox",
    "menuitemradio",
    "option",
    "radio",
    "slider",
    "spinbutton",
    "switch",
    "tab",
    "textbox",
    "searchbox",
    "combobox",
    "listbox",
    "treeitem",
    "scrollbar",
];

/// The roles that take their name from their content.
pub const CONTENT_NAMED_ROLES: &[&str] = &[
    "button",
    "link",
    "checkbox",
    "menuitem",
    "menuitemcheckbox",
    "menuitemradio",
    "option",
    "radio",
    "switch",
    "tab",
    "treeitem",
    "heading",
    "cell",
    "columnheader",
    "rowheader",
    "gridcell",
    "tooltip",
    "row",
    "listitem",
    "term",
    "definition",
    "figure",
    "caption",
    "paragraph",
    "strong",
    "emphasis",
    "code",
    "deletion",
    "insertion",
    "subscript",
    "superscript",
    "time",
    "blockquote",
    "generic",
];

/// An element's `tabindex` as an integer, when it carries a valid one.
pub fn tabindex(element: &Element) -> Option<i32> {
    element.attr("tabindex")?.trim().parse().ok()
}

fn input_type(element: &Element) -> String {
    element
        .attr("type")
        .map(str::to_ascii_lowercase)
        .unwrap_or_default()
}

/// Whether the element is a control a user operates: a link with an `href`,
/// a button, a summary, a form control other than a hidden input, an element
/// with an interactive role, or any element in the tab order.
pub fn is_interactive(element: &Element) -> bool {
    if element.namespace != crate::html::Namespace::Html {
        return tabindex(element).is_some_and(|index| index >= 0)
            || roles(element)
                .first()
                .is_some_and(|role| INTERACTIVE_ROLES.contains(&role.as_str()));
    }
    let native = match element.name.as_str() {
        "a" => element.attr("href").is_some(),
        "button" | "summary" | "select" | "textarea" => true,
        "input" => input_type(element) != "hidden",
        _ => false,
    };
    native
        || tabindex(element).is_some_and(|index| index >= 0)
        || roles(element)
            .first()
            .is_some_and(|role| INTERACTIVE_ROLES.contains(&role.as_str()))
}

/// Whether the element can take keyboard focus: natively or by `tabindex`.
/// A negative `tabindex` is focusable by script only and is not counted.
pub fn is_focusable(element: &Element) -> bool {
    if let Some(index) = tabindex(element) {
        return index >= 0;
    }
    if element.namespace != crate::html::Namespace::Html || element.attr("disabled").is_some() {
        return false;
    }
    match element.name.as_str() {
        "a" => element.attr("href").is_some(),
        "button" | "summary" | "select" | "textarea" => true,
        "input" => input_type(element) != "hidden",
        _ => element
            .attr("contenteditable")
            .is_some_and(|value| value.is_empty() || value.eq_ignore_ascii_case("true")),
    }
}

/// Whether an inline `style` attribute removes the element from rendering.
fn style_hides(style: &str) -> bool {
    style.split(';').any(|declaration| {
        let Some((name, value)) = declaration.split_once(':') else {
            return false;
        };
        let name = name.trim().to_ascii_lowercase();
        let value = value.trim().to_ascii_lowercase();
        (name == "display" && value.starts_with("none"))
            || (name == "visibility"
                && (value.starts_with("hidden") || value.starts_with("collapse")))
    })
}

/// Whether the element itself is removed from rendering by markup: the
/// `hidden` attribute, an inline `display: none` or `visibility: hidden`.
pub fn removes_from_rendering(element: &Element) -> bool {
    element.attr("hidden").is_some() || element.attr("style").is_some_and(style_hides)
}

/// Whether the element or an ancestor is removed from rendering.
pub fn not_rendered(dom: &Dom, id: NodeId) -> bool {
    std::iter::once(id)
        .chain(dom.ancestors(id))
        .filter_map(|node| dom.element(node))
        .any(removes_from_rendering)
}

/// Whether the element or an ancestor is `aria-hidden="true"`.
pub fn aria_hidden(dom: &Dom, id: NodeId) -> bool {
    std::iter::once(id)
        .chain(dom.ancestors(id))
        .filter_map(|node| dom.element(node))
        .any(|element| {
            element
                .attr("aria-hidden")
                .is_some_and(|v| v.trim() == "true")
        })
}

/// Whether assistive technology skips the element: not rendered, or inside
/// an `aria-hidden` subtree.
pub fn hidden_from_assistive_technology(dom: &Dom, id: NodeId) -> bool {
    not_rendered(dom, id) || aria_hidden(dom, id)
}

#[cfg(test)]
mod tests {
    use super::*;

    fn element(markup: &str) -> Element {
        let dom = Dom::parse(&format!("<body>{markup}"));
        let id = dom.elements().into_iter().last().unwrap();
        dom.element(id).unwrap().clone()
    }

    #[test]
    fn abstract_and_unknown_roles_are_not_roles() {
        assert!(is_role("button"));
        assert!(is_role("doc-toc"));
        assert!(!is_role("widget"));
        assert!(!is_role("command"));
        assert!(!is_role("buton"));
    }

    #[test]
    fn a_native_checkbox_supplies_the_checked_state() {
        let input = element("<input type=checkbox role=switch>");
        assert!(natively_supplies(&input, "switch"));
        assert!(!natively_supplies(
            &element("<div role=checkbox>"),
            "checkbox"
        ));
    }

    #[test]
    fn interactive_elements_follow_the_native_and_role_rules() {
        assert!(is_interactive(&element("<a href=x>y</a>")));
        assert!(!is_interactive(&element("<a name=x>y</a>")));
        assert!(!is_interactive(&element("<input type=hidden>")));
        assert!(is_interactive(&element("<div role=button>")));
        assert!(is_interactive(&element("<div tabindex=0>")));
        assert!(!is_interactive(&element("<div tabindex=-1>")));
        assert!(!is_interactive(&element("<div role=navigation>")));
    }

    #[test]
    fn a_negative_tabindex_is_not_focusable_but_a_disabled_button_is_not_either() {
        assert!(!is_focusable(&element("<div tabindex=-1>")));
        assert!(!is_focusable(&element("<button disabled>x</button>")));
        assert!(is_focusable(&element("<button>x</button>")));
    }

    #[test]
    fn inline_styles_hide_only_by_display_or_visibility() {
        assert!(removes_from_rendering(&element(
            "<p style='color:red; display:none'>"
        )));
        assert!(removes_from_rendering(&element(
            "<p style='visibility: hidden'>"
        )));
        assert!(!removes_from_rendering(&element("<p style='opacity:0'>")));
    }
}
