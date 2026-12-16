//! A simplified accessible name computation, after the W3C Accessible Name
//! and Description Computation 1.2 (accname) and HTML-AAM. For an element it
//! returns the name an assistive technology would announce and where the
//! name came from, in this order:
//!
//! 1. `aria-labelledby`: the names of the elements the ids resolve to, in
//!    id order, joined by a space. A referenced element counts even when it
//!    is hidden; ids that resolve to nothing are skipped.
//! 2. `aria-label`, when it is not blank.
//! 3. The native label: `alt` of an image or image button, the `value` (or
//!    default label) of a button input, the `<label>` elements of a form
//!    control, the `<title>` of an `<svg>`.
//! 4. The content of the element, for elements and roles that name from
//!    content: the text of its subtree, skipping hidden content, with the
//!    alternative of an image, an svg or a nested element that has its own
//!    name.
//! 5. The `title` attribute.
//!
//! Known limits, each of which can only make the computed name differ from
//! a browser's on unusual markup: CSS is not read, so `::before` and
//! `::after` content and `display` set by a style sheet are invisible here;
//! the `placeholder` attribute is never a name, though browsers use it as a
//! last resort; an embedded control inside a label contributes nothing;
//! `aria-description`, `aria-describedby` and tooltips are not names;
//! `<area>`, `<fieldset>` legends, `<table>` captions and `<figure>`
//! captions are not computed because none is a control the checks name.

use crate::aria;
use crate::html::{Dom, Element, Namespace, NodeId};

/// Where a computed name came from.
#[derive(Clone, Copy, Debug, PartialEq, Eq)]
pub enum Source {
    Labelledby,
    AriaLabel,
    /// `<label>` elements, or the default label of a button input.
    Label,
    /// `alt`, or the `<title>` of an svg.
    Alternative,
    /// The `value` of a button input.
    Value,
    Content,
    Title,
    None,
}

/// An accessible name and its source; blank text means no name.
#[derive(Clone, Debug, PartialEq, Eq)]
pub struct Name {
    pub text: String,
    pub source: Source,
}

impl Name {
    fn none() -> Name {
        Name {
            text: String::new(),
            source: Source::None,
        }
    }

    pub fn is_empty(&self) -> bool {
        self.text.is_empty()
    }
}

/// How a node is reached: in a traversal every element names from its
/// content, a node a `aria-labelledby` points at is read even when hidden,
/// and a control is not read through itself.
#[derive(Clone, Copy, Default)]
struct Walk {
    traversal: bool,
    in_labelledby: bool,
    referenced: bool,
    skip: Option<NodeId>,
}

/// Collapses whitespace runs to one space and trims the ends.
pub fn collapse(text: &str) -> String {
    text.split_whitespace().collect::<Vec<_>>().join(" ")
}

/// The accessible name of an element.
pub fn compute(dom: &Dom, id: NodeId) -> Name {
    name_of(dom, id, Walk::default())
}

fn name_of(dom: &Dom, id: NodeId, walk: Walk) -> Name {
    let Some(element) = dom.element(id) else {
        return Name::none();
    };
    // Inside a traversal each hidden element was already skipped by its
    // parent, so only the element's own markup decides; a referenced
    // element is read even when it is hidden.
    let hidden = if walk.traversal {
        aria::removes_from_rendering(element)
            || element
                .attr("aria-hidden")
                .is_some_and(|value| value.trim() == "true")
    } else {
        aria::hidden_from_assistive_technology(dom, id)
    };
    if hidden && !walk.referenced {
        return Name::none();
    }
    if !walk.in_labelledby
        && let Some(ids) = element.attr("aria-labelledby")
    {
        let parts: Vec<String> = ids
            .split_ascii_whitespace()
            .filter_map(|reference| dom.by_id(reference))
            .map(|target| {
                text_alternative(
                    dom,
                    target,
                    Walk {
                        traversal: true,
                        in_labelledby: true,
                        referenced: true,
                        skip: walk.skip,
                    },
                )
            })
            .collect();
        let text = collapse(&parts.join(" "));
        if !text.is_empty() {
            return Name {
                text,
                source: Source::Labelledby,
            };
        }
    }
    if let Some(label) = element.attr("aria-label") {
        let text = collapse(label);
        if !text.is_empty() {
            return Name {
                text,
                source: Source::AriaLabel,
            };
        }
    }
    native(dom, id, element, walk)
}

