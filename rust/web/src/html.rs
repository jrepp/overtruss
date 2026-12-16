//! The HTML parse path of the `html.a11y` trusses. A final document is
//! parsed with html5ever, the WHATWG tokenizer and tree builder, so the
//! checks read the tree a browser builds: implied `html`, `head` and `body`
//! elements exist, misnested markup is repaired the way a browser repairs
//! it, and character references are decoded.
//!
//! Every html5ever type stays inside this module. The tree sink builds a
//! plain arena [`Dom`] of owned strings that the rest of the crate reads,
//! the way oxc stays inside `js.rs`. An element records the line the parser
//! was reading when the start tag completed, which is the line of the tag's
//! closing `>`; a tag written across lines reports its last line.
//!
//! Content of a `<template>` element is inert and is not attached to the
//! tree, so a check never reads it as part of the document.

use html5ever::interface::{ElementFlags, NodeOrText, QuirksMode, TreeSink};
use html5ever::tendril::{StrTendril, TendrilSink};
use html5ever::{Attribute, ExpandedName, ParseOpts, QualName, parse_document};
use std::borrow::Cow;
use std::cell::{Cell, RefCell};
use std::collections::HashMap;
use std::rc::Rc;

/// An index into a [`Dom`]'s arena.
pub type NodeId = usize;

/// The namespace an element lives in; only the three a document can hold.
#[derive(Clone, Copy, Debug, PartialEq, Eq)]
pub enum Namespace {
    Html,
    Svg,
    MathMl,
}

/// One element: its lowercase local name, its attributes in source order
/// with the first occurrence of a repeated name kept, and its line.
#[derive(Debug, Clone)]
pub struct Element {
    pub name: String,
    pub namespace: Namespace,
    pub attributes: Vec<(String, String)>,
    pub line: u32,
}

impl Element {
    /// The value of an attribute, when the element carries it.
    pub fn attr(&self, name: &str) -> Option<&str> {
        self.attributes
            .iter()
            .find(|(key, _)| key == name)
            .map(|(_, value)| value.as_str())
    }

    /// Whether the element is an HTML element of this local name.
    pub fn is(&self, name: &str) -> bool {
        self.namespace == Namespace::Html && self.name == name
    }
}

#[derive(Debug)]
enum Data {
    Document,
    Element(Element),
    Text { text: String, line: u32 },
    Other,
}

#[derive(Debug)]
struct Node {
    parent: Option<NodeId>,
    children: Vec<NodeId>,
    data: Data,
}

/// The parsed document: an arena of nodes, the document node first.
#[derive(Debug)]
pub struct Dom {
    nodes: Vec<Node>,
    /// The first element in document order for each `id` value.
    ids: HashMap<String, NodeId>,
}

impl Dom {
    /// Parses a document. HTML parsing never fails: any input yields a tree.
    pub fn parse(source: &str) -> Dom {
        parse_document(Sink::default(), ParseOpts::default()).one(source)
    }

    pub fn document(&self) -> NodeId {
        0
    }

    pub fn element(&self, id: NodeId) -> Option<&Element> {
        match &self.nodes[id].data {
            Data::Element(element) => Some(element),
            _ => None,
        }
    }

    /// The text of a text node and the line it started on.
    pub fn text(&self, id: NodeId) -> Option<(&str, u32)> {
        match &self.nodes[id].data {
            Data::Text { text, line } => Some((text.as_str(), *line)),
            _ => None,
        }
    }

    pub fn children(&self, id: NodeId) -> &[NodeId] {
        &self.nodes[id].children
    }

    pub fn parent(&self, id: NodeId) -> Option<NodeId> {
        self.nodes[id].parent
    }

    /// Every node beneath `root`, root excluded, in document order.
    pub fn descendants(&self, root: NodeId) -> Vec<NodeId> {
        let mut out = Vec::new();
        let mut stack: Vec<NodeId> = self.nodes[root].children.iter().rev().copied().collect();
        while let Some(id) = stack.pop() {
            out.push(id);
            stack.extend(self.nodes[id].children.iter().rev().copied());
        }
        out
    }

    /// Every element of the document in document order.
    pub fn elements(&self) -> Vec<NodeId> {
        self.descendants(self.document())
            .into_iter()
            .filter(|id| self.element(*id).is_some())
            .collect()
    }

    /// The nearest ancestors of an element, nearest first.
    pub fn ancestors(&self, id: NodeId) -> impl Iterator<Item = NodeId> + '_ {
        std::iter::successors(self.parent(id), |parent| self.parent(*parent))
    }

    /// The first element, in document order, whose `id` attribute is `id`.
    pub fn by_id(&self, id: &str) -> Option<NodeId> {
        self.ids.get(id).copied()
    }
}

/// The tree sink: an append-only arena behind a `RefCell`, because the tree
/// builder drives the sink through shared references.
struct Sink {
    nodes: RefCell<Vec<Node>>,
    /// Template contents per template element, kept off the tree.
    templates: RefCell<Vec<(NodeId, NodeId)>>,
    line: Cell<u32>,
}

