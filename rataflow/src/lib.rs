pub mod flow_edge;
pub mod layout;
pub mod router;

pub use flow_edge::{
    DEFAULT_DURATION_MS, DEFAULT_FLOW_RATE, DotMode, FlowEdge, MIN_DOT_CELLS, Route, Timing,
    dot_index,
};

use std::collections::{BTreeMap, HashMap, HashSet};

use anyhow::{Context, Result, bail};
use rataflow::{
    Controls, Edge, FitViewOptions, Flow, HandlePosition, HandleStyle, MiniMap, Node, Position,
    TextContent, Theme,
};
use ratatui::Frame;
use ratatui::Terminal;
use ratatui::backend::TestBackend;
use ratatui::layout::{Alignment, Constraint, Layout, Rect};
use ratatui::style::{Color, Style};
use ratatui::widgets::Paragraph;
use serde::Deserialize;

pub const ANIMATION_STEP_MS: u64 = 100;

pub const MAX_MINLEN: usize = 8;

pub type Graph = Flow<TextContent, FlowEdge>;

#[derive(Debug, Clone, Copy, PartialEq, Eq)]
pub enum Direction {
    TopToBottom,
    LeftToRight,
}

#[derive(Debug, Clone, Copy, PartialEq, Eq)]
pub enum ThemeKind {
    Gruvbox,
    Dark,
    Light,
}

#[derive(Debug, Clone, Deserialize)]
#[serde(deny_unknown_fields)]
pub struct SpecNode {
    pub id: String,
    pub label: Option<String>,
    #[serde(default)]
    pub group: Option<String>,
    #[serde(default)]
    pub focus: bool,
}

#[derive(Debug, Clone, Deserialize)]
#[serde(deny_unknown_fields)]
pub struct SpecEdge {
    pub from: String,
    pub to: String,
    pub label: Option<String>,
    #[serde(default)]
    flow: Option<RawFlow>,
    #[serde(default)]
    timing: Option<String>,
    #[serde(default)]
    duration_ms: Option<serde_json::Value>,
    #[serde(default)]
    dots: Option<u8>,
    #[serde(default)]
    style: Option<String>,
    #[serde(default)]
    minlen: Option<usize>,
    #[serde(default)]
    label_slot: bool,
}

impl SpecEdge {
    pub fn flow_rate(&self) -> Option<f64> {
        match self.flow {
            None | Some(RawFlow::Flag(false)) => None,
            Some(RawFlow::Flag(true)) => Some(DEFAULT_FLOW_RATE),
            Some(RawFlow::Speed(rate)) => Some(rate),
        }
    }

    pub fn timing_mode(&self) -> TimingMode {
        match self.timing.as_deref() {
            Some("same-arrival") => TimingMode::SameArrival,
            _ => TimingMode::Constant,
        }
    }

    pub fn timing(&self) -> Timing {
        match self.flow {
            None | Some(RawFlow::Flag(false)) => Timing::Static,
            Some(RawFlow::Speed(rate)) => Timing::Constant(rate),
            Some(RawFlow::Flag(true)) => match self.timing_mode() {
                TimingMode::Constant => Timing::Constant(DEFAULT_FLOW_RATE),
                TimingMode::SameArrival => Timing::SameArrival {
                    duration_ms: self.duration_ms(),
                },
            },
        }
    }

    pub fn duration_ms(&self) -> u64 {
        self.duration_ms
            .as_ref()
            .and_then(serde_json::Value::as_u64)
            .unwrap_or(DEFAULT_DURATION_MS)
    }

    pub fn minlen(&self) -> usize {
        self.minlen.unwrap_or(1)
    }

    pub fn wants_label_slot(&self) -> bool {
        self.label_slot && self.label.is_some()
    }

    pub fn dots_mode(&self) -> DotMode {
        match self.dots {
            Some(0) => DotMode::None,
            Some(1) => DotMode::Single,
            _ => DotMode::Periodic,
        }
    }

    pub fn dashed(&self) -> bool {
        self.style.as_deref() == Some("dashed")
    }
}

#[derive(Debug, Clone, Copy, PartialEq, Eq, Default)]
pub enum TimingMode {
    #[default]
    Constant,
    SameArrival,
}

#[derive(Debug, Clone, Deserialize)]
#[serde(deny_unknown_fields)]
pub struct SpecTrunk {
    pub id: String,
    #[serde(default)]
    pub label: Option<String>,
    pub from: String,
    pub to: String,
    pub branches: Vec<String>,
}

#[derive(Debug, Clone, Copy, Deserialize)]
#[serde(untagged)]
enum RawFlow {
    Flag(bool),
    Speed(f64),
}

#[derive(Debug, Clone)]
pub struct Spec {
    pub direction: Direction,
    pub theme: ThemeKind,
    pub nodes: Vec<SpecNode>,
    pub layers: Vec<Vec<String>>,
    pub edges: Vec<SpecEdge>,
    pub trunks: Vec<SpecTrunk>,
    pub diagrams: Vec<SpecDiagram>,
}

#[derive(Debug, Clone, Deserialize)]
#[serde(deny_unknown_fields)]
pub struct RawContainer {
    pub label: String,
    pub members: Vec<String>,
}

#[derive(Debug, Clone)]
pub struct SpecContainer {
    pub label: String,
    pub members: Vec<String>,
}

#[derive(Debug, Clone)]
pub struct SpecDiagram {
    pub id: String,
    pub title: String,
    pub description: Option<String>,
    pub graph: Box<Spec>,
    pub enclosed: bool,
    pub enclosure: Vec<String>,
    pub enclosures: Vec<Vec<String>>,
    pub containers: Vec<SpecContainer>,
}

#[derive(Debug, Deserialize)]
#[serde(deny_unknown_fields)]
struct RawSpec {
    direction: Option<String>,
    theme: Option<String>,
    #[serde(default)]
    nodes: Vec<SpecNode>,
    #[serde(default)]
    layers: Option<Vec<Vec<String>>>,
    edges: Option<Vec<SpecEdge>>,
    #[serde(default)]
    trunks: Vec<SpecTrunk>,
    #[serde(default)]
    diagrams: Option<Vec<RawDiagram>>,
}

#[derive(Debug, Deserialize)]
#[serde(deny_unknown_fields)]
struct RawDiagram {
    id: String,
    title: String,
    #[serde(default)]
    description: Option<String>,
    direction: Option<String>,
    #[serde(default)]
    nodes: Vec<SpecNode>,
    #[serde(default)]
    layers: Option<Vec<Vec<String>>>,
    edges: Option<Vec<SpecEdge>>,
    #[serde(default)]
    trunks: Vec<SpecTrunk>,
    #[serde(default)]
    enclosed: bool,
    #[serde(default)]
    enclosure: Option<Vec<String>>,
    #[serde(default)]
    enclosures: Vec<Vec<String>>,
    #[serde(default)]
    containers: Vec<RawContainer>,
}

struct RawGraph {
    direction: Option<String>,
    theme: Option<String>,
    nodes: Vec<SpecNode>,
    layers: Option<Vec<Vec<String>>>,
    edges: Option<Vec<SpecEdge>>,
    trunks: Vec<SpecTrunk>,
}

fn parse_direction(value: Option<&str>, scope: &str) -> Result<Direction> {
    match value {
        None | Some("tb") => Ok(Direction::TopToBottom),
        Some("lr") => Ok(Direction::LeftToRight),
        Some(other) => bail!("{scope}unknown direction \"{other}\" (expected \"tb\" or \"lr\")"),
    }
}

fn direction_name(direction: Direction) -> &'static str {
    match direction {
        Direction::TopToBottom => "tb",
        Direction::LeftToRight => "lr",
    }
}

fn theme_name(theme: ThemeKind) -> &'static str {
    match theme {
        ThemeKind::Gruvbox => "gruvbox",
        ThemeKind::Dark => "dark",
        ThemeKind::Light => "light",
    }
}

fn parse_theme(value: Option<&str>, scope: &str) -> Result<ThemeKind> {
    match value {
        None | Some("gruvbox") => Ok(ThemeKind::Gruvbox),
        Some("dark") => Ok(ThemeKind::Dark),
        Some("light") => Ok(ThemeKind::Light),
        Some(other) => {
            bail!("{scope}unknown theme \"{other}\" (expected \"gruvbox\", \"dark\", or \"light\")")
        }
    }
}

fn validate_graph(diagram: Option<&str>, raw: RawGraph) -> Result<Spec> {
    let scope = match diagram {
        None => String::new(),
        Some(id) => format!("diagram \"{id}\": "),
    };
    let edge_label = |index: usize| match diagram {
        None => format!("edge {index}"),
        Some(id) => format!("diagram \"{id}\" edge {index}"),
    };
    let node_label = |node: &str| match diagram {
        None => format!("node \"{node}\""),
        Some(id) => format!("diagram \"{id}\" node \"{node}\""),
    };
    let trunk_label = |id: &str| match diagram {
        None => format!("trunk \"{id}\""),
        Some(diagram) => format!("diagram \"{diagram}\" trunk \"{id}\""),
    };

    let Some(edges) = raw.edges else {
        bail!("{scope}needs at least one edge, e.g. {{\"from\": \"a\", \"to\": \"b\"}}");
    };
    if edges.is_empty() {
        bail!("{scope}needs at least one edge, e.g. {{\"from\": \"a\", \"to\": \"b\"}}");
    }
    for (index, edge) in edges.iter().enumerate() {
        let label = edge_label(index);
        if edge.from.trim().is_empty() || edge.to.trim().is_empty() {
            bail!("{label} has an empty \"from\" or \"to\" id");
        }
        if let Some(rate) = edge.flow_rate()
            && (!rate.is_finite() || rate <= 0.0)
        {
            bail!(
                "{label} has a non-positive \"flow\" rate {rate} \
                 (use true or a positive number)"
            );
        }
        if let Some(mode) = edge.timing.as_deref()
            && mode != "constant"
            && mode != "same-arrival"
        {
            bail!(
                "{label} has unknown \"timing\" \"{mode}\" \
                 (expected \"constant\" or \"same-arrival\")"
            );
        }
        if edge.timing_mode() == TimingMode::SameArrival {
            match edge.flow {
                Some(RawFlow::Flag(true)) => {}
                Some(RawFlow::Speed(rate)) => bail!(
                    "{label} sets \"timing\": \"same-arrival\" and a numeric \
                     \"flow\" rate ({rate}); same-arrival needs \"flow\": true because it \
                     sets the pace itself"
                ),
                _ => bail!(
                    "{label} sets \"timing\": \"same-arrival\" without \"flow\": true; \
                     add \"flow\": true or drop the timing"
                ),
            }
        }
        if let Some(raw) = edge.duration_ms.as_ref() {
            let ms = match raw.as_u64() {
                Some(0) => bail!(
                    "{label} has \"duration_ms\": 0; it must be a positive whole \
                     number of milliseconds (the default is {DEFAULT_DURATION_MS})"
                ),
                Some(ms) => ms,
                None => bail!(
                    "{label} has \"duration_ms\": {raw}; it must be a positive whole \
                     number of milliseconds (the default is {DEFAULT_DURATION_MS})"
                ),
            };
            if !matches!(edge.flow, Some(RawFlow::Flag(true))) {
                bail!(
                    "{label} sets \"duration_ms\": {ms} without \"flow\": true; \
                     a shared duration needs \"flow\": true and \
                     \"timing\": \"same-arrival\""
                );
            }
            if edge.timing_mode() != TimingMode::SameArrival {
                bail!(
                    "{label} sets \"duration_ms\": {ms} with \"timing\": \"constant\"; \
                     a shared duration is only valid with \"timing\": \"same-arrival\" and \
                     \"flow\": true"
                );
            }
        }
        if let Some(dots) = edge.dots
            && dots > 1
        {
            bail!(
                "{label} has \"dots\": {dots}; only 0 (no dot) and 1 (one dot on the \
                 route) are supported"
            );
        }
        if let Some(minlen) = edge.minlen
            && !(1..=MAX_MINLEN).contains(&minlen)
        {
            bail!(
                "{label} has \"minlen\": {minlen}; it must be between 1 (consecutive \
                 ranks) and {MAX_MINLEN} (that many rank gaps)"
            );
        }
        if edge.label_slot && edge.label.is_none() {
            bail!(
                "{label} sets \"label_slot\": true without a \"label\"; \
                 the slot exists to place that label"
            );
        }
        if let Some(style) = edge.style.as_deref()
            && style != "solid"
            && style != "dashed"
        {
            bail!("{label} has unknown \"style\" \"{style}\" (expected \"solid\" or \"dashed\")");
        }
    }

    let mut seen: HashSet<&str> = HashSet::new();
    for node in &raw.nodes {
        if node.id.trim().is_empty() {
            bail!("{scope}a node has an empty \"id\"");
        }
        if !seen.insert(node.id.as_str()) {
            bail!("{scope}duplicate node id \"{}\"", node.id);
        }
        if node
            .group
            .as_deref()
            .is_some_and(|group| group.trim().is_empty())
        {
            bail!("{} has an empty \"group\"", node_label(&node.id));
        }
    }

    let declared: HashSet<&str> = raw.nodes.iter().map(|n| n.id.as_str()).collect();
    let mut known: HashSet<&str> = declared.clone();
    for edge in &edges {
        known.insert(edge.from.as_str());
        known.insert(edge.to.as_str());
    }
    let mut trunk_ids: HashSet<&str> = HashSet::new();
    for (index, trunk) in raw.trunks.iter().enumerate() {
        let label = trunk_label(&trunk.id);
        if trunk.id.trim().is_empty() {
            bail!("{scope}trunk {index} has an empty \"id\"");
        }
        if !trunk_ids.insert(trunk.id.as_str()) {
            bail!("{scope}duplicate trunk id \"{}\"", trunk.id);
        }
        if trunk.from == trunk.to {
            bail!(
                "{label} routes \"{}\" to itself; a corridor needs two different nodes",
                trunk.from
            );
        }
        for id in [&trunk.from, &trunk.to] {
            if !declared.contains(id.as_str()) {
                bail!("{label} names \"{id}\", which is not a declared node in this spec");
            }
        }
        if trunk.branches.is_empty() {
            bail!("{label} needs at least one branch (branches: [\"id\", ...])");
        }
        let mut branches: HashSet<&str> = HashSet::new();
        for branch in &trunk.branches {
            if !declared.contains(branch.as_str()) {
                bail!(
                    "{label} has branch \"{branch}\", which is not a declared node in \
                     this spec"
                );
            }
            if branch == &trunk.from || branch == &trunk.to {
                bail!(
                    "{label} has branch \"{branch}\", which is already the trunk's \
                     from or to node"
                );
            }
            if !branches.insert(branch.as_str()) {
                bail!("{label} lists branch \"{branch}\" twice");
            }
        }
    }

    let layers = raw.layers.unwrap_or_default();
    if !layers.is_empty() {
        let mut placed: HashSet<&str> = HashSet::new();
        for (layer_index, layer) in layers.iter().enumerate() {
            for id in layer {
                if id.is_empty() {
                    continue;
                }
                if !known.contains(id.as_str()) {
                    bail!(
                        "{scope}layer {layer_index} places \"{id}\", which is not a node in \
                         this spec"
                    );
                }
                if !placed.insert(id.as_str()) {
                    bail!("{} appears in more than one layer slot", node_label(id));
                }
            }
        }
    }

    let direction = parse_direction(raw.direction.as_deref(), &scope)?;
    let theme = parse_theme(raw.theme.as_deref(), &scope)?;

    Ok(Spec {
        direction,
        theme,
        nodes: raw.nodes,
        layers,
        edges,
        trunks: raw.trunks,
        diagrams: Vec::new(),
    })
}