/// The text a node contributes when another name reads through it.
fn text_alternative(dom: &Dom, id: NodeId, walk: Walk) -> String {
    if let Some((text, _)) = dom.text(id) {
        return text.to_owned();
    }
    let Some(element) = dom.element(id) else {
        return String::new();
    };
    if Some(id) == walk.skip {
        return String::new();
    }
    let name = name_of(dom, id, walk);
    // A block-level element reads as its own run of words.
    if is_block(element) {
        format!(" {} ", name.text)
    } else {
        name.text
    }
}

fn is_block(element: &Element) -> bool {
    element.namespace == Namespace::Html
        && matches!(
            element.name.as_str(),
            "address"
                | "article"
                | "aside"
                | "blockquote"
                | "br"
                | "dd"
                | "details"
                | "div"
                | "dl"
                | "dt"
                | "fieldset"
                | "figcaption"
                | "figure"
                | "footer"
                | "form"
                | "h1"
                | "h2"
                | "h3"
                | "h4"
                | "h5"
                | "h6"
                | "header"
                | "hr"
                | "li"
                | "main"
                | "nav"
                | "ol"
                | "p"
                | "pre"
                | "section"
                | "table"
                | "tr"
                | "td"
                | "th"
                | "ul"
        )
}

fn input_type(element: &Element) -> String {
    element
        .attr("type")
        .map(|value| value.trim().to_ascii_lowercase())
        .unwrap_or_default()
}

/// Whether `<label>` elements can name this element.
fn labelable(element: &Element) -> bool {
    element.namespace == Namespace::Html
        && match element.name.as_str() {
            "button" | "meter" | "output" | "progress" | "select" | "textarea" => true,
            "input" => input_type(element) != "hidden",
            _ => false,
        }
}

fn native(dom: &Dom, id: NodeId, element: &Element, walk: Walk) -> Name {
    let from = |text: &str, source: Source| Name {
        text: collapse(text),
        source,
    };
    let titled = |name: Name| {
        if name.is_empty() {
            element
                .attr("title")
                .map(|title| from(title, Source::Title))
                .unwrap_or_else(Name::none)
        } else {
            name
        }
    };
    if element.namespace == Namespace::Svg {
        if element.name == "svg" {
            let title = dom.children(id).iter().copied().find(|child| {
                dom.element(*child)
                    .is_some_and(|c| c.namespace == Namespace::Svg && c.name == "title")
            });
            if let Some(title) = title {
                let text = content(dom, title, walk);
                if !text.is_empty() {
                    return from(&text, Source::Alternative);
                }
            }
        }
        return named_by_content(dom, id, element, walk, titled);
    }
    if element.namespace != Namespace::Html {
        return Name::none();
    }
    match element.name.as_str() {
        "img" => titled(from(element.attr("alt").unwrap_or(""), Source::Alternative)),
        "input" => match input_type(element).as_str() {
            "image" => titled(from(element.attr("alt").unwrap_or(""), Source::Alternative)),
            "submit" | "reset" | "button" => {
                let value = from(element.attr("value").unwrap_or(""), Source::Value);
                if !value.is_empty() {
                    return value;
                }
                let default = match input_type(element).as_str() {
                    "submit" => "Submit",
                    "reset" => "Reset",
                    _ => "",
                };
                titled(from(default, Source::Label))
            }
            _ => {
                let labels = labels_text(dom, id, element);
                titled(from(&labels, Source::Label))
            }
        },
        "select" | "textarea" | "meter" | "progress" | "output" => {
            let labels = labels_text(dom, id, element);
            titled(from(&labels, Source::Label))
        }
        "button" => {
            let labels = labels_text(dom, id, element);
            if !labels.is_empty() {
                return from(&labels, Source::Label);
            }
            named_by_content(dom, id, element, walk, titled)
        }
        _ => named_by_content(dom, id, element, walk, titled),
    }
}

/// The content name of an element that may take one, then its title.
fn named_by_content(
    dom: &Dom,
    id: NodeId,
    element: &Element,
    walk: Walk,
    titled: impl Fn(Name) -> Name,
) -> Name {
    let allowed = walk.traversal || names_from_content(element);
    if allowed {
        let text = content(dom, id, walk);
        if !text.is_empty() {
            return Name {
                text,
                source: Source::Content,
            };
        }
    }
    titled(Name::none())
}

/// Whether the element's own role, explicit or native, names from content.
pub fn names_from_content(element: &Element) -> bool {
    if let Some(role) = aria::role(element) {
        return aria::CONTENT_NAMED_ROLES.contains(&role.as_str()) && role != "generic";
    }
    element.namespace == Namespace::Html
        && matches!(
            element.name.as_str(),
            "a" | "button"
                | "summary"
                | "h1"
                | "h2"
                | "h3"
                | "h4"
                | "h5"
                | "h6"
                | "li"
                | "th"
                | "td"
                | "caption"
                | "dt"
                | "dd"
                | "option"
                | "figcaption"
                | "legend"
                | "label"
        )
}