impl Default for Sink {
    fn default() -> Self {
        Sink {
            nodes: RefCell::new(vec![Node {
                parent: None,
                children: Vec::new(),
                data: Data::Document,
            }]),
            templates: RefCell::new(Vec::new()),
            line: Cell::new(1),
        }
    }
}

/// A node reference. An element handle carries its qualified name, because
/// the tree builder borrows the name from the handle.
#[derive(Clone)]
struct Handle {
    id: NodeId,
    name: Option<Rc<QualName>>,
}

impl Sink {
    fn add(&self, data: Data, name: Option<Rc<QualName>>) -> Handle {
        let mut nodes = self.nodes.borrow_mut();
        nodes.push(Node {
            parent: None,
            children: Vec::new(),
            data,
        });
        Handle {
            id: nodes.len() - 1,
            name,
        }
    }

    fn detach(&self, id: NodeId) {
        let mut nodes = self.nodes.borrow_mut();
        if let Some(parent) = nodes[id].parent.take() {
            nodes[parent].children.retain(|child| *child != id);
        }
    }

    /// Inserts a node or text into `parent` at `index`, merging text with a
    /// text node already on its left.
    fn insert(&self, parent: NodeId, index: usize, child: NodeOrText<Handle>) {
        match child {
            NodeOrText::AppendNode(handle) => {
                self.detach(handle.id);
                let mut nodes = self.nodes.borrow_mut();
                nodes[handle.id].parent = Some(parent);
                let index = index.min(nodes[parent].children.len());
                nodes[parent].children.insert(index, handle.id);
            }
            NodeOrText::AppendText(text) => {
                let mut nodes = self.nodes.borrow_mut();
                if index > 0
                    && let Some(&previous) = nodes[parent].children.get(index - 1)
                    && let Data::Text { text: existing, .. } = &mut nodes[previous].data
                {
                    existing.push_str(&text);
                    return;
                }
                nodes.push(Node {
                    parent: Some(parent),
                    children: Vec::new(),
                    data: Data::Text {
                        text: text.to_string(),
                        line: self.line.get(),
                    },
                });
                let id = nodes.len() - 1;
                let index = index.min(nodes[parent].children.len());
                nodes[parent].children.insert(index, id);
            }
        }
    }

    fn position(&self, id: NodeId) -> Option<(NodeId, usize)> {
        let nodes = self.nodes.borrow();
        let parent = nodes[id].parent?;
        let index = nodes[parent]
            .children
            .iter()
            .position(|child| *child == id)?;
        Some((parent, index))
    }
}

fn namespace_of(name: &QualName) -> Namespace {
    match &*name.ns {
        "http://www.w3.org/2000/svg" => Namespace::Svg,
        "http://www.w3.org/1998/Math/MathML" => Namespace::MathMl,
        _ => Namespace::Html,
    }
}

impl TreeSink for Sink {
    type Handle = Handle;
    type Output = Dom;
    type ElemName<'a> = ExpandedName<'a>;

    fn finish(self) -> Dom {
        let mut dom = Dom {
            nodes: self.nodes.into_inner(),
            ids: HashMap::new(),
        };
        for node in dom.elements() {
            if let Some(id) = dom.element(node).and_then(|element| element.attr("id")) {
                let id = id.to_owned();
                dom.ids.entry(id).or_insert(node);
            }
        }
        dom
    }