impl Spec {
    pub fn from_json(text: &str) -> Result<Spec> {
        let raw: RawSpec = serde_json::from_str(text).with_context(|| {
            "parsing the spec (fields: direction, theme, nodes, layers, edges, trunks, diagrams)"
        })?;
        let RawSpec {
            direction,
            theme,
            nodes,
            layers,
            edges,
            trunks,
            diagrams,
        } = raw;

        let Some(diagrams) = diagrams else {
            let graph = RawGraph {
                direction,
                theme,
                nodes,
                layers,
                edges,
                trunks,
            };
            return validate_graph(None, graph);
        };

        if edges.is_some() {
            bail!(
                "a spec declares either \"edges\" (one graph) or \"diagrams\" (a canvas of \
                 named diagrams), not both"
            );
        }
        if !nodes.is_empty() || layers.is_some() || !trunks.is_empty() {
            bail!(
                "a \"diagrams\" spec keeps \"nodes\", \"layers\", and \"trunks\" inside each \
                 diagram; move them there"
            );
        }
        if diagrams.is_empty() {
            bail!(
                "\"diagrams\" needs at least one diagram, e.g. \
                 {{\"id\": \"v1\", \"title\": \"...\", \"edges\": [...]}}"
            );
        }
        let theme = parse_theme(theme.as_deref(), "")?;
        let direction = parse_direction(direction.as_deref(), "")?;
        let inherited_direction = direction_name(direction).to_string();

        let mut seen: HashSet<String> = HashSet::new();
        let mut resolved: Vec<SpecDiagram> = Vec::with_capacity(diagrams.len());
        for (index, raw) in diagrams.into_iter().enumerate() {
            let id = raw.id.trim().to_string();
            if id.is_empty() {
                bail!("diagram {index} has an empty \"id\"");
            }
            if !seen.insert(id.clone()) {
                bail!("duplicate diagram id \"{id}\"");
            }
            let title = raw.title.trim().to_string();
            if title.is_empty() {
                bail!("diagram \"{id}\" has an empty \"title\"; a section needs a heading");
            }
            let description = match raw.description {
                None => None,
                Some(text) => {
                    let text = text.trim().to_string();
                    if text.is_empty() {
                        bail!(
                            "diagram \"{id}\" has an empty \"description\"; drop the field or \
                             write the one line that says what this diagram shows"
                        );
                    }
                    if text.contains('\n') {
                        bail!(
                            "diagram \"{id}\" has a line break inside \"description\"; write one \
                             paragraph and it wraps to at most three rows of 96 columns"
                        );
                    }
                    Some(text)
                }
            };
            let direction = raw.direction.unwrap_or_else(|| inherited_direction.clone());
            let graph = RawGraph {
                direction: Some(direction),
                theme: Some(theme_name(theme).to_string()),
                nodes: raw.nodes,
                layers: raw.layers,
                edges: raw.edges,
                trunks: raw.trunks,
            };
            let graph = validate_graph(Some(id.as_str()), graph)?;
            resolved.push(SpecDiagram {
                id,
                title,
                description,
                graph: Box::new(graph),
                enclosed: raw.enclosed,
                enclosure: raw.enclosure.unwrap_or_default(),
                enclosures: raw.enclosures,
                containers: raw
                    .containers
                    .into_iter()
                    .map(|c| SpecContainer { label: c.label, members: c.members })
                    .collect(),
            });
        }

        Ok(Spec {
            direction,
            theme,
            nodes: Vec::new(),
            layers: Vec::new(),
            edges: Vec::new(),
            trunks: Vec::new(),
            diagrams: resolved,
        })
    }

    pub fn theme(&self) -> Theme {
        match self.theme {
            ThemeKind::Gruvbox => gruvbox_theme(),
            ThemeKind::Dark => Theme::Dark,
            ThemeKind::Light => Theme::Light,
        }
    }

    pub fn theme_label(&self) -> &'static str {
        match self.theme {
            ThemeKind::Gruvbox => "gruvbox",
            ThemeKind::Dark => "dark",
            ThemeKind::Light => "light",
        }
    }

    pub fn is_canvas(&self) -> bool {
        !self.diagrams.is_empty()
    }

    pub fn graph_count(&self) -> usize {
        if self.is_canvas() {
            self.diagrams.len()
        } else {
            1
        }
    }

    pub fn graphs(&self) -> Vec<&Spec> {
        if self.is_canvas() {
            self.diagrams.iter().map(|d| d.graph.as_ref()).collect()
        } else {
            vec![self]
        }
    }

    pub fn all_edges(&self) -> Vec<&SpecEdge> {
        if self.is_canvas() {
            self.diagrams
                .iter()
                .flat_map(|d| d.graph.edges.iter())
                .collect()
        } else {
            self.edges.iter().collect()
        }
    }

    pub fn edge_count(&self) -> usize {
        self.all_edges().len()
    }

    pub fn flow_count(&self) -> usize {
        self.all_edges()
            .iter()
            .filter(|edge| !matches!(edge.timing(), Timing::Static))
            .count()
    }

    pub fn same_arrival_count(&self) -> usize {
        self.all_edges()
            .iter()
            .filter(|edge| edge.timing().is_same_arrival())
            .count()
    }

    pub fn groups(&self) -> Vec<(String, usize)> {
        let mut out: Vec<(String, usize)> = Vec::new();
        for graph in self.graphs() {
            for node in &graph.nodes {
                let Some(group) = node.group.as_deref() else {
                    continue;
                };
                match out.iter_mut().find(|(name, _)| name == group) {
                    Some((_, count)) => *count += 1,
                    None => out.push((group.to_string(), 1)),
                }
            }
        }
        out
    }
}

pub fn gruvbox_theme() -> Theme {
    let mut palette = Theme::Dark.palette();
    palette.canvas_bg = Color::Rgb(40, 40, 40);
    palette.surface = Color::Rgb(40, 40, 40);
    palette.muted = Color::Rgb(168, 153, 104);
    palette.subtle = Color::Rgb(102, 92, 84);
    palette.accent = Color::Rgb(216, 166, 87);
    palette.text = Color::Rgb(235, 219, 178);
    palette.success = Color::Rgb(169, 182, 101);
    palette.error = Color::Rgb(234, 105, 92);
    Theme::Custom(palette)
}

const FAMILIES: [[Color; 4]; 6] = [
    [
        Color::Rgb(216, 166, 87),
        Color::Rgb(228, 184, 111),
        Color::Rgb(200, 147, 68),
        Color::Rgb(239, 202, 138),
    ],
    [
        Color::Rgb(125, 174, 163),
        Color::Rgb(147, 194, 183),
        Color::Rgb(99, 151, 141),
        Color::Rgb(168, 211, 200),
    ],
    [
        Color::Rgb(211, 134, 155),
        Color::Rgb(226, 156, 175),
        Color::Rgb(187, 108, 131),
        Color::Rgb(238, 180, 196),
    ],
    [
        Color::Rgb(169, 182, 101),
        Color::Rgb(189, 201, 124),
        Color::Rgb(143, 157, 79),
        Color::Rgb(208, 217, 150),
    ],
    [
        Color::Rgb(125, 160, 184),
        Color::Rgb(151, 184, 206),
        Color::Rgb(98, 132, 156),
        Color::Rgb(176, 205, 224),
    ],
    [
        Color::Rgb(231, 138, 78),
        Color::Rgb(241, 164, 108),
        Color::Rgb(210, 116, 56),
        Color::Rgb(248, 188, 140),
    ],
];

pub fn layer_color(band: usize, slot: usize) -> Color {
    let family = FAMILIES[band % FAMILIES.len()];
    let mut color = family[slot % family.len()];
    for _ in 0..(band / FAMILIES.len()) {
        color = darken(color, 0.18);
    }
    color
}

fn darken(color: Color, amount: f64) -> Color {
    let Color::Rgb(r, g, b) = color else {
        return color;
    };
    let f = |v: u8| (v as f64 * (1.0 - amount)).round() as u8;
    Color::Rgb(f(r), f(g), f(b))
}

pub fn node_border() -> Color {
    Color::Rgb(146, 131, 116)
}

pub const GROUP_FAMILIES: usize = 8;

const GROUP_HUE_START: f64 = 30.0;
const GROUP_SATURATION: f64 = 0.48;
const GROUP_LIGHTNESS: f64 = 0.63;

const GROUP_SHADES: [f64; 4] = [0.0, 0.10, -0.10, 0.19];

pub fn group_family_hue(family: usize) -> f64 {
    let step = 360.0 / GROUP_FAMILIES as f64;
    (GROUP_HUE_START + step * (family % GROUP_FAMILIES) as f64).rem_euclid(360.0)
}

fn hue_gap(a: f64, b: f64) -> f64 {
    let difference = (a - b).abs() % 360.0;
    difference.min(360.0 - difference)
}

fn hsl_to_rgb(hue: f64, saturation: f64, lightness: f64) -> Color {
    let sector = hue.rem_euclid(360.0) / 60.0;
    let chroma = (1.0 - (2.0 * lightness - 1.0).abs()) * saturation;
    let second = chroma * (1.0 - (sector % 2.0 - 1.0).abs());
    let (red, green, blue) = match sector as u8 {
        0 => (chroma, second, 0.0),
        1 => (second, chroma, 0.0),
        2 => (0.0, chroma, second),
        3 => (0.0, second, chroma),
        4 => (second, 0.0, chroma),
        _ => (chroma, 0.0, second),
    };
    let floor = lightness - chroma / 2.0;
    let channel = |value: f64| ((value + floor) * 255.0).round().clamp(0.0, 255.0) as u8;
    Color::Rgb(channel(red), channel(green), channel(blue))
}

pub fn group_family_color(family: usize, member: usize) -> Color {
    let wrap = member / GROUP_SHADES.len();
    let offset = GROUP_SHADES[member % GROUP_SHADES.len()];
    let lightness = (GROUP_LIGHTNESS + offset - 0.07 * wrap as f64).clamp(0.30, 0.90);
    hsl_to_rgb(group_family_hue(family), GROUP_SATURATION, lightness)
}

pub fn group_families<I, S>(groups: I) -> BTreeMap<String, usize>
where
    I: IntoIterator<Item = S>,
    S: AsRef<str>,
{
    let mut names: Vec<String> = groups
        .into_iter()
        .map(|name| name.as_ref().to_string())
        .collect();
    names.sort_unstable();
    names.dedup();
    let mut taken: Vec<usize> = Vec::new();
    let mut resolved: BTreeMap<String, usize> = BTreeMap::new();
    for name in names {
        let family = assign_family(group_family(&name), &taken);
        taken.push(family);
        resolved.insert(name, family);
    }
    resolved
}

fn assign_family(preferred: usize, taken: &[usize]) -> usize {
    if !taken.contains(&preferred) {
        return preferred;
    }
    let mut best: Option<(usize, f64)> = None;
    for family in 0..GROUP_FAMILIES {
        if taken.contains(&family) {
            continue;
        }
        let spread = taken
            .iter()
            .map(|taken| hue_gap(group_family_hue(family), group_family_hue(*taken)))
            .fold(360.0, f64::min);
        let better = match best {
            None => true,
            Some((current, current_spread)) => {
                let closer = |candidate: usize| {
                    hue_gap(group_family_hue(candidate), group_family_hue(preferred))
                };
                match spread.total_cmp(&current_spread) {
                    std::cmp::Ordering::Greater => true,
                    std::cmp::Ordering::Less => false,
                    std::cmp::Ordering::Equal => match closer(family).total_cmp(&closer(current)) {
                        std::cmp::Ordering::Less => true,
                        std::cmp::Ordering::Greater => false,
                        std::cmp::Ordering::Equal => family < current,
                    },
                }
            }
        };
        if better {
            best = Some((family, spread));
        }
    }
    best.map_or(preferred, |(family, _)| family)
}