/// The text of an element's subtree, hidden content skipped.
fn content(dom: &Dom, id: NodeId, walk: Walk) -> String {
    let walk = Walk {
        traversal: true,
        referenced: false,
        ..walk
    };
    let parts: Vec<String> = dom
        .children(id)
        .iter()
        .map(|child| text_alternative(dom, *child, walk))
        .collect();
    collapse(&parts.concat())
}

/// The text of the `<label>` elements that name a control: those whose
/// `for` is the control's `id`, and the label that wraps the control and
/// has no `for` of its own.
fn labels_text(dom: &Dom, id: NodeId, control: &Element) -> String {
    if !labelable(control) {
        return String::new();
    }
    let own_id = control.attr("id").filter(|value| !value.is_empty());
    let walk = Walk {
        traversal: true,
        skip: Some(id),
        ..Walk::default()
    };
    let mut texts = Vec::new();
    for label in dom.elements() {
        let Some(element) = dom.element(label).filter(|element| element.is("label")) else {
            continue;
        };
        let associated = match element.attr("for") {
            Some(target) => own_id == Some(target) && dom.by_id(target) == Some(id),
            None => dom.ancestors(id).any(|ancestor| ancestor == label),
        };
        if associated && !aria::hidden_from_assistive_technology(dom, label) {
            texts.push(content(dom, label, walk));
        }
    }
    collapse(&texts.join(" "))
}

/// The text a sighted user reads on a control: the text nodes of the
/// element, or of its `<label>`, or the value of a button input, with
/// hidden content skipped. Images and `aria-label` are not visible text.
pub fn visible_label(dom: &Dom, id: NodeId) -> String {
    let Some(element) = dom.element(id) else {
        return String::new();
    };
    if element.is("input") {
        return match input_type(element).as_str() {
            "submit" | "reset" | "button" => collapse(element.attr("value").unwrap_or("")),
            "image" => String::new(),
            _ => label_text(dom, id, element),
        };
    }
    if names_from_content(element) && !element.is("th") && !element.is("td") {
        return rendered_text(dom, id, None);
    }
    label_text(dom, id, element)
}

fn label_text(dom: &Dom, id: NodeId, control: &Element) -> String {
    if !labelable(control) {
        return String::new();
    }
    let own_id = control.attr("id").filter(|value| !value.is_empty());
    let texts: Vec<String> = dom
        .elements()
        .into_iter()
        .filter(|label| {
            dom.element(*label).is_some_and(|element| {
                element.is("label")
                    && match element.attr("for") {
                        Some(target) => own_id == Some(target) && dom.by_id(target) == Some(id),
                        None => dom.ancestors(id).any(|ancestor| ancestor == *label),
                    }
            })
        })
        .map(|label| rendered_text(dom, label, Some(id)))
        .collect();
    collapse(&texts.join(" "))
}

/// The text nodes beneath an element that assistive technology and sight
/// both reach, in document order.
fn rendered_text(dom: &Dom, id: NodeId, skip: Option<NodeId>) -> String {
    let mut out = String::new();
    for node in dom.descendants(id) {
        if let Some((text, _)) = dom.text(node) {
            let inside_skip = skip.is_some_and(|skipped| dom.ancestors(node).any(|a| a == skipped));
            let parent_is_text_data = dom
                .parent(node)
                .and_then(|parent| dom.element(parent))
                .is_some_and(|parent| matches!(parent.name.as_str(), "script" | "style"));
            if !inside_skip
                && !parent_is_text_data
                && !aria::hidden_from_assistive_technology(dom, node)
                && !dom.ancestors(node).take_while(|a| *a != id).any(|a| {
                    dom.element(a)
                        .is_some_and(|e| e.namespace == Namespace::Svg && e.name == "title")
                })
            {
                out.push_str(text);
            }
        }
    }
    collapse(&out)
}

#[cfg(test)]
mod tests {
    use super::*;

    /// The name of the element carrying `id="t"`.
    fn name(markup: &str) -> Name {
        let dom = Dom::parse(&format!("<body>{markup}"));
        let target = dom.by_id("t").expect("a target with id t");
        compute(&dom, target)
    }

    fn text(markup: &str) -> String {
        name(markup).text
    }