    fn parse_error(&self, _message: Cow<'static, str>) {}

    fn get_document(&self) -> Handle {
        Handle { id: 0, name: None }
    }

    fn elem_name<'a>(&'a self, target: &'a Handle) -> ExpandedName<'a> {
        target
            .name
            .as_ref()
            .expect("the tree builder asks for the name of elements only")
            .expanded()
    }

    fn create_element(&self, name: QualName, attrs: Vec<Attribute>, flags: ElementFlags) -> Handle {
        let mut attributes: Vec<(String, String)> = Vec::new();
        for attr in &attrs {
            let key = attr.name.local.to_string();
            if !attributes.iter().any(|(existing, _)| *existing == key) {
                attributes.push((key, attr.value.to_string()));
            }
        }
        let element = Element {
            name: name.local.to_string(),
            namespace: namespace_of(&name),
            attributes,
            line: self.line.get(),
        };
        let handle = self.add(Data::Element(element), Some(Rc::new(name)));
        if flags.template {
            let contents = self.add(Data::Document, None);
            self.templates.borrow_mut().push((handle.id, contents.id));
        }
        handle
    }

    fn create_comment(&self, _text: StrTendril) -> Handle {
        self.add(Data::Other, None)
    }

    fn create_pi(&self, _target: StrTendril, _data: StrTendril) -> Handle {
        self.add(Data::Other, None)
    }

    fn append(&self, parent: &Handle, child: NodeOrText<Handle>) {
        let end = self.nodes.borrow()[parent.id].children.len();
        self.insert(parent.id, end, child);
    }

    fn append_based_on_parent_node(
        &self,
        element: &Handle,
        prev_element: &Handle,
        child: NodeOrText<Handle>,
    ) {
        if self.position(element.id).is_some() {
            self.append_before_sibling(element, child);
        } else {
            self.append(prev_element, child);
        }
    }

    fn append_doctype_to_document(&self, _: StrTendril, _: StrTendril, _: StrTendril) {}

    fn get_template_contents(&self, target: &Handle) -> Handle {
        let contents = self
            .templates
            .borrow()
            .iter()
            .find(|(template, _)| *template == target.id)
            .map(|(_, contents)| *contents)
            .expect("the tree builder asks for the contents of templates only");
        Handle {
            id: contents,
            name: None,
        }
    }

    fn same_node(&self, x: &Handle, y: &Handle) -> bool {
        x.id == y.id
    }

    fn set_quirks_mode(&self, _mode: QuirksMode) {}

    fn append_before_sibling(&self, sibling: &Handle, new_node: NodeOrText<Handle>) {
        if let NodeOrText::AppendNode(handle) = &new_node {
            self.detach(handle.id);
        }
        if let Some((parent, index)) = self.position(sibling.id) {
            self.insert(parent, index, new_node);
        }
    }

    fn add_attrs_if_missing(&self, target: &Handle, attrs: Vec<Attribute>) {
        let mut nodes = self.nodes.borrow_mut();
        if let Data::Element(element) = &mut nodes[target.id].data {
            for attr in attrs {
                let key = attr.name.local.to_string();
                if !element
                    .attributes
                    .iter()
                    .any(|(existing, _)| *existing == key)
                {
                    element.attributes.push((key, attr.value.to_string()));
                }
            }
        }
    }

    fn remove_from_parent(&self, target: &Handle) {
        self.detach(target.id);
    }

    fn reparent_children(&self, node: &Handle, new_parent: &Handle) {
        let moved = std::mem::take(&mut self.nodes.borrow_mut()[node.id].children);
        let mut nodes = self.nodes.borrow_mut();
        for child in &moved {
            nodes[*child].parent = Some(new_parent.id);
        }
        nodes[new_parent.id].children.extend(moved);
    }

    fn set_current_line(&self, line: u64) {
        self.line.set(u32::try_from(line).unwrap_or(u32::MAX));
    }
}

#[cfg(test)]
mod tests {
    use super::*;

    fn names(dom: &Dom) -> Vec<String> {
        dom.elements()
            .into_iter()
            .map(|id| dom.element(id).unwrap().name.clone())
            .collect()
    }

    #[test]
    fn a_fragment_gains_the_implied_document_elements() {
        let dom = Dom::parse("<p>hello");
        assert_eq!(names(&dom), ["html", "head", "body", "p"]);
    }

    #[test]
    fn elements_carry_the_line_their_start_tag_ends_on() {
        let dom = Dom::parse("<!doctype html>\n<html lang=en>\n<body>\n\n<p id=a>x</p>\n");
        let line = |name: &str| {
            dom.elements()
                .into_iter()
                .filter_map(|id| dom.element(id))
                .find(|element| element.name == name)
                .unwrap()
                .line
        };
        assert_eq!(line("html"), 2);
        assert_eq!(line("body"), 3);
        assert_eq!(line("p"), 5);
    }

    #[test]
    fn a_misnested_anchor_is_repaired_as_a_browser_repairs_it() {
        let dom = Dom::parse("<body><a href=x>one<a href=y>two</a></a>");
        let anchors: Vec<_> = dom
            .elements()
            .into_iter()
            .filter(|id| dom.element(*id).unwrap().name == "a")
            .collect();
        assert_eq!(anchors.len(), 2);
        assert!(
            dom.ancestors(anchors[1]).all(|id| anchors[0] != id),
            "the second anchor is a sibling, not a descendant"
        );
    }

    #[test]
    fn character_references_decode_and_the_first_repeated_attribute_wins() {
        let dom = Dom::parse("<body><p title=a title=b>fish &amp; chips</p>");
        let p = dom.elements().into_iter().last().unwrap();
        assert_eq!(dom.element(p).unwrap().attr("title"), Some("a"));
        let text = dom.children(p)[0];
        assert_eq!(dom.text(text).unwrap().0, "fish & chips");
    }

    #[test]
    fn template_content_stays_off_the_tree() {
        let dom = Dom::parse("<body><template><button>x</button></template>");
        assert!(!names(&dom).contains(&"button".to_owned()));
    }

    #[test]
    fn svg_elements_carry_their_namespace() {
        let dom = Dom::parse("<body><svg><title>t</title></svg>");
        let title = dom
            .elements()
            .into_iter()
            .find(|id| dom.element(*id).unwrap().name == "title")
            .unwrap();
        assert_eq!(dom.element(title).unwrap().namespace, Namespace::Svg);
    }

    #[test]
    fn a_table_row_outside_a_table_section_is_wrapped() {
        let dom = Dom::parse("<table><tr><td>x</table>");
        assert!(names(&dom).contains(&"tbody".to_owned()));
    }
}