pub fn group_family(group: &str) -> usize {
    let mut hash: u64 = 0xcbf2_9ce4_8422_2325;
    for byte in group.bytes() {
        hash ^= u64::from(byte);
        hash = hash.wrapping_mul(0x0000_0100_0000_01b3);
    }
    let mut mixed = hash;
    mixed ^= mixed >> 30;
    mixed = mixed.wrapping_mul(0xbf58_476d_1ce4_e5b9);
    mixed ^= mixed >> 27;
    mixed = mixed.wrapping_mul(0x94d0_49bb_1331_11eb);
    mixed ^= mixed >> 31;
    (mixed % GROUP_FAMILIES as u64) as usize
}

pub fn group_color(group: &str, member: usize) -> Color {
    group_family_color(group_family(group), member)
}

#[derive(Debug, Clone, Default)]
pub struct GroupPalette {
    pub families: BTreeMap<String, usize>,
    base: BTreeMap<String, usize>,
}

impl GroupPalette {
    pub fn for_spec(spec: &Spec) -> Self {
        let families = group_families(
            spec.graphs()
                .iter()
                .flat_map(|graph| graph.nodes.iter().filter_map(|node| node.group.as_deref())),
        );
        Self {
            families,
            base: BTreeMap::new(),
        }
    }

    pub fn family(&self, group: &str) -> usize {
        self.families
            .get(group)
            .copied()
            .unwrap_or_else(|| group_family(group))
    }

    pub fn member_base(&self, group: &str) -> usize {
        self.base.get(group).copied().unwrap_or(0)
    }

    pub fn extend(&mut self, graph: &Spec) {
        for node in &graph.nodes {
            if let Some(group) = node.group.as_deref() {
                *self.base.entry(group.to_string()).or_insert(0) += 1;
            }
        }
    }
}

#[derive(Debug, Clone, Copy, PartialEq, Eq)]
pub enum DotEnd {
    Source,
    Destination,
}

#[derive(Debug, Clone, Default, PartialEq)]
pub struct DotHuePlan {
    pub ends: Vec<DotEnd>,
    pub colors: Vec<Option<Color>>,
    pub conflicts: usize,
    pub source_conflicts: usize,
    pub destination_conflicts: usize,
}

fn count_conflicts(colors: &[Option<Color>]) -> usize {
    let mut counts: BTreeMap<String, usize> = BTreeMap::new();
    for color in colors.iter().flatten() {
        *counts.entry(format!("{color:?}")).or_insert(0) += 1;
    }
    counts
        .values()
        .map(|count| count * count.saturating_sub(1) / 2)
        .sum()
}

pub fn dot_hue_plan(ends: &[(Option<Color>, Option<Color>)]) -> DotHuePlan {
    let by_source: Vec<Option<Color>> = ends.iter().map(|(src, _)| *src).collect();
    let by_destination: Vec<Option<Color>> = ends.iter().map(|(_, dst)| *dst).collect();
    let source_conflicts = count_conflicts(&by_source);
    let destination_conflicts = count_conflicts(&by_destination);
    let mut colors = if source_conflicts <= destination_conflicts {
        by_source
    } else {
        by_destination
    };
    let base = if source_conflicts <= destination_conflicts {
        DotEnd::Source
    } else {
        DotEnd::Destination
    };
    let mut chosen: Vec<DotEnd> = vec![base; colors.len()];
    for index in 0..colors.len() {
        let counts: BTreeMap<String, usize> =
            colors
                .iter()
                .flatten()
                .fold(BTreeMap::new(), |mut acc, color| {
                    *acc.entry(format!("{color:?}")).or_insert(0) += 1;
                    acc
                });
        let mine = colors[index].as_ref().map(|color| format!("{color:?}"));
        let shared = mine
            .as_ref()
            .and_then(|key| counts.get(key))
            .copied()
            .unwrap_or(0)
            > 1;
        if !shared {
            continue;
        }
        let alternate = match chosen[index] {
            DotEnd::Source => ends[index].1,
            DotEnd::Destination => ends[index].0,
        };
        let Some(alternate) = alternate else {
            continue;
        };
        let free = counts.get(&format!("{alternate:?}")).copied().unwrap_or(0) == 0;
        if free {
            colors[index] = Some(alternate);
            chosen[index] = match chosen[index] {
                DotEnd::Source => DotEnd::Destination,
                DotEnd::Destination => DotEnd::Source,
            };
        }
    }
    DotHuePlan {
        ends: chosen,
        conflicts: count_conflicts(&colors),
        colors,
        source_conflicts,
        destination_conflicts,
    }
}

fn paint_nodes(
    flow: &mut Graph,
    spec: &Spec,
    palette: &GroupPalette,
) -> Result<BTreeMap<String, Color>> {
    let mut bands: BTreeMap<i32, Vec<(f64, f64, String)>> = BTreeMap::new();
    for node in flow.nodes() {
        let bounds = node.bounds();
        let (along, across) = match spec.direction {
            Direction::TopToBottom => (bounds.position.y, bounds.position.x),
            Direction::LeftToRight => (bounds.position.x, bounds.position.y),
        };
        bands
            .entry(along.round() as i32)
            .or_default()
            .push((across, along, node.id.clone()));
    }

    let mut colors: BTreeMap<String, Color> = BTreeMap::new();
    for (band, (_along, mut members)) in bands.into_iter().enumerate() {
        members.sort_by(|a, b| a.0.partial_cmp(&b.0).unwrap_or(std::cmp::Ordering::Equal));
        for (slot, (_, _, id)) in members.into_iter().enumerate() {
            colors.insert(id, layer_color(band, slot));
        }
    }

    let mut members: HashMap<&str, usize> = HashMap::new();
    let mut grouped: HashMap<&str, (&str, usize)> = HashMap::new();
    for node in &spec.nodes {
        let Some(group) = node.group.as_deref() else {
            continue;
        };
        let member = members
            .entry(group)
            .or_insert_with(|| palette.member_base(group));
        grouped.insert(node.id.as_str(), (group, *member));
        *member += 1;
    }
    for (id, (group, member)) in grouped {
        colors.insert(
            id.to_string(),
            group_family_color(palette.family(group), member),
        );
    }

    let mut nodes: Vec<Node<TextContent>> = flow.nodes().cloned().collect();
    for node in &mut nodes {
        if let Some(color) = colors.get(&node.id) {
            node.content = node
                .content
                .clone()
                .with_border_style(Style::default().fg(*color));
        }
    }
    flow.set_nodes(nodes)?;
    Ok(colors)
}

fn border_handle_style() -> HandleStyle {
    HandleStyle::directional('─', '│', '─', '│').with_char_style(Style::default())
}

pub fn build_flow(spec: &Spec) -> Result<Graph> {
    build_flow_with_report(spec).map(|(flow, _)| flow)
}

#[derive(Debug, Clone, Default)]
pub struct Report {
    pub nodes: usize,
    pub edges: usize,
    pub routes: usize,
    pub extent: (i32, i32),
    pub shared_run: usize,
    pub crossings: usize,
    pub touching_bends: usize,
    pub labels_skipped: usize,
    pub labels_placed: usize,
    pub labels_total: usize,
    pub labels_on_route: usize,
    pub labels_ambiguous: usize,
    pub labels_leadered: usize,
    pub ambiguous_labels: Vec<(String, String)>,
    pub passes_near_unrelated_node: usize,
    pub enclosure_crossings: usize,
    pub enclosure_entrances: usize,
    pub near_misses: Vec<router::NearMiss>,
    pub skipped_labels: Vec<(String, String)>,
    pub groups: Vec<(String, usize)>,
    pub pinned: usize,
    pub pins: Vec<layout::PinConflict>,
    pub trunks: Vec<TrunkReport>,
    pub junctions: usize,
    pub short_routes: Vec<ShortRoute>,
    pub sections: Vec<SectionReport>,
    pub dot_hues: DotHueStats,
}

#[derive(Debug, Clone, PartialEq, Eq)]
pub struct SectionReport {
    pub diagram: String,
    pub title: String,
    pub description: Option<String>,
    pub description_lines: Vec<String>,
    pub extent: (i32, i32),
    pub origin: (i32, i32),
    pub header: (i32, i32),
    pub rule: Option<i32>,
    pub width: i32,
    pub rule_width: i32,
    pub frames: Vec<(i32, i32, i32, i32)>,
    pub enclosures: Vec<Vec<String>>,
    pub containers: Vec<(String, Vec<(String, String)>)>,
    pub focus: Vec<String>,
    pub nodes: usize,
    pub edges: usize,
    pub routes: usize,
}

#[derive(Debug, Clone, Copy, Default, PartialEq, Eq)]
pub struct DotHueStats {
    pub by_source: usize,
    pub by_destination: usize,
    pub conflicts: usize,
    pub source_conflicts: usize,
    pub destination_conflicts: usize,
}

impl DotHueStats {
    pub fn add(&mut self, other: &DotHueStats) {
        self.by_source += other.by_source;
        self.by_destination += other.by_destination;
        self.conflicts += other.conflicts;
        self.source_conflicts += other.source_conflicts;
        self.destination_conflicts += other.destination_conflicts;
    }
}

fn hue_stats(plan: &DotHuePlan) -> DotHueStats {
    DotHueStats {
        by_source: plan
            .ends
            .iter()
            .filter(|end| **end == DotEnd::Source)
            .count(),
        by_destination: plan
            .ends
            .iter()
            .filter(|end| **end == DotEnd::Destination)
            .count(),
        conflicts: plan.conflicts,
        source_conflicts: plan.source_conflicts,
        destination_conflicts: plan.destination_conflicts,
    }
}

#[derive(Debug, Clone, PartialEq, Eq)]
pub struct ShortRoute {
    pub route: String,
    pub from: String,
    pub to: String,
    pub dot_cells: usize,
}

#[derive(Debug, Clone, Default)]
pub struct TrunkReport {
    pub id: String,
    pub from: String,
    pub to: String,
    pub branches: usize,
    pub junctions: usize,
}

pub fn build_flow_with_report(spec: &Spec) -> Result<(Graph, Report)> {
    let palette = GroupPalette::for_spec(spec);
    if spec.is_canvas() {
        return build_canvas(spec, palette);
    }
    let (flow, report, _colors) = build_single(spec, &palette)?;
    Ok((flow, report))
}