    #[test]
    fn labelledby_wins_over_label_and_content() {
        let found = name(
            "<span id=a>One</span><span id=b hidden>Two</span>\
             <button id=t aria-labelledby='a b missing' aria-label=Ignored>Content</button>",
        );
        assert_eq!(found.text, "One Two");
        assert_eq!(found.source, Source::Labelledby);
    }

    #[test]
    fn unresolved_labelledby_falls_through_to_the_next_source() {
        let found = name("<button id=t aria-labelledby=nowhere aria-label=Close>x</button>");
        assert_eq!(found.text, "Close");
        assert_eq!(found.source, Source::AriaLabel);
    }

    #[test]
    fn a_blank_aria_label_is_not_a_name() {
        assert_eq!(text("<button id=t aria-label='  '>Save</button>"), "Save");
    }

    #[test]
    fn content_skips_hidden_subtrees_and_reads_image_alternatives() {
        assert_eq!(
            text(
                "<a id=t href=x>Read <span aria-hidden=true>icon</span><img src=i alt='the docs'> <b hidden>no</b>now</a>"
            ),
            "Read the docs now"
        );
    }

    #[test]
    fn an_icon_only_link_with_an_svg_title_is_named_by_it() {
        assert_eq!(
            text("<a id=t href=x><svg><title>Settings</title></svg></a>"),
            "Settings"
        );
    }

    #[test]
    fn block_children_separate_words_and_inline_children_do_not() {
        assert_eq!(
            text("<a id=t href=x><div>One</div><div>Two</div></a>"),
            "One Two"
        );
        assert_eq!(text("<a id=t href=x>Sav<b>ed</b></a>"), "Saved");
    }

    #[test]
    fn a_label_for_names_a_control_and_a_wrapping_label_names_its_control() {
        assert_eq!(text("<label for=t>Email</label><input id=t>"), "Email");
        assert_eq!(text("<label>Phone <input id=t></label>"), "Phone");
        // A label with a `for` that names another control does not wrap.
        assert_eq!(
            text("<label for=other>Other <input id=t></label><input id=other>"),
            ""
        );
    }

    #[test]
    fn two_labels_join_in_document_order() {
        assert_eq!(
            text("<label for=t>First</label><label for=t>Second</label><input id=t>"),
            "First Second"
        );
    }

    #[test]
    fn button_inputs_use_value_then_the_default_label_then_title() {
        assert_eq!(text("<input id=t type=button value=Go>"), "Go");
        assert_eq!(text("<input id=t type=submit>"), "Submit");
        assert_eq!(text("<input id=t type=button title=Tip>"), "Tip");
        assert_eq!(text("<input id=t type=button>"), "");
    }

    #[test]
    fn image_buttons_and_images_use_alt() {
        assert_eq!(text("<input id=t type=image alt=Search>"), "Search");
        assert_eq!(text("<img id=t alt='' title=T>"), "T");
        assert_eq!(text("<img id=t alt=''>"), "");
    }

    #[test]
    fn title_is_the_last_resort_and_placeholder_is_never_a_name() {
        assert_eq!(text("<input id=t title='Search site'>"), "Search site");
        assert_eq!(text("<input id=t placeholder='Search'>"), "");
        assert_eq!(text("<button id=t title=Tip></button>"), "Tip");
    }

    #[test]
    fn a_hidden_element_has_no_name_but_a_referenced_one_is_read() {
        assert_eq!(text("<button id=t hidden>Hidden</button>"), "");
        assert_eq!(
            text("<div id=a hidden>Secret</div><input id=t aria-labelledby=a>"),
            "Secret"
        );
    }

    #[test]
    fn a_role_that_does_not_name_from_content_needs_a_label() {
        assert_eq!(text("<div id=t role=textbox>Typed</div>"), "");
        assert_eq!(text("<div id=t role=button>Press</div>"), "Press");
    }

    #[test]
    fn a_self_referencing_labelledby_terminates() {
        assert_eq!(text("<button id=t aria-labelledby=t>Self</button>"), "Self");
    }

    #[test]
    fn visible_label_is_the_rendered_text_not_the_aria_name() {
        let dom = Dom::parse(
            "<body><button id=t aria-label='Close dialog'>Close <span aria-hidden=true>x</span></button>\
             <label for=f>Email</label><input id=f aria-label='Mail'>",
        );
        assert_eq!(visible_label(&dom, dom.by_id("t").unwrap()), "Close");
        assert_eq!(visible_label(&dom, dom.by_id("f").unwrap()), "Email");
    }
}