fn build_single(
    spec: &Spec,
    palette: &GroupPalette,
) -> Result<(Graph, Report, BTreeMap<String, Color>)> {
    let mut labels: BTreeMap<String, String> = BTreeMap::new();
    for node in &spec.nodes {
        labels.insert(
            node.id.clone(),
            node.label.clone().unwrap_or_else(|| node.id.clone()),
        );
    }
    for edge in &spec.edges {
        for id in [&edge.from, &edge.to] {
            labels.entry(id.clone()).or_insert_with(|| id.clone());
        }
    }

    let routes_spec = routed_edges(spec);

    let mut nodes: Vec<Node<TextContent>> = labels
        .iter()
        .map(|(id, label)| {
            let mut node = Node::from_text(id.clone(), (0.0, 0.0), label.as_str());
            node.width = node.width.max(4.0);
            node.height = node.height.max(4.0);
            node.content = node
                .content
                .clone()
                .with_border_style(Style::default().fg(node_border()));
            node
        })
        .collect();

    let mut out_deg: BTreeMap<&str, usize> = BTreeMap::new();
    let mut in_deg: BTreeMap<&str, usize> = BTreeMap::new();
    let mut spur_deg: BTreeMap<&str, usize> = BTreeMap::new();
    for route in &routes_spec {
        if matches!(route.role, router::Role::Spur { .. }) {
            *spur_deg.entry(route.to.as_str()).or_insert(0) += 1;
            continue;
        }
        *out_deg.entry(route.from.as_str()).or_insert(0) += 1;
        *in_deg.entry(route.to.as_str()).or_insert(0) += 1;
    }
    for node in &mut nodes {
        let busiest = out_deg
            .get(node.id.as_str())
            .copied()
            .unwrap_or(0)
            .max(in_deg.get(node.id.as_str()).copied().unwrap_or(0));
        let need = (2 * busiest + 1) as f64;
        let spur_need = (2 * spur_deg.get(node.id.as_str()).copied().unwrap_or(0) + 1) as f64;
        match spec.direction {
            Direction::TopToBottom => {
                node.width = node.width.max(need).max(spur_need);
                node.height = node.height.max(spur_need);
            }
            Direction::LeftToRight => {
                node.height = node.height.max(need).max(spur_need);
                node.width = node.width.max(spur_need);
            }
        }
    }

    let pins = rank_pins(&nodes, spec);
    let structured = !spec.groups().is_empty()
        || spec.edges.iter().any(|edge| edge.minlen() > 1)
        || spec.edges.iter().any(|edge| edge.wants_label_slot())
        || pins.iter().any(Option::is_none);
    let mut conflicts: Vec<layout::PinConflict> = Vec::new();
    nodes = place_nodes(nodes, spec, &pins, structured, &mut conflicts).0;

    let edges: Vec<Edge<FlowEdge>> = routes_spec
        .iter()
        .enumerate()
        .map(|(index, route)| {
            let mut built = Edge::new(format!("e{index}"), route.from.clone(), route.to.clone());
            if let Some(label) = &route.label {
                built = built.with_label(label.clone());
            }
            let content = match route.timing {
                Timing::Static => FlowEdge::plain(),
                Timing::Constant(rate) => FlowEdge::constant(rate),
                Timing::SameArrival { duration_ms } => FlowEdge::same_arrival(duration_ms),
            }
            .with_dots(route.dots)
            .with_dashed(route.dashed);
            let animated = !matches!(route.timing, Timing::Static) && route.dots != DotMode::None;
            built.with_content(content).with_animated(animated)
        })
        .collect();

    let mut flow = Flow::with_graph(nodes, edges)?;
    let boxes = node_boxes(&flow, spec);
    let axis = match spec.direction {
        Direction::TopToBottom => router::FlowAxis::TopToBottom,
        Direction::LeftToRight => router::FlowAxis::LeftToRight,
    };
    let mut side_counts: HashMap<(&str, router::Side), usize> = HashMap::new();
    for route in &routes_spec {
        let src = boxes.iter().find(|n| n.id == route.from).expect("source");
        let tgt = boxes.iter().find(|n| n.id == route.to).expect("target");
        if matches!(route.role, router::Role::Spur { .. }) {
            for side in [
                router::Side::Top,
                router::Side::Bottom,
                router::Side::Left,
                router::Side::Right,
            ] {
                *side_counts.entry((tgt.id.as_str(), side)).or_insert(0) += 1;
            }
            continue;
        }
        let (source_side, target_side) = router::sides_for(src, tgt, axis);
        *side_counts
            .entry((src.id.as_str(), source_side))
            .or_insert(0) += 1;
        *side_counts
            .entry((tgt.id.as_str(), target_side))
            .or_insert(0) += 1;
    }
    let mut nodes: Vec<_> = flow.nodes().cloned().collect();
    for node in &mut nodes {
        for side in [
            router::Side::Top,
            router::Side::Bottom,
            router::Side::Left,
            router::Side::Right,
        ] {
            let need = (2 * side_counts
                .get(&(node.id.as_str(), side))
                .copied()
                .unwrap_or(0)
                + 1) as f64;
            match side {
                router::Side::Top | router::Side::Bottom => node.width = node.width.max(need),
                router::Side::Left | router::Side::Right => node.height = node.height.max(need),
            }
        }
    }
    let (nodes, label_anchors) = place_nodes(nodes, spec, &pins, structured, &mut conflicts);
    flow.set_nodes(nodes)?;
    flow = flow.with_theme(spec.theme());
    let colors = paint_nodes(&mut flow, spec, palette)?;

    let boxes = node_boxes(&flow, spec);
    let index_of = |id: &str| boxes.iter().position(|b| b.id == id).unwrap_or(0);
    let edge_specs: Vec<router::EdgeSpec> = routes_spec
        .iter()
        .enumerate()
        .map(|(index, route)| router::EdgeSpec {
            from: index_of(&route.from),
            to: index_of(&route.to),
            label: route.label.clone(),
            label_slot: gutter_label(index, route, &label_anchors),
            role: route.role,
        })
        .collect();
    let plan = router::plan(&boxes, &edge_specs, axis);
    if !plan.unrouted.is_empty() {
        let failed: Vec<_> = plan
            .unrouted
            .iter()
            .map(|&index| format!("{} -> {}", routes_spec[index].from, routes_spec[index].to))
            .collect();
        bail!(
            "no obstacle-safe route for {}; increase node/layer spacing",
            failed.join(", ")
        );
    }
    let routes: BTreeMap<String, Route> = plan
        .routes
        .iter()
        .enumerate()
        .filter_map(|(index, planned)| {
            planned
                .as_ref()
                .map(|planned| (format!("e{index}"), route_from(planned)))
        })
        .collect();
    for (id, content) in flow.edges_content_mut() {
        if let Some(route) = routes.get(id) {
            content.set_route(route.clone());
        }
    }
    let hue_routes: Vec<usize> = routes_spec
        .iter()
        .enumerate()
        .filter(|(_, route)| route.animated())
        .map(|(index, _)| index)
        .collect();
    let hue_ends: Vec<(Option<Color>, Option<Color>)> = hue_routes
        .iter()
        .map(|&index| {
            let route = &routes_spec[index];
            (
                colors.get(&route.from).copied(),
                colors.get(&route.to).copied(),
            )
        })
        .collect();
    let dot_hues = dot_hue_plan(&hue_ends);
    let mut dot_colors: BTreeMap<String, Color> = BTreeMap::new();
    for (slot, color) in dot_hues.colors.iter().enumerate() {
        if let Some(color) = color {
            dot_colors.insert(format!("e{}", hue_routes[slot]), *color);
        }
    }
    for (id, content) in flow.edges_content_mut() {
        if let Some(color) = dot_colors.get(id) {
            content.set_dot_color(Some(*color));
        }
    }
    for node in &boxes {
        flow.set_handle_styles(&node.id, Some(border_handle_style()));
    }

    let report = Report {
        nodes: boxes.len(),
        edges: spec.edges.len(),
        enclosure_crossings: 0,
        enclosure_entrances: 0,
        routes: routes_spec.len(),
        extent: plan.extent,
        shared_run: plan.shared_run,
        crossings: plan.crossings,
        touching_bends: plan.touching_bends,
        labels_skipped: plan.labels_skipped,
        labels_placed: plan.labels_placed,
        labels_total: plan.labels_total,
        labels_on_route: plan.labels_on_route,
        labels_ambiguous: plan.labels_ambiguous,
        labels_leadered: plan.labels_leadered,
        ambiguous_labels: plan
            .ambiguous_labels
            .iter()
            .map(|(index, label)| (format!("e{index}"), label.clone()))
            .collect(),
        passes_near_unrelated_node: plan.passes_near_unrelated_node,
        near_misses: plan.near_misses.clone(),
        skipped_labels: plan
            .skipped_labels
            .iter()
            .map(|(index, label)| (format!("e{index}"), label.clone()))
            .collect(),
        groups: spec.groups(),
        pinned: pins.iter().filter(|pin| pin.is_some()).count(),
        pins: conflicts,
        trunks: spec
            .trunks
            .iter()
            .enumerate()
            .map(|(index, trunk)| TrunkReport {
                id: trunk.id.clone(),
                from: trunk.from.clone(),
                to: trunk.to.clone(),
                branches: trunk.branches.len(),
                junctions: plan
                    .trunks
                    .get(index)
                    .map(|routed| routed.junctions.len())
                    .unwrap_or(0),
            })
            .collect(),
        junctions: plan.junctions.len(),
        short_routes: routes_spec
            .iter()
            .enumerate()
            .filter(|(_, route)| route.animated())
            .filter_map(|(index, route)| {
                let cells = plan.routes.get(index)?.as_ref()?.dot_cells.len();
                (cells < MIN_DOT_CELLS).then(|| ShortRoute {
                    route: format!("e{index}"),
                    from: route.from.clone(),
                    to: route.to.clone(),
                    dot_cells: cells,
                })
            })
            .collect(),
        sections: Vec::new(),
        dot_hues: hue_stats(&dot_hues),
    };
    Ok((flow, report, colors))
}

fn graph_bounds(flow: &Graph) -> (f64, f64, f64, f64) {
    let mut bounds: Option<(f64, f64, f64, f64)> = None;
    let mut grow = |x0: f64, y0: f64, x1: f64, y1: f64| {
        bounds = Some(match bounds {
            None => (x0, y0, x1, y1),
            Some((ax, ay, bx, by)) => (ax.min(x0), ay.min(y0), bx.max(x1), by.max(y1)),
        });
    };
    for node in flow.nodes() {
        let bounds = node.bounds();
        grow(
            bounds.position.x,
            bounds.position.y,
            bounds.position.x + bounds.dimensions.width,
            bounds.position.y + bounds.dimensions.height,
        );
    }
    for edge in flow.edges() {
        if let Some((x0, y0, x1, y1)) = edge.content.planned().and_then(|route| route.bounds()) {
            grow(x0, y0, x1 + 1.0, y1 + 1.0);
        }
    }
    bounds.unwrap_or((0.0, 0.0, 0.0, 0.0))
}

pub fn sections_extent(sections: &[SectionReport]) -> (i32, i32) {
    let width = sections
        .iter()
        .map(|section| section.width)
        .max()
        .unwrap_or(0);
    let height = sections
        .iter()
        .map(|section| section.origin.1 + section.extent.1)
        .max()
        .unwrap_or(0);
    (width, height)
}

pub fn graph_extent(flow: &Graph) -> (i32, i32) {
    let (min_x, min_y, max_x, max_y) = graph_bounds(flow);
    let width = (max_x - min_x).ceil() as i32;
    let height = (max_y - min_y).ceil() as i32;
    (width.max(1), height.max(1))
}

pub fn enclosure_rects(flow: &Graph, groups: &[Vec<String>]) -> Vec<(i32, i32, i32, i32)> {
    groups
        .iter()
        .filter_map(|members| {
            let ids: Vec<&str> = members.iter().map(String::as_str).collect();
            let mut rect: Option<(i32, i32, i32, i32)> = None;
            for node in flow.nodes() {
                if !ids.contains(&node.id.as_str()) {
                    continue;
                }
                let (x, y, w, h) = node_rect(node);
                let (x1, y1) = (x + w - 1, y + h - 1);
                rect = Some(match rect {
                    None => (x, y, x1, y1),
                    Some((ax, ay, bx, by)) => (ax.min(x), ay.min(y), bx.max(x1), by.max(y1)),
                });
            }
            rect.map(|(x0, y0, x1, y1)| (x0 - 2, y0 - 2, x1 - x0 + 5, y1 - y0 + 5))
        })
        .collect()
}

fn node_rect(node: &Node<TextContent>) -> (i32, i32, i32, i32) {
    let rect = node.bounds();
    (
        rect.position.x.round() as i32,
        rect.position.y.round() as i32,
        rect.width().round() as i32,
        rect.height().round() as i32,
    )
}

const WRAP_WIDTH: usize = 96;
const WRAP_MAX_LINES: usize = 3;

fn wrap_text(text: &str, width: usize, max_lines: usize) -> Vec<String> {
    let mut lines: Vec<String> = Vec::new();
    let mut current = String::new();
    for word in text.split_whitespace() {
        let extra = if current.is_empty() { word.chars().count() } else { 1 + word.chars().count() };
        if !current.is_empty() && current.chars().count() + extra > width {
            lines.push(std::mem::take(&mut current));
            if lines.len() == max_lines {
                break;
            }
        }
        if !current.is_empty() {
            current.push(' ');
        }
        current.push_str(word);
    }
    if lines.len() < max_lines && !current.is_empty() {
        lines.push(current);
    }
    if lines.len() == max_lines
        && let Some(last) = lines.last().cloned()
        && last.chars().count() > width
    {
        let cut: String = last.chars().take(width.saturating_sub(1)).collect();
        if let Some(slot) = lines.last_mut() {
            *slot = format!("{cut}\u{2026}");
        }
    }
    lines
}

fn build_canvas(spec: &Spec, mut palette: GroupPalette) -> Result<(Graph, Report)> {
    let mut nodes: Vec<Node<TextContent>> = Vec::new();
    let mut edges: Vec<Edge<FlowEdge>> = Vec::new();
    let mut sections: Vec<SectionReport> = Vec::new();
    let mut total = Report::default();
    let mut dot_hues = DotHueStats::default();
    let mut cursor: i32 = 0;

    for diagram in spec.diagrams.iter() {
        let graph = diagram.graph.as_ref();
        let (flow, report, _colors) = build_single(graph, &palette)?;
        palette.extend(graph);

        let (min_x, min_y, max_x, max_y) = graph_bounds(&flow);
        let base_width = ((max_x - min_x).ceil() as i32).max(report.extent.0 + 1);
        let base_height = ((max_y - min_y).ceil() as i32).max(report.extent.1 + 1);
        let mut groups: Vec<Vec<String>> = Vec::new();
        if !diagram.enclosure.is_empty() {
            groups.push(diagram.enclosure.clone());
        }
        groups.extend(diagram.enclosures.iter().cloned());
        let group_rects: Vec<(i32, i32, i32, i32)> = groups
            .iter()
            .filter_map(|members| {
                let ids: Vec<&str> = members.iter().map(String::as_str).collect();
                let mut rect: Option<(i32, i32, i32, i32)> = None;
                for node in flow.nodes() {
                    if !ids.contains(&node.id.as_str()) {
                        continue;
                    }
                    let (x0, y0, w, h) = node_rect(node);
                    let (x1, y1) = (x0 + w - 1, y0 + h - 1);
                    rect = Some(match rect {
                        None => (x0, y0, x1, y1),
                        Some((ax, ay, bx, by)) => (ax.min(x0), ay.min(y0), bx.max(x1), by.max(y1)),
                    });
                }
                rect
            })
            .collect();
        let pad = i32::from(
            diagram.enclosed || !group_rects.is_empty() || !diagram.containers.is_empty(),
        );
        let enclosure_rows = if diagram.enclosed || !group_rects.is_empty() {
            2
        } else {
            0
        };
        let width = base_width + pad * 2;
        let height = base_height + pad * 2 + enclosure_rows;
        let rule = Some(cursor + 1);
        let mut top = cursor + 2;
        let title_row = top;
        let description_lines: Vec<String> = diagram
            .description
            .as_deref()
            .map(|text| wrap_text(text, WRAP_WIDTH, WRAP_MAX_LINES))
            .unwrap_or_default();
        let description_rows = description_lines.len() as i32;
        top = title_row + 1 + description_rows + 1;
        top += enclosure_rows;
        let section_width = width
            .max(diagram.title.chars().count() as i32)
            .max(
                description_lines
                    .iter()
                    .map(|line| line.chars().count() as i32)
                    .max()
                    .unwrap_or(0),
            );

        let dx = -min_x + pad as f64;
        let dy = top as f64 - min_y + pad as f64;
        for node in flow.nodes() {
            let mut node = node.clone();
            node.id = format!("{}:{}", diagram.id, node.id);
            node.position = Position::new(node.position.x + dx, node.position.y + dy);
            nodes.push(node);
        }
        for edge in flow.edges() {
            let mut edge = edge.clone();
            edge.id = format!("{}:{}", diagram.id, edge.id);
            edge.source = format!("{}:{}", diagram.id, edge.source);
            edge.target = format!("{}:{}", diagram.id, edge.target);
            edge.content.translate(dx, dy);
            edges.push(edge);
        }

        let ns = |id: &str| format!("{}:{}", diagram.id, id);
        let enclosures: Vec<Vec<String>> = if group_rects.is_empty() {
            if diagram.enclosed {
                vec![graph.nodes.iter().map(|n| ns(&n.id)).collect()]
            } else {
                Vec::new()
            }
        } else {
            groups
                .iter()
                .map(|group| group.iter().map(|id| ns(id)).collect())
                .collect()
        };
        let frames: Vec<(i32, i32, i32, i32)> = if group_rects.is_empty() {
            if diagram.enclosed {
                vec![(0, top - 2, base_width + 4, base_height + 4)]
            } else {
                Vec::new()
            }
        } else {
            group_rects
                .iter()
                .map(|&(x0, y0, x1, y1)| (x0 + dx as i32 - 2, y0 + dy as i32 - 2, x1 - x0 + 5, y1 - y0 + 5))
                .collect()
        };
        let focus: Vec<String> = graph
            .nodes
            .iter()
            .filter(|node| node.focus)
            .map(|node| format!("{}:{}", diagram.id, node.id))
            .collect();
        sections.push(SectionReport {
            diagram: diagram.id.clone(),
            title: diagram.title.clone(),
            description: diagram.description.clone(),
            description_lines: description_lines.clone(),
            extent: (width, height),
            origin: (0, top),
            header: (0, title_row),
            rule,
            width: section_width,
            rule_width: 0,
            frames: frames.clone(),
            enclosures,
            containers: diagram
                .containers
                .iter()
                .map(|c| {
                    let members = c
                        .members
                        .iter()
                        .map(|id| {
                            let text = graph
                                .nodes
                                .iter()
                                .find(|n| &n.id == id)
                                .map(|n| n.label.clone().unwrap_or_else(|| n.id.clone()))
                                .unwrap_or_else(|| id.clone());
                            (format!("{}:{}", diagram.id, id), text)
                        })
                        .collect();
                    (c.label.clone(), members)
                })
                .collect(),
            focus,
            nodes: report.nodes,
            edges: report.edges,
            routes: report.routes,
        });

        total.nodes += report.nodes;
        total.edges += report.edges;
        total.routes += report.routes;
        total.shared_run = total.shared_run.max(report.shared_run);
        total.crossings += report.crossings;
        total.touching_bends += report.touching_bends;
        total.labels_skipped += report.labels_skipped;
        total.labels_placed += report.labels_placed;
        total.labels_total += report.labels_total;
        total.labels_on_route += report.labels_on_route;
        total.labels_ambiguous += report.labels_ambiguous;
        total.labels_leadered += report.labels_leadered;
        total.passes_near_unrelated_node += report.passes_near_unrelated_node;
        total.junctions += report.junctions;
        for (route, label) in &report.ambiguous_labels {
            total
                .ambiguous_labels
                .push((format!("{}:{route}", diagram.id), label.clone()));
        }
        for miss in &report.near_misses {
            let mut miss = miss.clone();
            miss.diagram = Some(diagram.id.clone());
            total.near_misses.push(miss);
        }
        total.pinned += report.pinned;
        for conflict in &report.pins {
            let mut conflict = conflict.clone();
            conflict.from = format!("{}:{}", diagram.id, conflict.from);
            conflict.to = format!("{}:{}", diagram.id, conflict.to);
            total.pins.push(conflict);
        }
        for trunk in &report.trunks {
            let mut trunk = trunk.clone();
            trunk.id = format!("{}:{}", diagram.id, trunk.id);
            total.trunks.push(trunk);
        }
        for short in &report.short_routes {
            let mut short = short.clone();
            short.route = format!("{}:{}", diagram.id, short.route);
            total.short_routes.push(short);
        }
        for (edge, label) in &report.skipped_labels {
            total
                .skipped_labels
                .push((format!("{}:{edge}", diagram.id), label.clone()));
        }
        for &(fx, fy, fw, fh) in &frames {
            let (x0, y0) = (fx, fy);
            let (x1, y1) = (fx + fw - 1, fy + fh - 1);
            let on_boundary = |px: i32, py: i32| {
                let on_row = (py == y0 || py == y1) && px >= x0 && px <= x1;
                let on_col = (px == x0 || px == x1) && py >= y0 && py <= y1;
                on_row || on_col
            };
            for edge in flow.edges() {
                let Some(route) = edge.content.route() else {
                    continue;
                };
                let cells: Vec<(i32, i32)> = route
                    .points
                    .iter()
                    .map(|&(px, py)| (px as i32 + dx as i32, py as i32 + dy as i32))
                    .collect();
                let touches = cells.iter().any(|&(px, py)| on_boundary(px, py));
                if touches {
                    total.enclosure_entrances += 1;
                }
                for pair in cells.windows(2) {
                    let ((ax, ay), (bx, by)) = (pair[0], pair[1]);
                    let along_row = ay == by && on_boundary(ax, ay) && on_boundary(bx, by);
                    let along_col = ax == bx && on_boundary(ax, ay) && on_boundary(bx, by);
                    if along_row || along_col {
                        total.enclosure_crossings += 1;
                    }
                }
            }
        }
        dot_hues.add(&report.dot_hues);
        cursor = top + height;
    }

    let rule_width = sections.iter().map(|s| s.width).max().unwrap_or(0);
    for section in &mut sections {
        section.rule_width = rule_width;
    }
    total.extent = sections_extent(&sections);
    total.groups = spec.groups();
    total.sections = sections;
    total.dot_hues = dot_hues;
    let canvas = Flow::with_graph(nodes, edges)?.with_theme(spec.theme());
    Ok((canvas, total))
}

struct RoutedEdge {
    from: String,
    to: String,
    label: Option<String>,
    label_slot: bool,
    dots: DotMode,
    dashed: bool,
    timing: Timing,
    role: router::Role,
}

impl RoutedEdge {
    fn animated(&self) -> bool {
        !matches!(self.timing, Timing::Static) && self.dots != DotMode::None
    }
}

fn routed_edges(spec: &Spec) -> Vec<RoutedEdge> {
    let mut out: Vec<RoutedEdge> = spec
        .edges
        .iter()
        .map(|edge| RoutedEdge {
            from: edge.from.clone(),
            to: edge.to.clone(),
            label: edge.label.clone(),
            label_slot: edge.wants_label_slot(),
            dots: edge.dots_mode(),
            dashed: edge.dashed(),
            timing: edge.timing(),
            role: router::Role::Edge,
        })
        .collect();
    for (trunk, spec_trunk) in spec.trunks.iter().enumerate() {
        out.push(RoutedEdge {
            from: spec_trunk.from.clone(),
            to: spec_trunk.to.clone(),
            label: spec_trunk.label.clone(),
            label_slot: false,
            dots: DotMode::None,
            dashed: false,
            timing: Timing::Static,
            role: router::Role::Corridor { trunk },
        });
        for (slot, branch) in spec_trunk.branches.iter().enumerate() {
            out.push(RoutedEdge {
                from: spec_trunk.from.clone(),
                to: branch.clone(),
                label: None,
                label_slot: false,
                dots: DotMode::None,
                dashed: false,
                timing: Timing::Static,
                role: router::Role::Spur { trunk, slot },
            });
        }
    }
    out
}

fn node_boxes(flow: &Graph, spec: &Spec) -> Vec<router::NodeBox> {
    let mut layer_of: BTreeMap<&str, usize> = BTreeMap::new();
    for (index, layer) in spec.layers.iter().enumerate() {
        for id in layer {
            if !id.is_empty() {
                layer_of.insert(id.as_str(), index);
            }
        }
    }
    let mut positions: Vec<_> = flow
        .nodes()
        .map(|node| {
            let bounds = node.bounds();
            match spec.direction {
                Direction::TopToBottom => bounds.position.y.round() as i32,
                Direction::LeftToRight => bounds.position.x.round() as i32,
            }
        })
        .collect();
    positions.sort_unstable();
    positions.dedup();
    flow.nodes()
        .map(|node| {
            let bounds = node.bounds();
            let along = match spec.direction {
                Direction::TopToBottom => bounds.position.y,
                Direction::LeftToRight => bounds.position.x,
            }
            .round() as i32;
            router::NodeBox {
                id: node.id.clone(),
                x: bounds.position.x.round() as i32,
                y: bounds.position.y.round() as i32,
                w: bounds.dimensions.width.round() as i32,
                h: bounds.dimensions.height.round() as i32,
                layer: layer_of
                    .get(node.id.as_str())
                    .copied()
                    .unwrap_or_else(|| positions.binary_search(&along).expect("layer")),
            }
        })
        .collect()
}

fn route_from(planned: &router::Planned) -> Route {
    Route::new(
        planned
            .points
            .iter()
            .map(|&(x, y)| (x as f64, y as f64))
            .collect(),
        planned.src.handle(),
        planned.tgt.handle(),
        planned.label.map(|(x, y)| (x as f64, y as f64)),
    )
    .with_junctions(
        planned
            .junctions
            .iter()
            .map(|&(x, y)| (x as f64, y as f64))
            .collect(),
    )
    .with_dot_cells(
        planned
            .dot_cells
            .iter()
            .map(|&(x, y)| (x as f64, y as f64))
            .collect(),
    )
    .with_label_leader(
        planned
            .label_leader
            .iter()
            .map(|&(x, y)| (x as f64, y as f64))
            .collect(),
    )
    .with_detached_src(planned.detached_src)
}

fn place_by_layers(mut nodes: Vec<Node<TextContent>>, spec: &Spec) -> Vec<Node<TextContent>> {
    let max_h = nodes.iter().map(|n| n.height).fold(0.0_f64, f64::max);
    let margin = 1.0;

    let mut slots: BTreeMap<&str, (usize, usize)> = BTreeMap::new();
    for (layer_index, layer) in spec.layers.iter().enumerate() {
        for (col, id) in layer.iter().enumerate() {
            if !id.is_empty() {
                slots.insert(id.as_str(), (layer_index, col));
            }
        }
    }

    let tb = matches!(spec.direction, Direction::TopToBottom);
    let col_count = slots.values().map(|&(_, col)| col + 1).max().unwrap_or(1);
    let mut col_size = vec![0.0_f64; col_count];
    for node in &nodes {
        if let Some(&(_, col)) = slots.get(node.id.as_str()) {
            let size = if tb { node.width } else { node.height };
            col_size[col] = col_size[col].max(size);
        }
    }
    let across_gap = if tb { 4.0 } else { 1.0 };
    let mut col_pos = vec![0.0_f64; col_count];
    let mut cursor = margin;
    for col in 0..col_count {
        col_pos[col] = cursor;
        cursor += col_size[col] + across_gap;
    }

    let mut crossing = vec![0usize; spec.layers.len().saturating_sub(1)];
    for edge in &spec.edges {
        if let (Some(&(s, _)), Some(&(t, _))) =
            (slots.get(edge.from.as_str()), slots.get(edge.to.as_str()))
            && s != t
        {
            let (lo, hi) = (s.min(t), s.max(t));
            for gap in lo..hi {
                if gap < crossing.len() {
                    crossing[gap] += 1;
                }
            }
        }
    }
    let max_w = nodes.iter().map(|n| n.width).fold(0.0_f64, f64::max);
    let along_step = if tb { max_h } else { max_w };
    let mut gap_label = vec![0usize; spec.layers.len().saturating_sub(1)];
    for edge in &spec.edges {
        let Some(label) = edge.label.as_deref() else {
            continue;
        };
        if let (Some(&(s, _)), Some(&(t, _))) =
            (slots.get(edge.from.as_str()), slots.get(edge.to.as_str()))
            && s != t
        {
            let (lo, hi) = (s.min(t), s.max(t));
            for gap in lo..hi {
                if gap < gap_label.len() {
                    gap_label[gap] = gap_label[gap].max(label.chars().count());
                }
            }
        }
    }
    let mut along = vec![margin; spec.layers.len()];
    for index in 1..spec.layers.len() {
        let base = 3.0 + (crossing[index - 1] as f64 / 2.0).ceil();
        let channel = if tb {
            base
        } else {
            base.max(gap_label[index - 1] as f64 + 4.0)
        };
        along[index] = along[index - 1] + along_step + channel;
    }

    for node in &mut nodes {
        let Some(&(layer, col)) = slots.get(node.id.as_str()) else {
            continue;
        };
        let span = if tb { node.width } else { node.height };
        let across = (col_pos[col] + (col_size[col] - span) / 2.0).round();
        let (x, y, source, target) = match spec.direction {
            Direction::TopToBottom => (
                across,
                along[layer],
                HandlePosition::Bottom,
                HandlePosition::Top,
            ),
            Direction::LeftToRight => (
                along[layer],
                across,
                HandlePosition::Right,
                HandlePosition::Left,
            ),
        };
        node.position = Position::new(x, y);
        node.source_position = source;
        node.target_position = target;
    }
    nodes
}

fn place_nodes(
    nodes: Vec<Node<TextContent>>,
    spec: &Spec,
    pins: &[Option<usize>],
    structured: bool,
    conflicts: &mut Vec<layout::PinConflict>,
) -> (Vec<Node<TextContent>>, LabelAnchors) {
    if structured || spec.layers.is_empty() {
        place_with_engine(nodes, spec, pins, conflicts)
    } else {
        (place_by_layers(nodes, spec), BTreeMap::new())
    }
}

type LabelAnchors = BTreeMap<usize, (i32, i32)>;

fn gutter_label(
    index: usize,
    route: &RoutedEdge,
    anchors: &LabelAnchors,
) -> Option<router::LabelSlot> {
    if !route.label_slot {
        return None;
    }
    let label = route.label.as_deref()?;
    let anchor = *anchors.get(&index)?;
    Some(router::LabelSlot {
        anchor,
        width: label.chars().count() as i32,
    })
}

fn rank_pins(nodes: &[Node<TextContent>], spec: &Spec) -> Vec<Option<usize>> {
    let mut pins = vec![None; nodes.len()];
    for (rank_index, layer) in spec.layers.iter().enumerate() {
        for id in layer {
            if id.is_empty() {
                continue;
            }
            if let Some(index) = nodes.iter().position(|node| node.id == *id) {
                pins[index] = Some(rank_index);
            }
        }
    }
    pins
}

fn place_with_engine(
    mut nodes: Vec<Node<TextContent>>,
    spec: &Spec,
    pins: &[Option<usize>],
    conflicts: &mut Vec<layout::PinConflict>,
) -> (Vec<Node<TextContent>>, LabelAnchors) {
    let group_of: HashMap<&str, &str> = spec
        .nodes
        .iter()
        .filter_map(|node| Some((node.id.as_str(), node.group.as_deref()?)))
        .collect();
    let layout_nodes: Vec<layout::LayoutNode> = nodes
        .iter()
        .map(|node| layout::LayoutNode {
            id: node.id.clone(),
            w: node.width,
            h: node.height,
            group: group_of
                .get(node.id.as_str())
                .map(|group| group.to_string()),
        })
        .collect();
    let routes = routed_edges(spec);
    let layout_edges: Vec<layout::LayoutEdge> = routes
        .iter()
        .enumerate()
        .map(|(index, route)| {
            let minlen = match route.role {
                router::Role::Edge => spec.edges.get(index).map(|edge| edge.minlen()).unwrap_or(1),
                router::Role::Corridor { .. } | router::Role::Spur { .. } => 1,
            };
            layout::LayoutEdge {
                from: route.from.clone(),
                to: route.to.clone(),
                label_width: route.label.as_ref().map(|label| label.chars().count()),
                label_gutter: route.label_slot,
                minlen,
            }
        })
        .collect();
    let placement = layout::layout_with(
        &layout_nodes,
        &layout_edges,
        spec.direction,
        &layout::Options::with_pins(pins.to_vec()),
    );
    conflicts.clear();
    conflicts.extend(placement.conflicts.iter().cloned());
    for node in &mut nodes {
        if let Some(&(x, y)) = placement.positions.get(&node.id) {
            node.position = Position::new(x, y);
        }
        match spec.direction {
            Direction::TopToBottom => {
                node.source_position = HandlePosition::Bottom;
                node.target_position = HandlePosition::Top;
            }
            Direction::LeftToRight => {
                node.source_position = HandlePosition::Right;
                node.target_position = HandlePosition::Left;
            }
        }
    }
    (nodes, placement.labels)
}

pub const HEADER_HEIGHT: u16 = 1;

pub const ZOOM_LABEL: &str = "zoom: 1.00 natural";

pub fn viewport_line(cols: u16, rows: u16) -> String {
    format!("viewport: {cols}x{rows} {ZOOM_LABEL}")
}

pub fn viewport_unknown() -> String {
    format!("viewport: unknown {ZOOM_LABEL}")
}

pub fn anchor_origin(flow: &mut Graph) -> bool {
    let (span_x, span_y) = graph_extent(flow);
    let canvas = flow.canvas_size();
    if span_x <= canvas.width as i32 && span_y <= canvas.height as i32 {
        return false;
    }
    let (x, y) = flow.world_to_terminal(Position::new(0.0, 0.0));
    let dx = -f64::from(x);
    let dy = f64::from(HEADER_HEIGHT as i32 - y);
    if dx == 0.0 && dy == 0.0 {
        return false;
    }
    flow.pan(dx, dy);
    true
}

pub fn fit_natural(flow: &mut Graph) {
    flow.request_fit_view_with_options(FitViewOptions {
        min_zoom: Some(1.0),
        max_zoom: Some(1.0),
        ..FitViewOptions::default()
    });
}

#[derive(Debug, Clone, Copy, PartialEq)]
pub struct DotStats {
    pub single: usize,
    pub periodic: usize,
    pub violations: usize,
    pub constant: usize,
    pub constant_rate: f64,
    pub same_arrival: usize,
    pub same_arrival_ms: u64,
    pub origins_ok: usize,
    pub origins_total: usize,
    pub arrivals_ok: usize,
    pub arrivals_total: usize,
}

impl Default for DotStats {
    fn default() -> Self {
        Self {
            single: 0,
            periodic: 0,
            violations: 0,
            constant: 0,
            constant_rate: DEFAULT_FLOW_RATE,
            same_arrival: 0,
            same_arrival_ms: DEFAULT_DURATION_MS,
            origins_ok: 0,
            origins_total: 0,
            arrivals_ok: 0,
            arrivals_total: 0,
        }
    }
}

pub fn dot_stats(flow: &mut Graph, extent: (i32, i32), frames: usize) -> DotStats {
    fit_natural(flow);
    let width = (extent.0 + 2).max(24) as u16;
    let height = (extent.1 + 2).max(12) as u16;
    let mut terminal = Terminal::new(TestBackend::new(width, height)).expect("headless terminal");
    terminal
        .draw(|frame| draw_frame(frame, flow, " ", false, &[]))
        .expect("headless draw");

    struct Info {
        single: bool,
        dot_len: usize,
        timing: Timing,
        cells: HashSet<(i32, i32)>,
        forbidden: HashSet<(i32, i32)>,
        head: Option<(i32, i32)>,
        final_step: Option<usize>,
    }

    let mut infos: Vec<Option<Info>> = Vec::with_capacity(flow.edges().len());
    let mut owners: HashMap<(i32, i32), usize> = HashMap::new();
    let mut violations: HashSet<usize> = HashSet::new();
    let (mut single, mut periodic) = (0, 0);
    let (mut origins_ok, mut origins_total) = (0, 0);
    let (mut arrivals_ok, mut arrivals_total) = (0, 0);
    let mut durations: Vec<u64> = Vec::new();
    let mut rates: Vec<f64> = Vec::new();
    let mut final_phases: HashSet<usize> = HashSet::new();
    for (index, edge) in flow.edges().iter().enumerate() {
        let mode = edge.content.dots_mode();
        let timing = edge.content.timing();
        let Some(route) = edge.content.planned() else {
            infos.push(None);
            continue;
        };
        let terminal_cell = |(x, y): (f64, f64)| flow.world_to_terminal(Position::new(x, y));
        let points: Vec<(i32, i32)> = route
            .points
            .iter()
            .map(|&point| terminal_cell(point))
            .collect();
        let mut cells: HashSet<(i32, i32)> = HashSet::new();
        for window in points.windows(2) {
            let (from, to) = (window[0], window[1]);
            let (dx, dy) = ((to.0 - from.0).signum(), (to.1 - from.1).signum());
            let len = (to.0 - from.0).abs() + (to.1 - from.1).abs();
            for step in 0..=len {
                cells.insert((from.0 + dx * step, from.1 + dy * step));
            }
        }
        let mut forbidden: HashSet<(i32, i32)> = route
            .junctions
            .iter()
            .map(|&junction| terminal_cell(junction))
            .collect();
        let origin = route.origin_cell().map(terminal_cell);
        if let Some(origin) = origin {
            forbidden.remove(&origin);
        }
        if let (Some(first), Some(last)) = (points.first(), points.last()) {
            forbidden.insert(*first);
            forbidden.insert(*last);
        }
        if points.len() > 2 {
            for point in &points[1..points.len() - 1] {
                forbidden.insert(*point);
            }
        }
        if let Some(origin) = origin {
            forbidden.remove(&origin);
        }
        for &cell in &cells {
            *owners.entry(cell).or_insert(0) += 1;
        }

        let dot_len = route.dot_cells.len();
        let animating = !matches!(timing, Timing::Static) && mode != DotMode::None;
        if animating && route.points.len() >= 2 {
            origins_total += 1;
            let origin = route.origin_cell();
            if origin.is_some() && route.dot_cells.first().copied() == origin {
                origins_ok += 1;
            } else {
                violations.insert(index);
            }
            if dot_len >= MIN_DOT_CELLS {
                match mode {
                    DotMode::Single => single += 1,
                    DotMode::Periodic => periodic += 1,
                    DotMode::None => {}
                }
                match timing {
                    Timing::SameArrival { duration_ms } => durations.push(duration_ms),
                    Timing::Constant(rate) => rates.push(rate),
                    Timing::Static => {}
                }
            }
        }

        let final_step = match timing {
            Timing::SameArrival { duration_ms } if animating && dot_len >= MIN_DOT_CELLS => {
                let steps = (duration_ms / ANIMATION_STEP_MS).max(1) as usize;
                let lands = dot_index(dot_len, timing, steps) == Some(dot_len.saturating_sub(1));
                if lands {
                    arrivals_total += 1;
                }
                lands.then_some(steps)
            }
            _ => None,
        };
        if let Some(step) = final_step {
            final_phases.insert(step);
        }

        infos.push(Some(Info {
            single: mode == DotMode::Single && dot_len >= MIN_DOT_CELLS,
            dot_len,
            timing,
            cells,
            forbidden,
            head: points.last().copied(),
            final_step,
        }));
    }

    let mut phases: Vec<usize> = (0..frames).collect();
    for step in final_phases {
        if step >= frames {
            phases.push(step);
        }
    }
    let mut arrived: HashSet<usize> = HashSet::new();
    for phase in phases {
        for (_, content) in flow.edges_content_mut() {
            content.set_phase(phase);
        }
        terminal
            .draw(|frame| draw_frame(frame, flow, " ", false, &[]))
            .expect("headless draw");
        let buffer = terminal.backend().buffer();
        let row = buffer.area.width as usize;
        let mut hits: HashMap<usize, usize> = HashMap::new();
        for (index, cell) in buffer.content.iter().enumerate() {
            if cell.symbol() != "●" {
                continue;
            }
            let at = ((index % row) as i32, (index / row) as i32);
            for (edge, info) in infos.iter().enumerate() {
                let Some(info) = info else {
                    continue;
                };
                if !info.cells.contains(&at) {
                    continue;
                }
                *hits.entry(edge).or_insert(0) += 1;
                if info.forbidden.contains(&at) || owners.get(&at).copied().unwrap_or(0) > 1 {
                    violations.insert(edge);
                }
            }
        }
        for (edge, info) in infos.iter().enumerate() {
            let Some(info) = info else {
                continue;
            };
            if !info.single {
                continue;
            }
            let at_arrow =
                dot_index(info.dot_len, info.timing, phase) == Some(info.dot_len.saturating_sub(1));
            let visible = hits.get(&edge).copied().unwrap_or(0);
            if if at_arrow { visible > 1 } else { visible != 1 } {
                violations.insert(edge);
            }
        }
        for (edge, info) in infos.iter().enumerate() {
            let Some(info) = info else {
                continue;
            };
            if info.final_step != Some(phase) {
                continue;
            }
            let Some((x, y)) = info.head else {
                continue;
            };
            if x < 0 || y < 0 || x as u16 >= buffer.area.width || y as u16 >= buffer.area.height {
                continue;
            }
            let glyph = buffer[(x as u16, y as u16)].symbol();
            if matches!(glyph, "▲" | "▼" | "▶" | "◀") {
                arrived.insert(edge);
            }
        }
    }
    arrivals_ok = arrivals_ok.max(arrived.len());

    let most_common = |values: Vec<u64>, default: u64| {
        values
            .iter()
            .copied()
            .max_by_key(|&ms| (values.iter().filter(|&&other| other == ms).count(), ms))
            .unwrap_or(default)
    };
    let same_arrival = durations.len();
    let same_arrival_ms = most_common(durations, DEFAULT_DURATION_MS);
    let constant_rate = rates
        .iter()
        .copied()
        .reduce(|a, b| if (a - b).abs() < f64::EPSILON { a } else { b })
        .unwrap_or(DEFAULT_FLOW_RATE);

    DotStats {
        single,
        periodic,
        violations: violations.len(),
        constant: rates.len(),
        constant_rate,
        same_arrival,
        same_arrival_ms,
        origins_ok,
        origins_total,
        arrivals_ok,
        arrivals_total,
    }
}

pub fn draw(frame: &mut Frame, flow: &mut Graph, header: &str) {
    draw_frame(frame, flow, header, true, &[]);
}

pub fn draw_canvas(frame: &mut Frame, flow: &mut Graph, header: &str, sections: &[SectionReport]) {
    draw_frame(frame, flow, header, true, sections);
}

fn draw_frame(
    frame: &mut Frame,
    flow: &mut Graph,
    header: &str,
    controls: bool,
    sections: &[SectionReport],
) {
    let areas = Layout::vertical([Constraint::Length(HEADER_HEIGHT), Constraint::Min(0)])
        .split(frame.area());
    let (header_area, canvas) = (areas[0], areas[1]);

    let palette = flow.theme.palette();
    frame.render_widget(
        Paragraph::new(header).style(Style::default().fg(palette.subtle).bg(palette.canvas_bg)),
        header_area,
    );
    frame
        .buffer_mut()
        .set_style(canvas, Style::default().bg(palette.canvas_bg));
    frame.render_widget(&mut *flow, canvas);
    draw_sections(frame, flow, canvas, sections);
    if controls {
        frame.render_widget(Controls::new(flow), canvas);
    }
    let (span_x, span_y) = if sections.is_empty() {
        graph_extent(flow)
    } else {
        sections_extent(sections)
    };
    if !sections.is_empty() {
        let palette = flow.theme.palette();
        for section in sections {
            for (label, members) in &section.containers {
                draw_container(frame, flow, canvas, label, members, palette.text);
            }
        }
    }
    let overflows = span_x > canvas.width as i32 || span_y > canvas.height as i32;
    if overflows {
        frame.render_widget(MiniMap::new(flow), canvas);
        if sections.is_empty() {
            let hint = format!("canvas {span_x}x{span_y} at 100% · drag to pan");
            let width = hint.chars().count() as u16;
            if canvas.width > width + 2 {
                let area = Rect::new(canvas.x + canvas.width - width - 1, canvas.y, width, 1);
                frame.render_widget(
                    Paragraph::new(hint)
                        .style(Style::default().fg(palette.subtle).bg(palette.canvas_bg))
                        .alignment(Alignment::Right),
                    area,
                );
            }
        }
    }
}

fn draw_sections(frame: &mut Frame, flow: &Graph, canvas: Rect, sections: &[SectionReport]) {
    let palette = flow.theme.palette();
    let background = Style::default().bg(palette.canvas_bg);
    for section in sections {
        if let Some(rule) = section.rule {
            let mut line = String::new();
            for _ in 0..section.rule_width.max(section.width).max(1) {
                line.push('─');
            }
            put_world_text(
                frame,
                flow,
                canvas,
                section.header.0,
                rule,
                &line,
                background.fg(palette.subtle),
            );
        }
        put_world_text(
            frame,
            flow,
            canvas,
            section.header.0,
            section.header.1,
            &section.title,
            background.fg(palette.text),
        );
        for (row, line) in section.description_lines.iter().enumerate() {
            put_world_text(
                frame,
                flow,
                canvas,
                section.header.0,
                section.header.1 + 1 + row as i32,
                line,
                background.fg(palette.subtle),
            );
        }
    }
    draw_double_borders(frame, flow, canvas, sections, palette.text);
}

fn draw_container(
    frame: &mut Frame,
    flow: &Graph,
    canvas: Rect,
    label: &str,
    members: &[(String, String)],
    color: Color,
) {
    let ids: Vec<&str> = members.iter().map(|(id, _)| id.as_str()).collect();
    let mut rect: Option<(i32, i32, i32, i32)> = None;
    for node in flow.nodes() {
        if !ids.contains(&node.id.as_str()) {
            continue;
        }
        let (x, y, w, h) = node_rect(node);
        let (x1, y1) = (x + w - 1, y + h - 1);
        rect = Some(match rect {
            None => (x, y, x1, y1),
            Some((ax, ay, bx, by)) => (ax.min(x), ay.min(y), bx.max(x1), by.max(y1)),
        });
    }
    let Some((x0, y0, x1, y1)) = rect else {
        return;
    };
    let (bx0, by0, bx1, by1) = (x0 - 1, y0 - 1, x1 + 1, y1 + 1);
    if bx1 - bx0 < 4 || by1 - by0 < 3 {
        return;
    }
    let style = Style::default().bg(flow.theme.palette().canvas_bg).fg(color);

    let is_route = |ch: char| {
        matches!(
            ch,
            '\u{2500}' | '\u{2502}' | '\u{250c}' | '\u{2510}' | '\u{2514}' | '\u{2518}'
                | '\u{251c}' | '\u{2524}' | '\u{252c}' | '\u{2534}' | '\u{253c}'
                | '\u{25b6}' | '\u{25c0}' | '\u{25b2}' | '\u{25bc}'
        )
    };
    let peek = |frame: &mut Frame, x: i32, y: i32| -> Option<char> {
        let (tx, ty) = flow.world_to_terminal(Position::new(x as f64, y as f64));
        if tx < canvas.x as i32
            || ty < canvas.y as i32
            || tx >= (canvas.x + canvas.width) as i32
            || ty >= (canvas.y + canvas.height) as i32
        {
            return None;
        }
        Some(
            frame.buffer_mut()[(tx as u16, ty as u16)]
                .symbol()
                .chars()
                .next()
                .unwrap_or(' '),
        )
    };
    let put = |frame: &mut Frame, x: i32, y: i32, ch: char| {
        let (tx, ty) = flow.world_to_terminal(Position::new(x as f64, y as f64));
        if tx < canvas.x as i32
            || ty < canvas.y as i32
            || tx >= (canvas.x + canvas.width) as i32
            || ty >= (canvas.y + canvas.height) as i32
        {
            return;
        }
        frame.buffer_mut()[(tx as u16, ty as u16)]
            .set_char(ch)
            .set_style(style);
    };

    let crossed_top: Vec<bool> = (bx0..=bx1)
        .map(|cx| peek(frame, cx, by0).map(is_route).unwrap_or(false))
        .collect();

    for (i, cx) in (bx0..=bx1).enumerate() {
        let crossed = crossed_top[i];
        if !crossed || cx == bx0 || cx == bx1 {
            let top = if cx == bx0 {
                '\u{2554}'
            } else if cx == bx1 {
                '\u{2557}'
            } else {
                '\u{2550}'
            };
            put(frame, cx, by0, top);
        }
        let crossed_bottom = peek(frame, cx, by1).map(is_route).unwrap_or(false);
        if !crossed_bottom || cx == bx0 || cx == bx1 {
            let bottom = if cx == bx0 {
                '\u{255a}'
            } else if cx == bx1 {
                '\u{255d}'
            } else {
                '\u{2550}'
            };
            put(frame, cx, by1, bottom);
        }
    }
    for cy in (by0 + 1)..by1 {
        if !peek(frame, bx0, cy).map(is_route).unwrap_or(false) {
            put(frame, bx0, cy, '\u{2551}');
        }
        if !peek(frame, bx1, cy).map(is_route).unwrap_or(false) {
            put(frame, bx1, cy, '\u{2551}');
        }
    }

    let width = label.chars().count() as i32;
    if width + 4 < (bx1 - bx0) {
        let mut best = (bx0 + 1, 0i32);
        let mut run_start = bx0 + 1;
        let mut run_len = 0i32;
        for cx in (bx0 + 1)..bx1 {
            let idx = (cx - bx0) as usize;
            if !crossed_top[idx] {
                if run_len == 0 {
                    run_start = cx;
                }
                run_len += 1;
                if run_len > best.1 {
                    best = (run_start, run_len);
                }
            } else {
                run_len = 0;
            }
        }
        let (s, len) = best;
        let anchor = if len >= width {
            s + (len - width) / 2
        } else {
            bx0 + 2
        };
        for (offset, ch) in label.chars().enumerate() {
            put(frame, anchor + offset as i32, by0, ch);
        }
    }
}

fn draw_double_borders(
    frame: &mut Frame,
    flow: &Graph,
    canvas: Rect,
    sections: &[SectionReport],
    color: Color,
) {
    let focus: Vec<&str> = sections
        .iter()
        .flat_map(|section| section.focus.iter().map(String::as_str))
        .collect();
    if focus.is_empty() {
        return;
    }
    let style = Style::default().bg(flow.theme.palette().canvas_bg).fg(color);
    for node in flow.nodes() {
        if !focus.contains(&node.id.as_str()) {
            continue;
        }
        let (x0, y0, w, h) = node_rect(node);
        if w < 2 || h < 2 {
            continue;
        }
        let x1 = x0 + w - 1;
        let y1 = y0 + h - 1;
        for (glyph, cx, cy) in [('╔', x0, y0), ('╗', x1, y0), ('╚', x0, y1), ('╝', x1, y1)] {
            put_world_text(frame, flow, canvas, cx, cy, &glyph.to_string(), style);
        }
        let mut across = String::new();
        for _ in 1..w - 1 {
            across.push('═');
        }
        for row in [y0, y1] {
            put_world_text(frame, flow, canvas, x0 + 1, row, &across, style);
        }
        for row in (y0 + 1)..y1 {
            put_world_text(frame, flow, canvas, x0, row, "║", style);
            put_world_text(frame, flow, canvas, x1, row, "║", style);
        }
    }
}

fn put_world_text(
    frame: &mut Frame,
    flow: &Graph,
    canvas: Rect,
    x: i32,
    y: i32,
    text: &str,
    style: Style,
) {
    let (column, row) = flow.world_to_terminal(Position::new(x as f64, y as f64));
    if row < canvas.y as i32 || row >= (canvas.y + canvas.height) as i32 {
        return;
    }
    for (cell_x, ch) in (column..).zip(text.chars()) {
        if cell_x >= canvas.x as i32 && cell_x < (canvas.x + canvas.width) as i32 {
            frame.buffer_mut()[(cell_x as u16, row as u16)]
                .set_char(ch)
                .set_style(style);
        }
    }
}

#[cfg(test)]
mod tests {
    use super::*;

    fn spec(text: &str) -> Spec {
        Spec::from_json(text).expect("spec should parse")
    }

    #[test]
    fn minimal_spec_gets_the_defaults() {
        let s = spec(r#"{"edges":[{"from":"a","to":"b"}]}"#);
        assert_eq!(s.direction, Direction::TopToBottom);
        assert_eq!(s.theme, ThemeKind::Gruvbox);
        assert!(s.nodes.is_empty());
        assert_eq!(s.edges.len(), 1);
        assert_eq!(s.flow_count(), 0);
    }

    #[test]
    fn explicit_direction_and_theme_are_kept() {
        let s = spec(
            r#"{"direction":"lr","theme":"light",
                "edges":[{"from":"a","to":"b","label":"x"}]}"#,
        );
        assert_eq!(s.direction, Direction::LeftToRight);
        assert_eq!(s.theme, ThemeKind::Light);
        assert_eq!(s.edges[0].label.as_deref(), Some("x"));
    }

    #[test]
    fn node_label_defaults_to_id() {
        let s = spec(
            r#"{"nodes":[{"id":"a"},{"id":"b","label":"Bee"}],
                "edges":[{"from":"a","to":"b"}]}"#,
        );
        assert_eq!(s.nodes[0].label, None);
        assert_eq!(s.nodes[1].label.as_deref(), Some("Bee"));
    }

    #[test]
    fn flow_accepts_a_flag_or_a_speed() {
        let s = spec(
            r#"{"edges":[{"from":"a","to":"b","flow":true},
                         {"from":"b","to":"c","flow":2.5},
                         {"from":"c","to":"d","flow":false},
                         {"from":"d","to":"e"}]}"#,
        );
        assert_eq!(s.edges[0].flow_rate(), Some(DEFAULT_FLOW_RATE));
        assert_eq!(DEFAULT_FLOW_RATE, 0.5, "the constant default rate");
        assert_eq!(s.edges[1].flow_rate(), Some(2.5));
        assert_eq!(s.edges[2].flow_rate(), None);
        assert_eq!(s.edges[3].flow_rate(), None);
        assert_eq!(s.flow_count(), 2);
        assert_eq!(
            s.edges[0].timing(),
            Timing::Constant(DEFAULT_FLOW_RATE),
            "flow: true is the constant mode"
        );
        assert_eq!(s.edges[1].timing(), Timing::Constant(2.5));
    }

    #[test]
    fn flow_rejects_zero_and_negative_speeds() {
        let err = Spec::from_json(r#"{"edges":[{"from":"a","to":"b","flow":0}]}"#).unwrap_err();
        assert!(format!("{err:#}").contains("flow"), "got: {err:#}");

        let err = Spec::from_json(r#"{"edges":[{"from":"a","to":"b","flow":-1.5}]}"#).unwrap_err();
        assert!(format!("{err:#}").contains("flow"), "got: {err:#}");
    }

    #[test]
    fn a_label_slot_needs_a_label_and_is_parsed_as_a_request() {
        let s = spec(
            r#"{"edges":[{"from":"a","to":"b","label":"wide label","label_slot":true},
                                  {"from":"b","to":"c","label":"plain"},
                                  {"from":"c","to":"d"}]}"#,
        );
        assert!(s.edges[0].wants_label_slot());
        assert!(!s.edges[1].wants_label_slot(), "absent is the default");
        assert!(!s.edges[2].wants_label_slot());

        let err = Spec::from_json(r#"{"edges":[{"from":"a","to":"b","label_slot":true}]}"#)
            .expect_err("a slot needs a label");
        let message = format!("{err:#}");
        assert!(message.contains("label_slot"), "got: {message}");
    }

    #[test]
    fn duration_ms_must_be_a_positive_whole_number() {
        let cases = [
            r#"{"edges":[{"from":"a","to":"b","flow":true,"duration_ms":0}]}"#,
            r#"{"edges":[{"from":"a","to":"b","flow":true,"duration_ms":-200}]}"#,
            r#"{"edges":[{"from":"a","to":"b","flow":true,"duration_ms":600.5}]}"#,
            r#"{"edges":[{"from":"a","to":"b","flow":true,"duration_ms":"600"}]}"#,
            r#"{"edges":[{"from":"a","to":"b","flow":0.5,"duration_ms":600}]}"#,
            r#"{"edges":[{"from":"a","to":"b","flow":false,"duration_ms":600}]}"#,
        ];
        for json in cases {
            let err = Spec::from_json(json).expect_err(&format!("must reject: {json}"));
            let message = format!("{err:#}");
            assert!(
                message.contains("duration_ms"),
                "message {message:?} does not name the field for {json}"
            );
        }
    }

    #[test]
    fn flow_true_is_constant_and_same_arrival_is_the_opt_in() {
        let err =
            Spec::from_json(r#"{"edges":[{"from":"a","to":"b","duration_ms":750}]}"#).unwrap_err();
        assert!(
            format!("{err:#}").contains("duration_ms"),
            "a bare duration_ms must be rejected by name: {err:#}"
        );
        let s = spec(
            r#"{"edges":[{"from":"a","to":"b","flow":true},
                         {"from":"b","to":"c"},
                         {"from":"c","to":"d","flow":true,"timing":"same-arrival","duration_ms":750},
                         {"from":"d","to":"e","flow":2}]}"#,
        );
        assert_eq!(s.edges[0].timing(), Timing::Constant(DEFAULT_FLOW_RATE));
        assert_eq!(s.edges[0].duration_ms(), DEFAULT_DURATION_MS);
        assert_eq!(s.edges[1].timing(), Timing::Static);
        assert_eq!(
            s.edges[2].timing(),
            Timing::SameArrival { duration_ms: 750 },
            "same-arrival plus duration_ms animates on the shared clock"
        );
        assert_eq!(s.edges[3].timing(), Timing::Constant(2.0));
        assert_eq!(s.edges[3].flow_rate(), Some(2.0));
        assert_eq!(s.flow_count(), 3);
        assert_eq!(s.same_arrival_count(), 1);
        assert_eq!(DEFAULT_DURATION_MS, 2000);
        let s = spec(
            r#"{"edges":[{"from":"a","to":"b","flow":true,"timing":"same-arrival",
                          "duration_ms":null}]}"#,
        );
        assert_eq!(
            s.edges[0].timing(),
            Timing::SameArrival {
                duration_ms: DEFAULT_DURATION_MS
            }
        );
    }

    #[test]
    fn unknown_field_is_rejected() {
        let err = Spec::from_json(r#"{"egdes":[{"from":"a","to":"b"}]}"#).unwrap_err();
        assert!(format!("{err:#}").contains("egdes"), "got: {err:#}");

        let err = Spec::from_json(r#"{"edges":[{"from":"a","to":"b","flwo":1}]}"#).unwrap_err();
        assert!(format!("{err:#}").contains("flwo"), "got: {err:#}");
    }

    #[test]
    fn missing_edges_is_rejected() {
        assert!(Spec::from_json(r#"{"nodes":[{"id":"a"}]}"#).is_err());
    }

    #[test]
    fn empty_edge_list_is_rejected() {
        let err = Spec::from_json(r#"{"edges":[]}"#).unwrap_err();
        assert!(err.to_string().contains("edge"), "got: {err:#}");
    }

    #[test]
    fn unknown_direction_and_theme_are_rejected() {
        let err = Spec::from_json(r#"{"direction":"vertical","edges":[{"from":"a","to":"b"}]}"#)
            .unwrap_err();
        assert!(err.to_string().contains("direction"), "got: {err:#}");

        let err =
            Spec::from_json(r#"{"theme":"nord","edges":[{"from":"a","to":"b"}]}"#).unwrap_err();
        assert!(err.to_string().contains("theme"), "got: {err:#}");
    }

    #[test]
    fn duplicate_and_empty_node_ids_are_rejected() {
        let err =
            Spec::from_json(r#"{"nodes":[{"id":"a"},{"id":"a"}],"edges":[{"from":"a","to":"b"}]}"#)
                .unwrap_err();
        assert!(format!("{err:#}").contains("duplicate"), "got: {err:#}");

        let err = Spec::from_json(r#"{"nodes":[{"id":" "}],"edges":[{"from":"a","to":"b"}]}"#)
            .unwrap_err();
        assert!(format!("{err:#}").contains("empty"), "got: {err:#}");
    }

    #[test]
    fn empty_edge_endpoint_is_rejected() {
        let err = Spec::from_json(r#"{"edges":[{"from":"","to":"b"}]}"#).unwrap_err();
        assert!(format!("{err:#}").contains("empty"), "got: {err:#}");
    }

    #[test]
    fn build_flow_creates_declared_and_implicit_nodes() {
        let s = spec(
            r#"{"nodes":[{"id":"serve","label":"Serving shard"}],
                "edges":[{"from":"ingest","to":"serve"}]}"#,
        );
        let flow = build_flow(&s).expect("flow should build");
        let mut ids: Vec<String> = flow.nodes().map(|node| node.id.clone()).collect();
        ids.sort();
        assert_eq!(ids, vec!["ingest".to_string(), "serve".to_string()]);
    }

    #[test]
    fn build_flow_marks_flow_edges_animated() {
        let s = spec(
            r#"{"edges":[{"from":"a","to":"b","flow":3},
                         {"from":"b","to":"c"}]}"#,
        );
        let flow = build_flow(&s).expect("flow should build");
        let edges = flow.edges();
        assert!(edges[0].animated, "flow edge must be animated");
        assert!(!edges[1].animated, "static edge must not be animated");
    }

    #[test]
    fn gruvbox_theme_overrides_every_palette_slot() {
        let base = Theme::Dark.palette();
        let gruvbox = gruvbox_theme().palette();
        assert_ne!(base.canvas_bg, gruvbox.canvas_bg);
        assert_ne!(base.surface, gruvbox.surface);
        assert_ne!(base.muted, gruvbox.muted);
        assert_ne!(base.subtle, gruvbox.subtle);
        assert_ne!(base.accent, gruvbox.accent);
        assert_ne!(base.text, gruvbox.text);
        assert_ne!(base.success, gruvbox.success);
        assert_ne!(base.error, gruvbox.error);
    }

    #[test]
    fn gruvbox_node_fill_matches_the_canvas() {
        let palette = gruvbox_theme().palette();
        assert_eq!(
            palette.surface, palette.canvas_bg,
            "node boxes must share the canvas background"
        );
    }

    const TWO_DIAGRAMS: &str = r#"{
      "theme": "gruvbox",
      "direction": "tb",
      "diagrams": [
        {
          "id": "v1",
          "title": "Worker planes",
          "description": "which plane each process runs in",
          "direction": "lr",
          "nodes": [
            {"id":"api","label":"API","group":"worker-plane"},
            {"id":"w","label":"Worker","group":"worker-plane"}
          ],
          "edges": [{"from":"api","to":"w","flow":true,"dots":1}]
        },
        {
          "id": "v2",
          "title": "Runtime seam",
          "description": "dispatch and the store write",
          "nodes": [
            {"id":"api","label":"API","group":"worker-plane"},
            {"id":"store","label":"Store","group":"storage"}
          ],
          "edges": [{"from":"api","to":"store"}]
        }
      ]
    }"#;

    #[test]
    fn canvas_spec_parses_its_diagrams_titles_and_descriptions() {
        let s = spec(TWO_DIAGRAMS);
        assert!(s.is_canvas());
        assert_eq!(s.graph_count(), 2);
        assert_eq!(s.edge_count(), 2);
        assert_eq!(s.flow_count(), 1);
        assert!(s.nodes.is_empty(), "a canvas owns no top-level nodes");
        assert_eq!(s.diagrams[0].id, "v1");
        assert_eq!(s.diagrams[0].title, "Worker planes");
        assert_eq!(
            s.diagrams[0].description.as_deref(),
            Some("which plane each process runs in")
        );
        assert_eq!(
            s.diagrams[0].graph.direction,
            Direction::LeftToRight,
            "a diagram may override the canvas direction"
        );
        assert_eq!(
            s.diagrams[1].graph.direction,
            Direction::TopToBottom,
            "a diagram without a direction inherits the canvas one"
        );
        assert_eq!(
            s.diagrams[1].graph.theme,
            ThemeKind::Gruvbox,
            "a diagram inherits the canvas theme"
        );
        let dark = spec(
            r#"{"theme":"dark","diagrams":[{"id":"v","title":"t",
                 "edges":[{"from":"a","to":"b"}]}]}"#,
        );
        assert_eq!(dark.theme, ThemeKind::Dark);
        assert_eq!(dark.diagrams[0].graph.theme, ThemeKind::Dark);
        assert_eq!(dark.diagrams[0].graph.direction, Direction::TopToBottom);
        assert_eq!(
            s.groups(),
            vec![("worker-plane".to_string(), 3), ("storage".to_string(), 1)]
        );
    }

    #[test]
    fn single_graph_form_stays_a_single_graph() {
        let s = spec(r#"{"nodes":[{"id":"a","group":"g"}],"edges":[{"from":"a","to":"b"}]}"#);
        assert!(!s.is_canvas());
        assert_eq!(s.graph_count(), 1);
        assert_eq!(s.graphs().len(), 1);
        assert!(s.diagrams.is_empty());
        assert_eq!(s.edge_count(), 1);
    }

    #[test]
    fn a_canvas_rejects_a_mixed_or_malformed_spec() {
        let err = Spec::from_json(
            r#"{"edges":[{"from":"a","to":"b"}],
                "diagrams":[{"id":"v1","title":"t","edges":[{"from":"a","to":"b"}]}]}"#,
        )
        .expect_err("edges and diagrams are exclusive");
        assert!(format!("{err:#}").contains("diagrams"), "got: {err:#}");

        let err = Spec::from_json(
            r#"{"nodes":[{"id":"a"}],
                "diagrams":[{"id":"v1","title":"t","edges":[{"from":"a","to":"b"}]}]}"#,
        )
        .expect_err("top-level nodes are not part of the canvas form");
        assert!(format!("{err:#}").contains("diagram"), "got: {err:#}");

        let err = Spec::from_json(r#"{"diagrams":[]}"#).expect_err("an empty canvas");
        assert!(format!("{err:#}").contains("diagram"), "got: {err:#}");

        let cases = [
            r#"{"diagrams":[{"id":"v","title":"a","edges":[{"from":"a","to":"b"}]},
                            {"id":"v","title":"b","edges":[{"from":"c","to":"d"}]}]}"#,
            r#"{"diagrams":[{"id":"v","title":" ","edges":[{"from":"a","to":"b"}]}]}"#,
            r#"{"diagrams":[{"id":"v","title":"t","description":" ",
                             "edges":[{"from":"a","to":"b"}]}]}"#,
            r#"{"diagrams":[{"id":"v","title":"t","description":"one\ntwo",
                             "edges":[{"from":"a","to":"b"}]}]}"#,
            r#"{"diagrams":[{"id":"v","title":"t","edges":[]}]}"#,
        ];
        for json in cases {
            let err = Spec::from_json(json).expect_err(&format!("must reject: {json}"));
            let message = format!("{err:#}");
            assert!(
                message.contains("diagram") || message.contains("edge"),
                "message {message:?} names neither the diagram nor the edge for {json}"
            );
        }
    }

    #[test]
    fn a_diagram_fault_names_its_diagram() {
        let err = Spec::from_json(
            r#"{"diagrams":[
                 {"id":"first","title":"ok","edges":[{"from":"a","to":"b"}]},
                 {"id":"second","title":"ok","edges":[{"from":"a","to":"b","flow":0}]}
               ]}"#,
        )
        .expect_err("a zero flow rate is refused");
        let message = format!("{err:#}");
        assert!(
            message.contains("second") && message.contains("flow"),
            "the message must name the offending diagram: {message}"
        );
    }

    const HUE_A: Color = Color::Rgb(200, 120, 60);
    const HUE_B: Color = Color::Rgb(90, 160, 200);
    const HUE_C: Color = Color::Rgb(150, 190, 100);
    const HUE_D: Color = Color::Rgb(190, 110, 160);

    #[test]
    fn dots_take_the_end_with_the_fewer_hue_conflicts() {
        let fan_out = dot_hue_plan(&[
            (Some(HUE_A), Some(HUE_B)),
            (Some(HUE_A), Some(HUE_C)),
            (Some(HUE_A), Some(HUE_D)),
        ]);
        assert_eq!(
            fan_out.source_conflicts, 3,
            "the source end collides twice over"
        );
        assert_eq!(fan_out.destination_conflicts, 0);
        assert_eq!(fan_out.conflicts, 0);
        assert_eq!(
            fan_out.ends,
            vec![DotEnd::Destination; 3],
            "a fan-out colors by destination"
        );
        assert_eq!(fan_out.colors, vec![Some(HUE_B), Some(HUE_C), Some(HUE_D)]);

        let convergence = dot_hue_plan(&[
            (Some(HUE_B), Some(HUE_A)),
            (Some(HUE_C), Some(HUE_A)),
            (Some(HUE_D), Some(HUE_A)),
        ]);
        assert_eq!(convergence.source_conflicts, 0);
        assert_eq!(convergence.destination_conflicts, 3);
        assert_eq!(convergence.ends, vec![DotEnd::Source; 3]);
        assert_eq!(
            convergence.colors,
            vec![Some(HUE_B), Some(HUE_C), Some(HUE_D)]
        );
    }

    #[test]
    fn a_shared_dot_hue_is_repaired_to_a_free_one() {
        let plan = dot_hue_plan(&[
            (Some(HUE_A), Some(HUE_B)),
            (Some(HUE_A), Some(HUE_B)),
            (Some(HUE_C), Some(HUE_A)),
        ]);
        assert_eq!(plan.source_conflicts, 1);
        assert_eq!(plan.destination_conflicts, 1);
        assert_eq!(plan.conflicts, 0, "the repair pass removed the shared hue");
        assert_eq!(plan.colors, vec![Some(HUE_B), Some(HUE_A), Some(HUE_C)]);
        assert_eq!(
            plan.ends,
            vec![DotEnd::Destination, DotEnd::Source, DotEnd::Source]
        );
    }

    #[test]
    fn an_uncolored_end_keeps_the_accent() {
        let plan = dot_hue_plan(&[(None, None)]);
        assert_eq!(plan.colors, vec![None]);
        assert_eq!(plan.conflicts, 0, "the accent is chrome, not a hue claim");
    }
}
