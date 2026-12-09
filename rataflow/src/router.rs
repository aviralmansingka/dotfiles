use std::cmp::Reverse;
use std::collections::{BinaryHeap, HashMap, HashSet};

use rataflow::HandlePosition;

#[derive(Debug, Clone, Copy, Default, PartialEq, Eq, Hash)]
pub enum Side {
    #[default]
    Top,
    Right,
    Bottom,
    Left,
}

impl Side {
    fn dir(self) -> usize {
        match self {
            Side::Top => 0,
            Side::Right => 1,
            Side::Bottom => 2,
            Side::Left => 3,
        }
    }

    pub fn handle(self) -> HandlePosition {
        match self {
            Side::Top => HandlePosition::Top,
            Side::Right => HandlePosition::Right,
            Side::Bottom => HandlePosition::Bottom,
            Side::Left => HandlePosition::Left,
        }
    }

    fn horizontal(self) -> bool {
        matches!(self, Side::Top | Side::Bottom)
    }
}

#[derive(Debug, Clone)]
pub struct NodeBox {
    pub id: String,
    pub x: i32,
    pub y: i32,
    pub w: i32,
    pub h: i32,
    pub layer: usize,
}

impl NodeBox {
    fn contains(&self, x: i32, y: i32) -> bool {
        x >= self.x && x < self.x + self.w && y >= self.y && y < self.y + self.h
    }

    fn center(&self) -> (i32, i32) {
        (self.x + self.w / 2, self.y + self.h / 2)
    }
}

#[derive(Debug, Clone, Copy, PartialEq, Eq)]
pub enum Role {
    Edge,
    Corridor { trunk: usize },
    Spur { trunk: usize, slot: usize },
}

impl Role {
    fn is_spur(self) -> bool {
        matches!(self, Role::Spur { .. })
    }
}

#[derive(Debug, Clone, Copy, PartialEq, Eq)]
pub struct LabelSlot {
    pub anchor: (i32, i32),
    pub width: i32,
}

impl LabelSlot {
    pub fn cells(&self) -> Vec<(i32, i32)> {
        let len = self.width.max(1);
        let lo = self.anchor.0 - len / 2;
        (lo..lo + len).map(|x| (x, self.anchor.1)).collect()
    }
}

#[derive(Debug, Clone)]
pub struct EdgeSpec {
    pub from: usize,
    pub to: usize,
    pub label: Option<String>,
    pub label_slot: Option<LabelSlot>,
    pub role: Role,
}

impl EdgeSpec {
    pub fn new(from: usize, to: usize) -> Self {
        Self {
            from,
            to,
            label: None,
            label_slot: None,
            role: Role::Edge,
        }
    }

    pub fn with_label_slot(mut self, slot: LabelSlot) -> Self {
        self.label_slot = Some(slot);
        self
    }

    pub fn with_label(mut self, label: impl Into<String>) -> Self {
        self.label = Some(label.into());
        self
    }

    pub fn with_role(mut self, role: Role) -> Self {
        self.role = role;
        self
    }
}

#[derive(Debug, Clone, Default)]
pub struct Planned {
    pub points: Vec<(i32, i32)>,
    pub src: Side,
    pub tgt: Side,
    pub label: Option<(i32, i32)>,
    pub junctions: Vec<(i32, i32)>,
    pub dot_cells: Vec<(i32, i32)>,
    pub detached_src: bool,
    pub label_leader: Vec<(i32, i32)>,
}

#[derive(Debug, Clone, Default, PartialEq, Eq)]
pub struct TrunkRoute {
    pub corridor: Option<usize>,
    pub spurs: Vec<usize>,
    pub junctions: Vec<(i32, i32)>,
}

#[derive(Debug, Clone, Default)]
pub struct Plan {
    pub routes: Vec<Option<Planned>>,
    pub shared_run: usize,
    pub labels_skipped: usize,
    pub labels_placed: usize,
    pub labels_total: usize,
    pub labels_on_route: usize,
    pub skipped_labels: Vec<(usize, String)>,
    pub unrouted: Vec<usize>,
    pub extent: (i32, i32),
    pub crossings: usize,
    pub touching_bends: usize,
    pub labels_ambiguous: usize,
    pub labels_leadered: usize,
    pub ambiguous_labels: Vec<(usize, String)>,
    pub passes_near_unrelated_node: usize,
    pub near_misses: Vec<NearMiss>,
    pub trunks: Vec<TrunkRoute>,
    pub junctions: Vec<(i32, i32)>,
}

#[derive(Debug, Clone, PartialEq, Eq)]
pub struct NearMiss {
    pub route: usize,
    pub diagram: Option<String>,
    pub node: String,
    pub ring: i32,
    pub bus: bool,
    pub cells: usize,
    pub site: (i32, i32),
}

impl NearMiss {
    pub fn line(&self) -> String {
        let diagram = self
            .diagram
            .as_deref()
            .map(|diagram| format!("{diagram}:"))
            .unwrap_or_default();
        format!(
            "near-miss: route {diagram}e{} passes {} cell(s) at ring {} of node '{}' (nearest cell {},{})",
            self.route, self.cells, self.ring, self.node, self.site.0, self.site.1
        )
    }
}

const DIRS: [(i32, i32); 4] = [(0, -1), (1, 0), (0, 1), (-1, 0)];

const NOBODY: usize = usize::MAX;

pub fn ring_of(node: &NodeBox, x: i32, y: i32) -> i32 {
    let dx = if x < node.x {
        node.x - x
    } else if x > node.x + node.w - 1 {
        x - (node.x + node.w - 1)
    } else {
        0
    };
    let dy = if y < node.y {
        node.y - y
    } else if y > node.y + node.h - 1 {
        y - (node.y + node.h - 1)
    } else {
        0
    };
    dx.max(dy)
}

#[derive(Debug, Clone, Copy)]
struct NearBox {
    node: usize,
    ring: i32,
    dx: i32,
    dy: i32,
}

impl NearBox {
    fn runs_along(&self, dir: usize) -> bool {
        let horizontal = !dir.is_multiple_of(2);
        if horizontal { self.dy != 0 } else { self.dx != 0 }
    }
}

fn box_offset(node: &NodeBox, x: i32, y: i32) -> (i32, i32) {
    let dx = if x < node.x {
        node.x - x
    } else if x > node.x + node.w - 1 {
        x - (node.x + node.w - 1)
    } else {
        0
    };
    let dy = if y < node.y {
        node.y - y
    } else if y > node.y + node.h - 1 {
        y - (node.y + node.h - 1)
    } else {
        0
    };
    (dx, dy)
}

fn edge_forward(src: &NodeBox, tgt: &NodeBox, axis: FlowAxis) -> bool {
    match axis {
        FlowAxis::TopToBottom => tgt.y > src.y,
        FlowAxis::LeftToRight => tgt.x > src.x,
    }
}

fn edge_backward(src: &NodeBox, tgt: &NodeBox, axis: FlowAxis) -> bool {
    match axis {
        FlowAxis::TopToBottom => tgt.y < src.y,
        FlowAxis::LeftToRight => tgt.x < src.x,
    }
}

const U_BIT: u8 = 1;
const R_BIT: u8 = 2;
const D_BIT: u8 = 4;
const L_BIT: u8 = 8;

const STEP_COST: i64 = 10;
const TURN_COST: i64 = 8;
const CROSSING_COST: i64 = 150;
const ADJACENT_COST: i64 = 14;
const HUG_COST: i64 = 6;
const AGAINST_FLOW_COST: i64 = 90;

pub const NEAR_NODE_MARGIN: i32 = 2;

const NEAR_NODE_COST: i64 = 12;

const NEAR_BAND_COST: i64 = 8;

const LANE_DRIFT_COST: i64 = 3;

const NEAR_RANKS: usize = 1;

#[derive(Debug, Clone, Copy, PartialEq, Eq)]
pub enum FlowAxis {
    TopToBottom,
    LeftToRight,
}

pub fn plan(nodes: &[NodeBox], edges: &[EdgeSpec], axis: FlowAxis) -> Plan {
    let declared: HashMap<usize, LabelSlot> = edges
        .iter()
        .enumerate()
        .filter_map(|(index, edge)| edge.label_slot.map(|slot| (index, slot)))
        .collect();
    let mut slots = declared;
    let mut plan = routed_passes(nodes, edges, axis, &slots);
    for _ in 0..LABEL_REFINEMENT_ROUNDS {
        let wanted = synthesized_slots(edges, &plan, &slots);
        if wanted.is_empty() {
            break;
        }
        let mut next = slots.clone();
        next.extend(wanted);
        let candidate = routed_passes(nodes, edges, axis, &next);
        if ownership_score(&candidate) >= ownership_score(&plan) {
            break;
        }
        slots = next;
        plan = candidate;
    }
    plan
}

const LABEL_REFINEMENT_ROUNDS: usize = 2;

fn ownership_score(plan: &Plan) -> (usize, usize, usize) {
    (
        plan.unrouted.len(),
        plan.labels_ambiguous + plan.labels_skipped + plan.labels_on_route,
        plan.labels_leadered,
    )
}

fn synthesized_slots(
    edges: &[EdgeSpec],
    plan: &Plan,
    slots: &HashMap<usize, LabelSlot>,
) -> HashMap<usize, LabelSlot> {
    let mut out: HashMap<usize, LabelSlot> = HashMap::new();
    for &(index, _) in &plan.ambiguous_labels {
        let Some(label) = edges[index].label.as_deref() else {
            continue;
        };
        let Some(anchor) = plan.routes[index].as_ref().and_then(|route| route.label) else {
            continue;
        };
        if slots.get(&index).is_some_and(|slot| slot.anchor == anchor) {
            continue;
        }
        out.insert(
            index,
            LabelSlot {
                anchor,
                width: label.chars().count() as i32,
            },
        );
    }
    out
}

fn routed_passes(
    nodes: &[NodeBox],
    edges: &[EdgeSpec],
    axis: FlowAxis,
    slots: &HashMap<usize, LabelSlot>,
) -> Plan {
    let plan = drop_loop(nodes, edges, axis, slots, true);
    if plan.unrouted.is_empty() {
        return plan;
    }
    let relaxed = drop_loop(nodes, edges, axis, slots, false);
    if relaxed.unrouted.len() < plan.unrouted.len() {
        relaxed
    } else {
        plan
    }
}

fn drop_loop(
    nodes: &[NodeBox],
    edges: &[EdgeSpec],
    axis: FlowAxis,
    slots: &HashMap<usize, LabelSlot>,
    price_near: bool,
) -> Plan {
    let mut slots = slots.clone();
    let mut plan = best_pass(nodes, edges, axis, &slots, price_near);
    while !plan.unrouted.is_empty() && !slots.is_empty() {
        let blocked = obstructing_slots(nodes, edges, &plan.unrouted, &slots);
        if blocked.is_empty() {
            break;
        }
        for index in blocked {
            slots.remove(&index);
        }
        plan = best_pass(nodes, edges, axis, &slots, price_near);
    }
    plan
}

fn best_pass(
    nodes: &[NodeBox],
    edges: &[EdgeSpec],
    axis: FlowAxis,
    slots: &HashMap<usize, LabelSlot>,
    price_near: bool,
) -> Plan {
    let plain = plan_with_slots(nodes, edges, axis, slots, false, price_near);
    if plain.unrouted.is_empty() && plain.crossings == 0 {
        return plain;
    }
    let laned = plan_with_slots(nodes, edges, axis, slots, true, price_near);
    if (laned.unrouted.len(), laned.crossings) < (plain.unrouted.len(), plain.crossings) {
        laned
    } else {
        plain
    }
}

fn obstructing_slots(
    nodes: &[NodeBox],
    edges: &[EdgeSpec],
    unrouted: &[usize],
    slots: &HashMap<usize, LabelSlot>,
) -> Vec<usize> {
    let mut drop: Vec<usize> = Vec::new();
    for &index in unrouted {
        let (from, to) = (&nodes[edges[index].from], &nodes[edges[index].to]);
        let lo_x = from.x.min(to.x) - 1;
        let hi_x = (from.x + from.w).max(to.x + to.w) + 1;
        let lo_y = from.y.min(to.y) - 1;
        let hi_y = (from.y + from.h).max(to.y + to.h) + 1;
        for (&owner, slot) in slots.iter() {
            if owner == index {
                continue;
            }
            let inside = slot
                .cells()
                .iter()
                .any(|&(x, y)| x >= lo_x && x <= hi_x && y >= lo_y && y <= hi_y);
            if inside && !drop.contains(&owner) {
                drop.push(owner);
            }
        }
    }
    if drop.is_empty() {
        for &index in unrouted {
            if slots.contains_key(&index) && !drop.contains(&index) {
                drop.push(index);
            }
        }
    }
    drop
}

fn plan_with_slots(
    nodes: &[NodeBox],
    edges: &[EdgeSpec],
    axis: FlowAxis,
    slots: &HashMap<usize, LabelSlot>,
    give_lanes: bool,
    price_near: bool,
) -> Plan {
    if nodes.is_empty() {
        return Plan::default();
    }
    let mut grid = Grid::new(nodes, edges.len() as i32 + 3);
    grid.price_near = price_near;
    let (ports, mut used) = assign_ports(nodes, edges, axis);
    let fans = fan_groups(nodes, edges, axis);
    let lanes = if give_lanes {
        fan_lanes(nodes, edges, &ports, axis, &fans)
    } else {
        HashMap::new()
    };

    for (&index, slot) in slots {
        reserve_label_slot(&mut grid, index, slot);
    }
    for (index, edge) in edges.iter().enumerate() {
        if edge.role.is_spur() {
            continue;
        }
        let (src, tgt) = sides_for(&nodes[edge.from], &nodes[edge.to], axis);
        for (port, side) in [(ports[index].0, src), (ports[index].1, tgt)] {
            reserve_stem(&mut grid, port, side, index);
        }
    }

    let mut routes: Vec<Option<Planned>> = vec![None; edges.len()];
    let mut unrouted = Vec::new();
    let trunk_count = edges
        .iter()
        .filter_map(|edge| match edge.role {
            Role::Corridor { trunk } | Role::Spur { trunk, .. } => Some(trunk + 1),
            Role::Edge => None,
        })
        .max()
        .unwrap_or(0);
    let mut trunks = vec![TrunkRoute::default(); trunk_count];

    let mut corridors: Vec<usize> = (0..edges.len())
        .filter(|&index| matches!(edges[index].role, Role::Corridor { .. }))
        .collect();
    corridors.sort_by_key(|&index| match edges[index].role {
        Role::Corridor { trunk } => trunk,
        _ => usize::MAX,
    });
    for index in corridors {
        let edge = &edges[index];
        let (src, tgt) = sides_for(&nodes[edge.from], &nodes[edge.to], axis);
        match route_edge(
            &mut grid,
            nodes,
            edges,
            ports[index],
            index,
            axis,
            lanes.get(&index).copied(),
        ) {
            Some(points) => {
                grid.claim(&points);
                if let Role::Corridor { trunk } = edge.role {
                    trunks[trunk].corridor = Some(index);
                }
                routes[index] = Some(Planned {
                    points,
                    src,
                    tgt,
                    ..Planned::default()
                });
            }
            None => unrouted.push(index),
        }
    }

    let mut hubbed = vec![false; trunk_count];
    for (trunk, hub) in hubbed.iter_mut().enumerate() {
        let mut spurs: Vec<(usize, usize)> = edges
            .iter()
            .enumerate()
            .filter_map(|(index, edge)| match edge.role {
                Role::Spur { trunk: t, slot } if t == trunk => Some((slot, index)),
                _ => None,
            })
            .collect();
        spurs.sort_unstable();
        let spurs: Vec<usize> = spurs.into_iter().map(|(_, index)| index).collect();
        if spurs.len() <= 2 {
            *hub = try_hub(
                &mut grid,
                nodes,
                edges,
                &spurs,
                axis,
                trunk,
                &mut routes,
                &mut trunks,
                &mut used,
            );
        }
    }

    let spur_base = edges.len() + 1;
    let mut spur_jobs: Vec<SpurJob> = Vec::new();
    for (trunk, trunk_route) in trunks.iter_mut().enumerate() {
        if hubbed[trunk] {
            continue;
        }
        let mut spurs: Vec<(usize, usize)> = edges
            .iter()
            .enumerate()
            .filter_map(|(index, edge)| match edge.role {
                Role::Spur { trunk: t, slot } if t == trunk => Some((slot, index)),
                _ => None,
            })
            .collect();
        if spurs.is_empty() {
            continue;
        }
        spurs.sort_unstable();
        let Some(corridor) = trunk_route.corridor else {
            unrouted.extend(spurs.iter().map(|&(_, index)| index));
            continue;
        };
        let candidates = routes[corridor]
            .as_ref()
            .map(|route| tap_candidates(&route.points))
            .unwrap_or_default();
        for (_, index) in spurs {
            let center = nodes[edges[index].to].center();
            spur_jobs.push(SpurJob {
                index,
                trunk,
                branch: edges[index].to,
                taps: order_taps(&candidates, center),
            });
        }
    }
    let mut held: Vec<Option<(i32, i32)>> = vec![None; spur_jobs.len()];
    for (job_index, job) in spur_jobs.iter().enumerate() {
        if let Some(&(tap, across)) = job.taps.first()
            && grid.tap_ready(tap, job.index)
        {
            let dir = departure(across, tap, nodes[job.branch].center());
            grid.reserve_cell(tap, job.index);
            if let Some(cell) = grid.index(tap.0 + DIRS[dir].0, tap.1 + DIRS[dir].1) {
                grid.reserved[cell].push(job.index);
            }
            held[job_index] = Some(tap);
        }
    }

    let mut order: Vec<usize> = (0..edges.len())
        .filter(|&index| matches!(edges[index].role, Role::Edge))
        .collect();
    order.sort_by_key(|&index| {
        let edge = &edges[index];
        let (s, t) = (&nodes[edge.from], &nodes[edge.to]);
        let tie = match lanes.get(&index) {
            Some(_) => {
                let from = ports[index].0;
                let to = ports[index].1;
                let span = match axis {
                    FlowAxis::TopToBottom => (to.0 - from.0).abs(),
                    FlowAxis::LeftToRight => (to.1 - from.1).abs(),
                };
                -span
            }
            None => t.x,
        };
        (s.layer, t.layer, s.x, tie, index)
    });
    for index in order {
        let (src, tgt) = sides_for(&nodes[edges[index].from], &nodes[edges[index].to], axis);
        match route_edge(
            &mut grid,
            nodes,
            edges,
            ports[index],
            index,
            axis,
            lanes.get(&index).copied(),
        ) {
            Some(points) => {
                grid.claim(&points);
                routes[index] = Some(Planned {
                    points,
                    src,
                    tgt,
                    ..Planned::default()
                });
            }
            None => unrouted.push(index),
        }
    }

    for (job_index, job) in spur_jobs.iter().enumerate() {
        let branch = &nodes[job.branch];
        let mut routed = false;
        'taps: for &(tap, across) in &job.taps {
            if !grid.tap_ready(tap, job.index) {
                continue;
            }
            let preferred = departure(across, tap, branch.center());
            for dir in [preferred, (preferred + 2) % 4] {
                if !grid.step_is_free(tap, dir, job.index) {
                    continue;
                }
                for side in side_order(branch, tap) {
                    let slots = used.get(&(job.branch, side)).copied().unwrap_or_default();
                    let slot = slots.used;
                    let port = port_cell(branch, side, slot as i32, slots.planned as i32);
                    if !valid_port(branch, side, port) {
                        continue;
                    }
                    reserve_stem(&mut grid, port, side, job.index);
                    let arrive = (side.dir() + 2) % 4;
                    let search = Search {
                        against: None,
                        straight_stem: true,
                        lane: None,
                        vertical: false,
                        own: [Some(edges[job.index].from), Some(edges[job.index].to)],
                        price_nodes: true,
                    };
                    let attempt = grid
                        .route(tap, dir, port, arrive, search, job.index)
                        .or_else(|| {
                            grid.route(
                                tap,
                                dir,
                                port,
                                arrive,
                                Search {
                                    straight_stem: false,
                                    ..search
                                },
                                job.index,
                            )
                        });
                    match attempt {
                        Some(points) => {
                            used.insert(
                                (job.branch, side),
                                SlotCount {
                                    planned: slots.planned,
                                    used: slot + 1,
                                },
                            );
                            grid.claim(&points);
                            grid.reserve_route(&points, spur_base + job.index);
                            routes[job.index] = Some(Planned {
                                points,
                                src: side_of(dir),
                                tgt: side,
                                detached_src: true,
                                ..Planned::default()
                            });
                            trunks[job.trunk].spurs.push(job.index);
                            trunks[job.trunk].junctions.push(tap);
                            routed = true;
                            break 'taps;
                        }
                        None => release_stem(&mut grid, port, side, job.index),
                    }
                }
            }
        }
        if !routed {
            unrouted.push(job.index);
        }
        if let Some(tap) = held[job_index] {
            let used = routes[job.index]
                .as_ref()
                .and_then(|route| route.points.first().copied());
            if used != Some(tap) {
                let across = job.taps[0].1;
                let dir = departure(across, tap, branch.center());
                if let Some(cell) = grid.index(tap.0, tap.1) {
                    grid.reserved[cell].retain(|&id| id != job.index);
                }
                if let Some(cell) = grid.index(tap.0 + DIRS[dir].0, tap.1 + DIRS[dir].1) {
                    grid.reserved[cell].retain(|&id| id != job.index);
                }
            }
        }
    }
    for trunk_route in &trunks {
        if let Some(corridor) = trunk_route.corridor
            && let Some(route) = routes[corridor].as_mut()
        {
            route.junctions = trunk_route.junctions.clone();
        }
        for &spur in &trunk_route.spurs {
            if let Some(route) = routes[spur].as_mut()
                && let Some(&tap) = route.points.first()
            {
                route.junctions = vec![tap];
            }
        }
    }
    let junctions: Vec<(i32, i32)> = trunks
        .iter()
        .flat_map(|trunk| trunk.junctions.iter().copied())
        .collect();
    let junction_set: HashSet<(i32, i32)> = junctions.iter().copied().collect();

    for route in routes.iter_mut().flatten() {
        route.dot_cells = dot_cells(&route.points, &grid, &route.junctions);
    }

    let axes: Vec<Vec<((i32, i32), u8)>> = routes
        .iter()
        .map(|route| expand_axes(route.as_ref().map(|r| r.points.as_slice()).unwrap_or(&[])))
        .collect();
    let drawn: HashSet<(i32, i32)> = routes
        .iter()
        .flatten()
        .flat_map(|route| route_cells(&route.points))
        .collect();
    let max_x = nodes.iter().map(|n| n.x + n.w).max().unwrap_or(0);
    let max_y = nodes.iter().map(|n| n.y + n.h).max().unwrap_or(0);
    let extent = nodes
        .iter()
        .map(|node| (node.x + node.w, node.y + node.h))
        .chain(drawn.iter().map(|&(x, y)| (x + 1, y + 1)))
        .fold((max_x, max_y), |acc, cur| {
            (acc.0.max(cur.0), acc.1.max(cur.1))
        });
    let min_x = nodes
        .iter()
        .map(|n| n.x)
        .chain(drawn.iter().map(|cell| cell.0))
        .min()
        .unwrap_or(0)
        .min(0);
    let min_y = nodes
        .iter()
        .map(|n| n.y)
        .chain(drawn.iter().map(|cell| cell.1))
        .min()
        .unwrap_or(0)
        .min(0);
    let mut extent = (extent.0 - min_x, extent.1 - min_y);
    let declared = edges
        .iter()
        .enumerate()
        .filter_map(|(index, edge)| edge.label_slot.map(|slot| (index, slot)));
    for (index, slot) in declared.chain(slots.iter().map(|(&index, &slot)| (index, slot))) {
        let Some(label) = edges[index].label.as_deref() else {
            continue;
        };
        let width = label.chars().count() as i32;
        let lo = slot.anchor.0 - width / 2 - min_x;
        extent.0 = extent.0.max(lo + width + 1);
        extent.1 = extent.1.max(slot.anchor.1 - min_y + 2);
    }

    let route_cell_list: Vec<Vec<(i32, i32)>> = routes
        .iter()
        .map(|route| {
            route
                .as_ref()
                .map(|route| route_cells(&route.points))
                .unwrap_or_default()
        })
        .collect();
    let mut labels: Vec<(i32, i32, i32)> = Vec::new();
    let (mut labels_placed, mut labels_total, mut labels_skipped) = (0, 0, 0);
    let mut labels_ambiguous = 0;
    let mut labels_leadered = 0;
    let mut ambiguous_labels: Vec<(usize, String)> = Vec::new();
    let mut skipped_labels: Vec<(usize, String)> = Vec::new();
    for index in 0..edges.len() {
        let Some(label) = edges[index].label.as_deref() else {
            continue;
        };
        labels_total += 1;
        let len = label.chars().count() as i32;
        let Some(route) = routes[index].as_mut() else {
            labels_skipped += 1;
            skipped_labels.push((index, label.to_string()));
            continue;
        };
        if let Some(slot) = slots.get(&index)
            && clear(
                nodes,
                &drawn,
                &labels,
                slot.anchor.0,
                slot.anchor.1,
                len,
                extent,
            )
        {
            labels.push((slot.anchor.0, slot.anchor.1, len));
            route.label = Some(slot.anchor);
            labels_placed += 1;
            continue;
        }
        let others: Vec<(i32, i32)> = route_cell_list
            .iter()
            .enumerate()
            .filter(|(other, _)| *other != index)
            .flat_map(|(_, cells)| cells.iter().copied())
            .collect();
        match place_label(
            nodes,
            &drawn,
            &labels,
            &route.points,
            &route_cell_list[index],
            &others,
            len,
            extent,
        ) {
            Some((anchor, ownership)) => {
                labels.push((anchor.0, anchor.1, len));
                route.label = Some(anchor);
                labels_placed += 1;
                match ownership {
                    Ownership::Own => {}
                    Ownership::Leadered(tick) => {
                        if tick.is_empty() {
                            labels_ambiguous += 1;
                            ambiguous_labels.push((index, label.to_string()));
                        } else {
                            route.label_leader = tick;
                            labels_leadered += 1;
                        }
                    }
                    Ownership::Ambiguous => {
                        labels_ambiguous += 1;
                        ambiguous_labels.push((index, label.to_string()));
                    }
                }
            }
            None => {
                labels_skipped += 1;
                skipped_labels.push((index, label.to_string()));
            }
        }
    }

    let mut labels_on_route = 0;
    for index in 0..routes.len() {
        let Some(route) = routes[index].as_ref() else {
            continue;
        };
        let Some((cx, cy)) = route.label else {
            continue;
        };
        let len = edges[index]
            .label
            .as_deref()
            .map(|label| label.chars().count() as i32)
            .unwrap_or(0);
        let lo = cx - len / 2;
        if (lo..lo + len).any(|x| drawn.contains(&(x, cy))) {
            labels_on_route += 1;
        }
    }

    let shared_run = longest_shared_run(&axes);
    let (crossings, touching_bends) = count_crossings(&axes, &junction_set);
    let (passes_near_unrelated_node, near_misses) = measure_near_misses(nodes, edges, &routes);

    Plan {
        routes,
        shared_run,
        crossings,
        touching_bends,
        labels_skipped,
        labels_placed,
        labels_total,
        labels_on_route,
        labels_ambiguous,
        labels_leadered,
        ambiguous_labels,
        passes_near_unrelated_node,
        near_misses,
        skipped_labels,
        unrouted,
        extent,
        trunks,
        junctions,
    }
}

fn measure_near_misses(
    nodes: &[NodeBox],
    edges: &[EdgeSpec],
    routes: &[Option<Planned>],
) -> (usize, Vec<NearMiss>) {
    let mut total = 0;
    let mut out: Vec<NearMiss> = Vec::new();
    for (index, route) in routes.iter().enumerate() {
        let Some(route) = route else { continue };
        let edge = &edges[index];
        for (node_index, node) in nodes.iter().enumerate() {
            if node_index == edge.from || node_index == edge.to {
                continue;
            }
            let mut cells = 0;
            let mut closest: Option<(i32, (i32, i32))> = None;
            for cell in route_cells(&route.points) {
                let ring = ring_of(node, cell.0, cell.1);
                if !(1..=NEAR_NODE_MARGIN).contains(&ring) {
                    continue;
                }
                cells += 1;
                if closest.is_none_or(|(best, _)| ring < best) {
                    closest = Some((ring, cell));
                }
            }
            if let Some((ring, site)) = closest {
                total += cells;
                out.push(NearMiss {
                    route: index,
                    diagram: None,
                    node: node.id.clone(),
                    bus: !matches!(edge.role, Role::Edge),
                    ring,
                    cells,
                    site,
                });
            }
        }
    }
    (total, out)
}

const HUB_CANDIDATES: usize = 24;

struct PlacedSpur {
    edge: usize,
    points: Vec<(i32, i32)>,
    src: Side,
    tgt: Side,
}

struct SpurRoute {
    points: Vec<(i32, i32)>,
    src: Side,
    tgt: Side,
    port: (i32, i32),
    side: Side,
    slot: usize,
    planned: usize,
}

#[allow(clippy::too_many_arguments)]
fn try_hub(
    grid: &mut Grid,
    nodes: &[NodeBox],
    edges: &[EdgeSpec],
    spur_edges: &[usize],
    axis: FlowAxis,
    trunk: usize,
    routes: &mut [Option<Planned>],
    trunks: &mut [TrunkRoute],
    used: &mut SlotUse,
) -> bool {
    if spur_edges.is_empty() {
        return false;
    }
    let Some(corridor_index) = trunks[trunk].corridor else {
        return false;
    };
    let Some(corridor) = routes[corridor_index]
        .as_ref()
        .map(|route| route.points.clone())
    else {
        return false;
    };
    if corridor.len() < 3 {
        return false;
    }
    let (src_side, tgt_side) = sides_for(
        &nodes[edges[corridor_index].from],
        &nodes[edges[corridor_index].to],
        axis,
    );
    let centers: Vec<(i32, i32)> = spur_edges
        .iter()
        .map(|&index| nodes[edges[index].to].center())
        .collect();
    let (sx, sy) = centers
        .iter()
        .fold((0, 0), |acc, &(x, y)| (acc.0 + x, acc.1 + y));
    let count = centers.len().max(1) as i32;
    let centroid = (sx / count, sy / count);
    let flow_axis = if axis == FlowAxis::TopToBottom { 2 } else { 1 };
    let cells = route_cells(&corridor);
    let mut candidates: Vec<(u8, i32, (i32, i32))> = (1..cells.len().saturating_sub(1))
        .map(|k| {
            let cell = cells[k];
            let run_axis = if cells[k - 1].1 == cell.1 { 1 } else { 2 };
            (
                u8::from(run_axis != flow_axis),
                (cell.0 - centroid.0).abs() + (cell.1 - centroid.1).abs(),
                cell,
            )
        })
        .collect();
    candidates.sort_unstable();
    let candidates: Vec<(i32, i32)> = candidates
        .into_iter()
        .take(HUB_CANDIDATES)
        .map(|(_, _, cell)| cell)
        .collect();

    grid.unclaim(&corridor);
    for junction in candidates {
        if !grid.can_hold_junction(junction) {
            continue;
        }
        let mut placed: Vec<PlacedSpur> = Vec::new();
        let mut bordered: Vec<((i32, i32), Side, usize)> = Vec::new();
        let mut ok = true;
        for &index in spur_edges {
            let owner = edges.len() + 1 + index;
            match route_spur(
                grid,
                nodes,
                &junction,
                edges[index].to,
                [Some(edges[index].from), Some(edges[index].to)],
                owner,
                used,
            ) {
                Some(spur) => {
                    bordered.push((spur.port, spur.side, owner));
                    placed.push(PlacedSpur {
                        edge: index,
                        points: spur.points,
                        src: spur.src,
                        tgt: spur.tgt,
                    });
                }
                None => {
                    for (port, side, owner) in bordered.drain(..) {
                        release_stem(grid, port, side, owner);
                    }
                    for placed in placed.drain(..) {
                        grid.unclaim(&placed.points);
                    }
                    ok = false;
                    break;
                }
            }
        }
        if !ok {
            continue;
        }
        grid.claim(&corridor);
        routes[corridor_index] = Some(Planned {
            points: corridor.clone(),
            src: src_side,
            tgt: tgt_side,
            junctions: vec![junction],
            ..Planned::default()
        });
        trunks[trunk].corridor = Some(corridor_index);
        trunks[trunk].junctions = vec![junction];
        for PlacedSpur {
            edge: index,
            points,
            src,
            tgt,
        } in placed
        {
            for cell in points.iter().take(2) {
                grid.reserve_cell(*cell, edges.len() + 1 + index);
            }
            routes[index] = Some(Planned {
                points,
                src,
                tgt,
                junctions: vec![junction],
                detached_src: true,
                ..Planned::default()
            });
            trunks[trunk].spurs.push(index);
        }
        return true;
    }
    grid.claim(&corridor);
    false
}

fn route_spur(
    grid: &mut Grid,
    nodes: &[NodeBox],
    junction: &(i32, i32),
    branch: usize,
    own: [Option<usize>; 2],
    owner: usize,
    used: &mut SlotUse,
) -> Option<SpurRoute> {
    let node = &nodes[branch];
    let mut dirs: Vec<usize> = (0..4)
        .filter(|&dir| grid.step_is_free(*junction, dir, owner))
        .collect();
    dirs.sort_by_key(|&dir| {
        let (dx, dy) = DIRS[dir];
        let center = node.center();
        (
            (junction.0 + dx - center.0).abs() + (junction.1 + dy - center.1).abs(),
            dir,
        )
    });
    let mut best: Option<SpurRoute> = None;
    for &dir in &dirs {
        for side in side_order(node, *junction) {
            let slots = used.get(&(branch, side)).copied().unwrap_or_default();
            let slot = slots.used;
            let port = port_cell(node, side, slot as i32, slots.planned as i32);
            if !valid_port(node, side, port) {
                continue;
            }
            reserve_stem(grid, port, side, owner);
            let arrive = (side.dir() + 2) % 4;
            let points = grid.route(
                *junction,
                dir,
                port,
                arrive,
                Search {
                    own,
                    price_nodes: true,
                    ..Search::default()
                },
                owner,
            );
            release_stem(grid, port, side, owner);
            let Some(points) = points else {
                continue;
            };
            let score = (route_cells(&points).len(), points.len().saturating_sub(2));
            let better = best
                .as_ref()
                .map(|best| {
                    score
                        < (
                            route_cells(&best.points).len(),
                            best.points.len().saturating_sub(2),
                        )
                })
                .unwrap_or(true);
            if better {
                best = Some(SpurRoute {
                    points,
                    src: side_of(dir),
                    tgt: side,
                    port,
                    side,
                    slot,
                    planned: slots.planned,
                });
            }
        }
    }
    let best = best?;
    reserve_stem(grid, best.port, best.side, owner);
    used.insert(
        (branch, best.side),
        SlotCount {
            planned: best.planned,
            used: best.slot + 1,
        },
    );
    grid.claim(&best.points);
    Some(best)
}

fn reserve_label_slot(grid: &mut Grid, owner: usize, slot: &LabelSlot) {
    let len = slot.width.max(1);
    let lo = slot.anchor.0 - len / 2;
    for x in lo..lo + len {
        grid.block_for_all((x, slot.anchor.1));
    }
    for x in lo - 1..=lo + len {
        for y in [slot.anchor.1 - 1, slot.anchor.1 + 1] {
            grid.reserve_cell((x, y), owner);
        }
    }
    for y in slot.anchor.1 - 1..=slot.anchor.1 + 1 {
        for x in [lo - 1, lo + len] {
            grid.reserve_cell((x, y), owner);
        }
    }
}
type PortPair = ((i32, i32), (i32, i32));

#[derive(Debug, Clone, Copy, Default)]
struct SlotCount {
    planned: usize,
    used: usize,
}
type SlotUse = HashMap<(usize, Side), SlotCount>;

struct SpurJob {
    index: usize,
    trunk: usize,
    branch: usize,
    taps: Vec<((i32, i32), [usize; 2])>,
}

fn reserve_stem(grid: &mut Grid, port: (i32, i32), side: Side, owner: usize) {
    for cell in stem_cells(grid, port, side) {
        if !grid.reserved[cell].contains(&owner) {
            grid.reserved[cell].push(owner);
        }
    }
}

fn release_stem(grid: &mut Grid, port: (i32, i32), side: Side, owner: usize) {
    for cell in stem_cells(grid, port, side) {
        grid.reserved[cell].retain(|&id| id != owner);
    }
}

fn stem_cells(grid: &Grid, port: (i32, i32), side: Side) -> Vec<usize> {
    let (dx, dy) = DIRS[side.dir()];
    (0..=1)
        .filter_map(|step| grid.index(port.0 + dx * step, port.1 + dy * step))
        .collect()
}

fn route_edge(
    grid: &mut Grid,
    nodes: &[NodeBox],
    edges: &[EdgeSpec],
    ports: PortPair,
    index: usize,
    axis: FlowAxis,
    lane: Option<LanePlan>,
) -> Option<Vec<(i32, i32)>> {
    let edge = &edges[index];
    let (src, tgt) = sides_for(&nodes[edge.from], &nodes[edge.to], axis);
    let ((sx, sy), (tx, ty)) = ports;
    if !valid_port(&nodes[edge.from], src, (sx, sy)) || !valid_port(&nodes[edge.to], tgt, (tx, ty))
    {
        return None;
    }
    let arrive = (tgt.dir() + 2) % 4;
    let against = if edge_backward(&nodes[edge.from], &nodes[edge.to], axis) {
        Some(match axis {
            FlowAxis::TopToBottom => 2,
            FlowAxis::LeftToRight => 1,
        })
    } else if edge_forward(&nodes[edge.from], &nodes[edge.to], axis) {
        Some(match axis {
            FlowAxis::TopToBottom => 0,
            FlowAxis::LeftToRight => 3,
        })
    } else {
        None
    };
    let start = (sx, sy);
    let search = Search {
        against,
        straight_stem: true,
        lane,
        vertical: matches!(axis, FlowAxis::TopToBottom),
        own: [Some(edge.from), Some(edge.to)],
        price_nodes: matches!(edge.role, Role::Edge),
    };
    grid.route(start, src.dir(), (tx, ty), arrive, search, index)
        .or_else(|| {
            grid.route(
                start,
                src.dir(),
                (tx, ty),
                arrive,
                Search {
                    straight_stem: false,
                    ..search
                },
                index,
            )
        })
}

fn fan_key(
    nodes: &[NodeBox],
    edges: &[EdgeSpec],
    index: usize,
    axis: FlowAxis,
) -> Option<(usize, u8, usize)> {
    let edge = &edges[index];
    if !matches!(edge.role, Role::Edge) {
        return None;
    }
    let (src, _) = sides_for(&nodes[edge.from], &nodes[edge.to], axis);
    Some((edge.from, src.dir() as u8, nodes[edge.to].layer))
}

fn fan_groups(
    nodes: &[NodeBox],
    edges: &[EdgeSpec],
    axis: FlowAxis,
) -> HashMap<(usize, u8, usize), usize> {
    let mut counts: HashMap<(usize, u8, usize), usize> = HashMap::new();
    for index in 0..edges.len() {
        if let Some(key) = fan_key(nodes, edges, index, axis) {
            *counts.entry(key).or_insert(0) += 1;
        }
    }
    counts.retain(|_, count| *count >= FAN_MIN);
    counts
}

fn fan_lanes(
    nodes: &[NodeBox],
    edges: &[EdgeSpec],
    ports: &[PortPair],
    axis: FlowAxis,
    fans: &HashMap<(usize, u8, usize), usize>,
) -> HashMap<usize, LanePlan> {
    let mut members: HashMap<(usize, u8, usize), Vec<usize>> = HashMap::new();
    for index in 0..edges.len() {
        if let Some(key) = fan_key(nodes, edges, index, axis).filter(|key| fans.contains_key(key)) {
            members.entry(key).or_default().push(index);
        }
    }
    let vertical = matches!(axis, FlowAxis::TopToBottom);
    let mut lanes: HashMap<usize, LanePlan> = HashMap::new();
    for group in members.values() {
        let mut runs: Vec<(usize, i32)> = group
            .iter()
            .filter_map(|&index| {
                let (from, to) = (ports[index].0, ports[index].1);
                let span = if vertical {
                    to.0 - from.0
                } else {
                    to.1 - from.1
                };
                (span.abs() >= FAN_LANE_MIN).then_some((index, span.abs()))
            })
            .collect();
        if runs.is_empty() {
            continue;
        }
        runs.sort_unstable_by_key(|&(index, span)| (Reverse(span), index));
        let first = runs[0].0;
        let (from, to) = (ports[first].0, ports[first].1);
        let (lo, hi) = if vertical {
            (from.1, to.1)
        } else {
            (from.0, to.0)
        };
        let capacity = (hi - lo - 1).max(1);
        for sign in [1, -1] {
            let mut side: Vec<(usize, i32)> = runs
                .iter()
                .copied()
                .filter(|&(index, _)| {
                    let (from, to) = (ports[index].0, ports[index].1);
                    let span = if vertical {
                        to.0 - from.0
                    } else {
                        to.1 - from.1
                    };
                    span.signum() == sign
                })
                .collect();
            side.sort_unstable_by_key(|&(index, span)| (Reverse(span), index));
            for (ordinal, &(index, _)) in side.iter().enumerate() {
                let slot = (ordinal as i32).min(capacity - 1);
                lanes.insert(index, (lo + 1 + slot, lo, hi));
            }
        }
    }
    lanes
}

const FAN_MIN: usize = 3;
const FAN_LANE_MIN: i32 = 3;

type LanePlan = (i32, i32, i32);

fn side_of(dir: usize) -> Side {
    match dir {
        0 => Side::Top,
        1 => Side::Right,
        2 => Side::Bottom,
        _ => Side::Left,
    }
}

fn tap_candidates(corridor: &[(i32, i32)]) -> Vec<((i32, i32), [usize; 2])> {
    let mut candidates = Vec::new();
    for window in corridor.windows(2) {
        let (from, to) = (window[0], window[1]);
        let (dx, dy) = ((to.0 - from.0).signum(), (to.1 - from.1).signum());
        let len = (to.0 - from.0).abs() + (to.1 - from.1).abs();
        let across = if dx == 0 { [1usize, 3] } else { [2usize, 0] };
        for step in 1..len {
            candidates.push(((from.0 + dx * step, from.1 + dy * step), across));
        }
    }
    candidates
}

fn order_taps(
    candidates: &[((i32, i32), [usize; 2])],
    center: (i32, i32),
) -> Vec<((i32, i32), [usize; 2])> {
    let mut ordered: Vec<((i32, i32), [usize; 2])> = candidates.to_vec();
    ordered.sort_by_key(|((x, y), _)| (x - center.0).abs() + (y - center.1).abs());
    ordered
}

fn departure(across: [usize; 2], cell: (i32, i32), center: (i32, i32)) -> usize {
    if across[0] == 1 {
        if center.0 >= cell.0 { 1 } else { 3 }
    } else if center.1 >= cell.1 {
        2
    } else {
        0
    }
}

fn side_order(node: &NodeBox, tap: (i32, i32)) -> [Side; 4] {
    let (x, y, w, h) = (node.x, node.y, node.w, node.h);
    let inside_x = tap.0.clamp(x, x + w - 1);
    let inside_y = tap.1.clamp(y, y + h - 1);
    let mut sides = [
        (
            Side::Left,
            (tap.0 - (x - 1)).abs() + (tap.1 - inside_y).abs(),
        ),
        (
            Side::Right,
            (tap.0 - (x + w)).abs() + (tap.1 - inside_y).abs(),
        ),
        (
            Side::Top,
            (tap.1 - (y - 1)).abs() + (tap.0 - inside_x).abs(),
        ),
        (
            Side::Bottom,
            (tap.1 - (y + h)).abs() + (tap.0 - inside_x).abs(),
        ),
    ];
    sides.sort_by_key(|&(_, cost)| cost);
    sides.map(|(side, _)| side)
}

fn route_cells(points: &[(i32, i32)]) -> Vec<(i32, i32)> {
    let mut cells = Vec::new();
    for window in points.windows(2) {
        let (from, to) = (window[0], window[1]);
        let (dx, dy) = ((to.0 - from.0).signum(), (to.1 - from.1).signum());
        let len = (to.0 - from.0).abs() + (to.1 - from.1).abs();
        for step in 0..=len {
            cells.push((from.0 + dx * step, from.1 + dy * step));
        }
    }
    cells
}

fn dot_cells(points: &[(i32, i32)], grid: &Grid, junctions: &[(i32, i32)]) -> Vec<(i32, i32)> {
    let Some(&last) = points.last() else {
        return Vec::new();
    };
    let corners: HashSet<(i32, i32)> = points
        .iter()
        .skip(1)
        .take(points.len().saturating_sub(2))
        .copied()
        .collect();
    let mut cells = Vec::new();
    for (segment, window) in points.windows(2).enumerate() {
        let (from, to) = (window[0], window[1]);
        let (dx, dy) = ((to.0 - from.0).signum(), (to.1 - from.1).signum());
        let len = (to.0 - from.0).abs() + (to.1 - from.1).abs();
        for step in (if segment == 0 { 0 } else { 1 })..=len {
            let cell = (from.0 + dx * step, from.1 + dy * step);
            if cell == last {
                cells.push(cell);
                continue;
            }
            if junctions.contains(&cell) {
                continue;
            }
            let shared = match grid.index(cell.0, cell.1) {
                Some(index) => grid.count[index] > 1,
                None => false,
            };
            if corners.contains(&cell) || shared {
                continue;
            }
            cells.push(cell);
        }
    }
    cells
}

pub(crate) fn sides_for(src: &NodeBox, tgt: &NodeBox, axis: FlowAxis) -> (Side, Side) {
    if src.id == tgt.id {
        return (Side::Right, Side::Bottom);
    }
    if tgt.layer > src.layer {
        return match axis {
            FlowAxis::TopToBottom => (Side::Bottom, Side::Top),
            FlowAxis::LeftToRight => (Side::Right, Side::Left),
        };
    }
    if tgt.layer < src.layer {
        if src.layer - tgt.layer <= NEAR_RANKS {
            return match axis {
                FlowAxis::TopToBottom => (Side::Top, Side::Bottom),
                FlowAxis::LeftToRight => (Side::Left, Side::Right),
            };
        }
        let outward = match axis {
            FlowAxis::TopToBottom if tgt.center().0 <= src.center().0 => Side::Left,
            FlowAxis::TopToBottom => Side::Right,
            FlowAxis::LeftToRight if tgt.center().1 <= src.center().1 => Side::Top,
            FlowAxis::LeftToRight => Side::Bottom,
        };
        return (outward, outward);
    }
    let (sx, sy) = src.center();
    let (tx, ty) = tgt.center();
    let (dx, dy) = (tx - sx, ty - sy);
    if dy.abs() >= dx.abs() {
        if dy >= 0 {
            (Side::Bottom, Side::Top)
        } else {
            (Side::Top, Side::Bottom)
        }
    } else if dx >= 0 {
        (Side::Right, Side::Left)
    } else {
        (Side::Left, Side::Right)
    }
}

fn assign_ports(nodes: &[NodeBox], edges: &[EdgeSpec], axis: FlowAxis) -> (Vec<PortPair>, SlotUse) {
    let mut groups: HashMap<(usize, Side), Vec<(usize, bool)>> = HashMap::new();
    for (index, edge) in edges.iter().enumerate() {
        if edge.role.is_spur() {
            continue;
        }
        let (src, tgt) = sides_for(&nodes[edge.from], &nodes[edge.to], axis);
        groups
            .entry((edge.from, src))
            .or_default()
            .push((index, true));
        groups
            .entry((edge.to, tgt))
            .or_default()
            .push((index, false));
    }

    let mut used: SlotUse = HashMap::new();
    let mut ports: Vec<PortPair> = vec![((0, 0), (0, 0)); edges.len()];
    for ((node_index, side), mut group) in groups {
        let node = &nodes[node_index];
        group.sort_by_key(|&(index, source)| {
            let edge = &edges[index];
            let other = if source {
                &nodes[edge.to]
            } else {
                &nodes[edge.from]
            };
            let (cx, cy) = other.center();
            if side.horizontal() { cx } else { cy }
        });
        let planned = group.len();
        for (slot, &(index, source)) in group.iter().enumerate() {
            let cell = port_cell(node, side, slot as i32, planned as i32);
            if source {
                ports[index].0 = cell;
            } else {
                ports[index].1 = cell;
            }
        }
        used.insert(
            (node_index, side),
            SlotCount {
                planned,
                used: planned,
            },
        );
    }
    (ports, used)
}

fn port_cell(node: &NodeBox, side: Side, slot: i32, count: i32) -> (i32, i32) {
    if side.horizontal() {
        let along = port_along(node.w, slot, count);
        let y = match side {
            Side::Top => node.y - 1,
            _ => node.y + node.h,
        };
        (node.x + along, y)
    } else {
        let along = port_along(node.h, slot, count);
        let x = match side {
            Side::Left => node.x - 1,
            _ => node.x + node.w,
        };
        (x, node.y + along)
    }
}

fn port_along(len: i32, slot: i32, count: i32) -> i32 {
    let middle = (len - 1) / 2;
    let span = count.max(1);
    if 2 * span < len {
        middle - (span - 1) + 2 * slot
    } else {
        1 + 2 * slot
    }
}

fn valid_port(node: &NodeBox, side: Side, (x, y): (i32, i32)) -> bool {
    match side {
        Side::Top => y == node.y - 1 && x > node.x && x < node.x + node.w - 1,
        Side::Bottom => y == node.y + node.h && x > node.x && x < node.x + node.w - 1,
        Side::Left => x == node.x - 1 && y > node.y && y < node.y + node.h - 1,
        Side::Right => x == node.x + node.w && y > node.y && y < node.y + node.h - 1,
    }
}

fn expand_axes(points: &[(i32, i32)]) -> Vec<((i32, i32), u8)> {
    let mut cells = Vec::new();
    for w in points.windows(2) {
        let (from, to) = (w[0], w[1]);
        if from.1 == to.1 {
            for x in from.0.min(to.0)..=from.0.max(to.0) {
                cells.push(((x, from.1), 1));
            }
        } else {
            for y in from.1.min(to.1)..=from.1.max(to.1) {
                cells.push(((from.0, y), 2));
            }
        }
    }
    cells
}

fn longest_shared_run(cells: &[Vec<((i32, i32), u8)>]) -> usize {
    let mut owner: HashMap<((i32, i32), u8), usize> = HashMap::new();
    let mut shared: HashMap<(i32, i32), u8> = HashMap::new();
    for (index, list) in cells.iter().enumerate() {
        for &(cell, axis) in list {
            match owner.get(&(cell, axis)) {
                Some(&first) if first != index => {
                    *shared.entry(cell).or_insert(0) |= axis;
                }
                Some(_) => {}
                None => {
                    owner.insert((cell, axis), index);
                }
            }
        }
    }
    let mut longest = 0;
    for (&cell, &axes) in &shared {
        for axis in [1, 2] {
            if axes & axis == 0 {
                continue;
            }
            let mut run = 1;
            let (dx, dy) = if axis == 1 { (1, 0) } else { (0, 1) };
            for sign in [-1, 1] {
                let (mut x, mut y) = (cell.0 + dx * sign, cell.1 + dy * sign);
                while shared.get(&(x, y)).is_some_and(|bits| bits & axis != 0) {
                    run += 1;
                    x += dx * sign;
                    y += dy * sign;
                }
            }
            longest = longest.max(run);
        }
    }
    longest
}

fn count_crossings(
    cells: &[Vec<((i32, i32), u8)>],
    junctions: &HashSet<(i32, i32)>,
) -> (usize, usize) {
    let mut per_cell: HashMap<(i32, i32), Vec<(usize, u8)>> = HashMap::new();
    for (index, list) in cells.iter().enumerate() {
        for &(cell, axis) in list {
            let entry = per_cell.entry(cell).or_default();
            match entry.iter_mut().find(|(owner, _)| *owner == index) {
                Some((_, bits)) => *bits |= axis,
                None => entry.push((index, axis)),
            }
        }
    }
    let mut bends: HashMap<usize, HashSet<(i32, i32)>> = HashMap::new();
    for (&cell, users) in &per_cell {
        for &(owner, bits) in users {
            if bits == 3 {
                bends.entry(owner).or_default().insert(cell);
            }
        }
    }
    let (mut bridges, mut touching_bends) = (0, 0);
    for (cell, users) in per_cell {
        if users.len() < 2 || junctions.contains(&cell) {
            continue;
        }
        bridges += 1;
        let touches_bend = users.iter().any(|&(owner, _)| {
            bends.get(&owner).is_some_and(|cells| {
                DIRS.iter()
                    .any(|&(dx, dy)| cells.contains(&(cell.0 + dx, cell.1 + dy)))
            })
        });
        if touches_bend {
            touching_bends += 1;
        }
    }
    (bridges, touching_bends)
}

type Segment = ((i32, i32), (i32, i32), i32);

#[derive(Debug, Clone, PartialEq, Eq)]
enum Ownership {
    Own,
    Leadered(Vec<(i32, i32)>),
    Ambiguous,
}

const OWN_REACH: i32 = 2;

const FOREIGN_REACH: i32 = 2;

const LEADER_MAX: i32 = 3;

#[allow(clippy::too_many_arguments)]
fn place_label(
    nodes: &[NodeBox],
    drawn: &HashSet<(i32, i32)>,
    labels: &[(i32, i32, i32)],
    points: &[(i32, i32)],
    own_cells: &[(i32, i32)],
    other_cells: &[(i32, i32)],
    len: i32,
    extent: (i32, i32),
) -> Option<((i32, i32), Ownership)> {
    if len <= 0 {
        return None;
    }
    let mut segments: Vec<Segment> = points
        .windows(2)
        .map(|w| {
            let len = (w[1].0 - w[0].0).abs() + (w[1].1 - w[0].1).abs();
            (w[0], w[1], len)
        })
        .collect();
    segments.sort_by_key(|&(_, _, len)| -len);

    let mut anchors: Vec<(i32, i32)> = Vec::new();
    for gap in [1, 2, 3, 4, 5, 6] {
        for &(from, to, seg_len) in &segments {
            if seg_len < 1 {
                continue;
            }
            let (dx, dy) = ((to.0 - from.0).signum(), (to.1 - from.1).signum());
            let mut steps: Vec<i32> = (0..=seg_len).collect();
            steps.sort_by_key(|&step| (2 * step - seg_len).abs());
            for step in steps {
                let cell = (from.0 + step * dx, from.1 + step * dy);
                if dy == 0 {
                    anchors.push((cell.0, cell.1 - gap));
                    anchors.push((cell.0, cell.1 + gap));
                } else {
                    anchors.push((cell.0 + len / 2 + 1 + gap, cell.1));
                    anchors.push((cell.0 - len / 2 - gap, cell.1));
                }
            }
        }
    }

    let mut fallback: Option<((i32, i32), Ownership)> = None;
    for (cx, cy) in anchors {
        if !clear(nodes, drawn, labels, cx, cy, len, extent) {
            continue;
        }
        let lo = cx - len / 2;
        let hi = lo + len - 1;
        let own_d = span_distance(lo, hi, cy, own_cells);
        let other_d = span_distance(lo, hi, cy, other_cells);
        let clear_of_others = other_d >= FOREIGN_REACH && other_d > own_d;
        let verdict = if own_d <= OWN_REACH && clear_of_others {
            Ownership::Own
        } else if own_d > OWN_REACH && own_d <= LEADER_MAX && clear_of_others {
            let tick = leader_tick(lo, hi, cy, own_cells, drawn);
            if tick.is_empty() {
                Ownership::Ambiguous
            } else {
                Ownership::Leadered(tick)
            }
        } else {
            Ownership::Ambiguous
        };
        match verdict {
            Ownership::Own => return Some(((cx, cy), Ownership::Own)),
            other => {
                if fallback.is_none() {
                    fallback = Some(((cx, cy), other));
                }
            }
        }
    }
    fallback
}

fn span_distance(lo: i32, hi: i32, cy: i32, cells: &[(i32, i32)]) -> i32 {
    cells
        .iter()
        .map(|&(x, y)| {
            let dx = if x < lo {
                lo - x
            } else if x > hi {
                x - hi
            } else {
                0
            };
            dx.max((y - cy).abs())
        })
        .min()
        .unwrap_or(i32::MAX)
}

fn leader_tick(
    lo: i32,
    hi: i32,
    cy: i32,
    own: &[(i32, i32)],
    drawn: &HashSet<(i32, i32)>,
) -> Vec<(i32, i32)> {
    let mut best: Option<(i32, (i32, i32))> = None;
    for &(x, y) in own {
        let usable = if y == cy {
            (x < lo && lo - x >= 2) || (x > hi && x - hi >= 2)
        } else {
            x >= lo && x <= hi
        };
        if !usable {
            continue;
        }
        let distance = if y == cy {
            if x < lo { lo - x } else { x - hi }
        } else {
            (y - cy).abs()
        };
        if distance > LEADER_MAX {
            continue;
        }
        if best.is_none_or(|(d, _)| distance < d) {
            best = Some((distance, (x, y)));
        }
    }
    let Some((_, (x, y))) = best else {
        return Vec::new();
    };
    let mut tick: Vec<(i32, i32)> = Vec::new();
    if y == cy {
        let (a, b) = if x < lo {
            (x + 1, lo - 1)
        } else {
            (hi + 1, x - 1)
        };
        for cx in a..=b {
            tick.push((cx, cy));
        }
    } else if x >= lo && x <= hi {
        let step = if y < cy { -1 } else { 1 };
        let mut row = cy + step;
        while row != y {
            tick.push((x, row));
            row += step;
        }
    } else {
        return Vec::new();
    }
    if tick.is_empty() || tick.iter().any(|cell| drawn.contains(cell)) {
        return Vec::new();
    }
    if tick.len() as i32 > LEADER_MAX - 1 {
        return Vec::new();
    }
    tick
}

fn clear(
    nodes: &[NodeBox],
    drawn: &HashSet<(i32, i32)>,
    labels: &[(i32, i32, i32)],
    cx: i32,
    cy: i32,
    len: i32,
    extent: (i32, i32),
) -> bool {
    let lo = cx - len / 2;
    if lo < 1 || lo + len > extent.0 - 1 || cy < 1 || cy > extent.1 - 1 {
        return false;
    }
    (lo..lo + len).all(|x| {
        !drawn.contains(&(x, cy))
            && !nodes.iter().any(|node| node.contains(x, cy))
            && !labels.iter().any(|&(lx, ly, width)| {
                ly == cy && x >= lx - width / 2 && x < lx - width / 2 + width
            })
    })
}

#[derive(Debug, Clone, Copy, Default)]
struct Search {
    against: Option<usize>,
    straight_stem: bool,
    lane: Option<LanePlan>,
    vertical: bool,
    own: [Option<usize>; 2],
    price_nodes: bool,
}

struct Grid {
    min: (i32, i32),
    w: i32,
    h: i32,
    blocked: Vec<bool>,
    border_band: Vec<bool>,
    count: Vec<u16>,
    dirs: Vec<u8>,
    reserved: Vec<Vec<usize>>,
    price_near: bool,
    near: Vec<Vec<NearBox>>,
}

impl Grid {
    fn new(nodes: &[NodeBox], margin: i32) -> Grid {
        let min_x = nodes.iter().map(|n| n.x).min().unwrap_or(0) - margin;
        let min_y = nodes.iter().map(|n| n.y).min().unwrap_or(0) - margin;
        let max_x = nodes.iter().map(|n| n.x + n.w).max().unwrap_or(0) + margin;
        let max_y = nodes.iter().map(|n| n.y + n.h).max().unwrap_or(0) + margin;
        let w = max_x - min_x + 1;
        let h = max_y - min_y + 1;
        let mut blocked = vec![false; (w * h) as usize];
        let mut border_band = blocked.clone();
        let mut near: Vec<Vec<NearBox>> = vec![Vec::new(); (w * h) as usize];
        for (node_index, node) in nodes.iter().enumerate() {
            for y in node.y - 1..=node.y + node.h {
                for x in node.x - 1..=node.x + node.w {
                    border_band[Grid::index_of(min_x, min_y, w, x, y)] = true;
                }
            }
            for y in node.y - NEAR_NODE_MARGIN..=node.y + node.h - 1 + NEAR_NODE_MARGIN {
                for x in node.x - NEAR_NODE_MARGIN..=node.x + node.w - 1 + NEAR_NODE_MARGIN {
                    if x < min_x || y < min_y || x >= min_x + w || y >= min_y + h {
                        continue;
                    }
                    let ring = ring_of(node, x, y);
                    if !(1..=NEAR_NODE_MARGIN).contains(&ring) {
                        continue;
                    }
                    let (dx, dy) = box_offset(node, x, y);
                    near[Grid::index_of(min_x, min_y, w, x, y)].push(NearBox {
                        node: node_index,
                        ring,
                        dx,
                        dy,
                    });
                }
            }
            for y in node.y..node.y + node.h {
                for x in node.x..node.x + node.w {
                    blocked[Grid::index_of(min_x, min_y, w, x, y)] = true;
                }
            }
        }
        Grid {
            min: (min_x, min_y),
            w,
            h,
            blocked,
            border_band,
            count: vec![0; (w * h) as usize],
            dirs: vec![0; (w * h) as usize],
            reserved: vec![Vec::new(); (w * h) as usize],
            price_near: true,
            near,
        }
    }

    fn index_of(min_x: i32, min_y: i32, w: i32, x: i32, y: i32) -> usize {
        ((y - min_y) * w + (x - min_x)) as usize
    }

    fn index(&self, x: i32, y: i32) -> Option<usize> {
        if x < self.min.0 || y < self.min.1 {
            return None;
        }
        let (dx, dy) = (x - self.min.0, y - self.min.1);
        if dx >= self.w || dy >= self.h {
            return None;
        }
        Some((dy * self.w + dx) as usize)
    }

    fn route(
        &mut self,
        start: (i32, i32),
        start_dir: usize,
        goal: (i32, i32),
        arrive: usize,
        search: Search,
        owner: usize,
    ) -> Option<Vec<(i32, i32)>> {
        if start == goal {
            return None;
        }
        let start_index = self.index(start.0, start.1)?;
        let goal_index = self.index(goal.0, goal.1)?;
        if self.blocked[start_index]
            || self.blocked[goal_index]
            || self.reserved[start_index].iter().any(|&id| id != owner)
            || self.reserved[goal_index].iter().any(|&id| id != owner)
        {
            return None;
        }
        let stem_index = self.index(start.0 + DIRS[start_dir].0, start.1 + DIRS[start_dir].1);
        let states = (self.w * self.h) as usize * 4;
        let mut dist = vec![i64::MAX; states];
        let mut prev = vec![u32::MAX; states];
        let mut heap: BinaryHeap<(Reverse<i64>, Reverse<i64>, Reverse<u32>)> = BinaryHeap::new();

        let start_state = start_index * 4 + start_dir;
        dist[start_state] = 0;
        heap.push((Reverse(0), Reverse(0), Reverse(start_state as u32)));

        while let Some((_, Reverse(cost), Reverse(state))) = heap.pop() {
            let state = state as usize;
            if cost > dist[state] {
                continue;
            }
            let cell = state / 4;
            let dir = state % 4;
            let (x, y) = (
                self.min.0 + (cell as i32 % self.w),
                self.min.1 + (cell as i32 / self.w),
            );
            if cell == goal_index && dir == arrive {
                return Some(self.reconstruct(&prev, state, goal));
            }
            for (next_dir, &(dx, dy)) in DIRS.iter().enumerate() {
                if next_dir == (dir + 2) % 4
                    || (state == start_state && next_dir != start_dir)
                    || (search.straight_stem && Some(cell) == stem_index && next_dir != dir)
                    || (self.count[cell] > 0 && next_dir != dir)
                {
                    continue;
                }
                let (nx, ny) = (x + dx, y + dy);
                let Some(next_cell) = self.index(nx, ny) else {
                    continue;
                };
                if self.blocked[next_cell]
                    || (self.border_band[next_cell] && next_cell != goal_index)
                    || self.reserved[next_cell].iter().any(|&id| id != owner)
                    || (next_cell == goal_index && next_dir != arrive)
                {
                    continue;
                }
                if self.count[next_cell] > 0 {
                    let perpendicular = if next_dir.is_multiple_of(2) {
                        L_BIT | R_BIT
                    } else {
                        U_BIT | D_BIT
                    };
                    if self.dirs[next_cell] != perpendicular {
                        continue;
                    }
                }
                let step = STEP_COST
                    + if next_dir == dir { 0 } else { TURN_COST }
                    + if Some(next_dir) == search.against {
                        AGAINST_FLOW_COST
                    } else {
                        0
                    }
                    + self.cell_penalty(next_cell, next_dir, &search);
                let next_state = next_cell * 4 + next_dir;
                let next_cost = cost + step;
                if next_cost < dist[next_state] {
                    dist[next_state] = next_cost;
                    prev[next_state] = state as u32;
                    let heuristic = ((goal.0 - nx).abs() + (goal.1 - ny).abs()) as i64 * STEP_COST;
                    heap.push((
                        Reverse(next_cost + heuristic),
                        Reverse(next_cost),
                        Reverse(next_state as u32),
                    ));
                }
            }
        }
        None
    }

    fn cell_penalty(&self, cell: usize, dir: usize, search: &Search) -> i64 {
        let x = self.min.0 + (cell as i32 % self.w);
        let y = self.min.1 + (cell as i32 / self.w);
        let mut penalty = 0;
        let mut in_lane_band = false;
        if let Some((anchor, lo, hi)) = search.lane {
            let sideways = if search.vertical {
                !dir.is_multiple_of(2)
            } else {
                dir.is_multiple_of(2)
            };
            let across = if search.vertical { y } else { x };
            in_lane_band = across >= lo && across <= hi;
            if sideways && in_lane_band {
                penalty += LANE_DRIFT_COST * (across - anchor).unsigned_abs() as i64;
            }
        }
        if self.count[cell] > 0 {
            penalty += CROSSING_COST;
        }
        let (px, py) = if dir.is_multiple_of(2) {
            (1, 0)
        } else {
            (0, 1)
        };
        for (sx, sy) in [(px, py), (-px, -py)] {
            if let Some(index) = self.index(x + sx, y + sy)
                && self.count[index] > 0
            {
                penalty += ADJACENT_COST;
            }
        }
        for (sx, sy) in DIRS {
            if let Some(index) = self.index(x + sx, y + sy)
                && self.blocked[index]
            {
                penalty += HUG_COST;
            }
        }
        if let Some(boxes) = self
            .near
            .get(cell)
            .filter(|_| self.price_near && !in_lane_band)
        {
            let mut worst = 0;
            for near in boxes {
                if search.own.contains(&Some(near.node)) || !near.runs_along(dir) {
                    continue;
                }
                let cost = if !search.price_nodes {
                    0
                } else if near.ring <= 1 {
                    NEAR_NODE_COST
                } else {
                    NEAR_BAND_COST
                };
                worst = worst.max(cost);
            }
            penalty += worst;
        }
        penalty
    }

    fn reconstruct(&self, prev: &[u32], state: usize, goal: (i32, i32)) -> Vec<(i32, i32)> {
        let mut cells = Vec::new();
        let mut cursor = state as u32;
        cells.push(goal);
        while cursor != u32::MAX {
            let cell = cursor as usize / 4;
            let x = self.min.0 + (cell as i32 % self.w);
            let y = self.min.1 + (cell as i32 / self.w);
            if cells.last() != Some(&(x, y)) {
                cells.push((x, y));
            }
            cursor = prev[cursor as usize];
        }
        cells.reverse();
        simplify(&cells)
    }

    fn reserve_cell(&mut self, cell: (i32, i32), owner: usize) {
        if let Some(index) = self.index(cell.0, cell.1)
            && !self.reserved[index].contains(&owner)
        {
            self.reserved[index].push(owner);
        }
    }

    fn reserve_route(&mut self, points: &[(i32, i32)], owner: usize) {
        for cell in route_cells(points) {
            self.reserve_cell(cell, owner);
        }
    }

    fn tap_ready(&self, cell: (i32, i32), owner: usize) -> bool {
        let Some(index) = self.index(cell.0, cell.1) else {
            return false;
        };
        self.count[index] == 1
            && !self.border_band[index]
            && self.reserved[index].iter().all(|&id| id == owner)
    }

    fn step_is_free(&self, cell: (i32, i32), dir: usize, owner: usize) -> bool {
        let (dx, dy) = DIRS[dir];
        let Some(index) = self.index(cell.0 + dx, cell.1 + dy) else {
            return false;
        };
        !self.blocked[index]
            && !self.border_band[index]
            && self.count[index] == 0
            && self.reserved[index].iter().all(|&id| id == owner)
    }

    fn block_for_all(&mut self, cell: (i32, i32)) {
        if let Some(index) = self.index(cell.0, cell.1)
            && !self.reserved[index].contains(&NOBODY)
        {
            self.reserved[index].push(NOBODY);
        }
    }

    fn can_hold_junction(&self, cell: (i32, i32)) -> bool {
        let Some(index) = self.index(cell.0, cell.1) else {
            return false;
        };
        !self.blocked[index]
            && !self.border_band[index]
            && self.count[index] == 0
            && self.reserved[index].is_empty()
    }

    fn claim(&mut self, points: &[(i32, i32)]) {
        let mut claimed: HashSet<(i32, i32)> = HashSet::new();
        for w in points.windows(2) {
            let (from, to) = (w[0], w[1]);
            let (dx, dy) = ((to.0 - from.0).signum(), (to.1 - from.1).signum());
            let len = (to.0 - from.0).abs() + (to.1 - from.1).abs();
            for step in 0..=len {
                let cell = (from.0 + dx * step, from.1 + dy * step);
                if let Some(index) = self.index(cell.0, cell.1) {
                    if claimed.insert(cell) {
                        self.count[index] = self.count[index].saturating_add(1);
                    }
                    let bit = match (dx, dy) {
                        (0, -1) => U_BIT,
                        (1, 0) => R_BIT,
                        (0, 1) => D_BIT,
                        (-1, 0) => L_BIT,
                        _ => 0,
                    };
                    if step < len {
                        self.dirs[index] |= bit;
                    }
                    if step > 0 {
                        let back = match (dx, dy) {
                            (0, -1) => D_BIT,
                            (1, 0) => L_BIT,
                            (0, 1) => U_BIT,
                            (-1, 0) => R_BIT,
                            _ => 0,
                        };
                        self.dirs[index] |= back;
                    }
                }
            }
        }
    }

    fn unclaim(&mut self, points: &[(i32, i32)]) {
        let mut claimed: HashSet<(i32, i32)> = HashSet::new();
        for cell in route_cells(points) {
            let Some(index) = self.index(cell.0, cell.1) else {
                continue;
            };
            if !claimed.insert(cell) {
                continue;
            }
            self.count[index] = self.count[index].saturating_sub(1);
            if self.count[index] == 0 {
                self.dirs[index] = 0;
            }
        }
    }
}

fn simplify(cells: &[(i32, i32)]) -> Vec<(i32, i32)> {
    let mut out: Vec<(i32, i32)> = Vec::with_capacity(cells.len());
    for (index, &cell) in cells.iter().enumerate() {
        if index > 0 && index + 1 < cells.len() {
            let prev = cells[index - 1];
            let next = cells[index + 1];
            let straight =
                (prev.0 == cell.0 && cell.0 == next.0) || (prev.1 == cell.1 && cell.1 == next.1);
            if straight {
                continue;
            }
        }
        out.push(cell);
    }
    out
}

#[cfg(test)]
mod tests {
    use super::*;

    fn node(id: &str, x: i32, y: i32, w: i32, layer: usize) -> NodeBox {
        NodeBox {
            id: id.into(),
            x,
            y,
            w,
            h: 3,
            layer,
        }
    }

    #[test]
    fn fan_out_gets_one_port_per_edge() {
        let nodes = vec![
            node("a", 10, 0, 6, 0),
            node("b", 0, 10, 6, 1),
            node("c", 20, 10, 6, 1),
        ];
        let edges = vec![EdgeSpec::new(0, 1), EdgeSpec::new(0, 2)];
        let (ports, _) = assign_ports(&nodes, &edges, FlowAxis::TopToBottom);
        assert_ne_eq(ports[0].0, ports[1].0);
    }

    #[test]
    fn impossible_routes_are_reported_instead_of_drawing_through_nodes() {
        let nodes = vec![node("a", 0, 0, 7, 0), node("b", 0, 4, 7, 1)];
        let edges = vec![EdgeSpec::new(0, 1).with_label("blocked")];
        let plan = plan(&nodes, &edges, FlowAxis::TopToBottom);
        assert_eq!(plan.unrouted, vec![0]);
        assert!(plan.routes[0].is_none());
        assert_eq!(plan.labels_skipped, 1);
    }

    #[test]
    fn undersized_boxes_do_not_grow_detached_ports() {
        let nodes = vec![
            node("a", 10, 0, 3, 0),
            node("b", 0, 10, 7, 1),
            node("c", 20, 10, 7, 1),
        ];
        let edges = vec![EdgeSpec::new(0, 1), EdgeSpec::new(0, 2)];
        let plan = plan(&nodes, &edges, FlowAxis::TopToBottom);
        assert!(plan.unrouted.contains(&1));
        assert!(plan.routes[1].is_none());
    }

    #[test]
    fn shared_run_counts_ports_and_axes_after_a_crossing() {
        let routes = vec![
            expand_axes(&[(0, 3), (4, 3)]),
            expand_axes(&[(1, 2), (1, 5)]),
            expand_axes(&[(1, 3), (1, 6)]),
        ];
        assert_eq!(longest_shared_run(&routes), 3);
        assert_eq!(
            longest_shared_run(&[
                expand_axes(&[(1, 3), (1, 4)]),
                expand_axes(&[(1, 4), (1, 5)])
            ]),
            1
        );
    }

    fn assert_ne_eq(a: (i32, i32), b: (i32, i32)) {
        assert_ne!(a, b, "parallel edges must not share a port");
    }

    #[test]
    fn routes_do_not_share_a_corridor() {
        let nodes = vec![
            node("a", 20, 0, 7, 0),
            node("b", 0, 8, 6, 1),
            node("c", 20, 8, 6, 1),
            node("d", 40, 8, 6, 1),
        ];
        let edges = vec![
            EdgeSpec::new(0, 1),
            EdgeSpec::new(0, 2),
            EdgeSpec::new(0, 3),
        ];
        let plan = plan(&nodes, &edges, FlowAxis::TopToBottom);
        assert!(plan.unrouted.is_empty(), "{:?}", plan.unrouted);
        assert_eq!(plan.shared_run, 0);
        for route in plan.routes.iter().flatten() {
            assert!(route.points.len() >= 2);
        }
    }

    #[test]
    fn a_two_cell_detour_beats_a_bridge() {
        const { assert!(CROSSING_COST > 4 * STEP_COST + 4 * TURN_COST) };
        let nodes = vec![node("a", 10, 0, 4, 0), node("b", 0, 40, 4, 1)];
        let mut grid = Grid::new(&nodes, 2);
        grid.claim(&[(2, 10), (8, 10)]);
        let route = grid
            .route((7, 5), 2, (7, 15), 2, Search::default(), 99)
            .expect("a route exists around the wall");
        assert!(
            !route.contains(&(7, 10)),
            "the bridge cell must be left alone: {route:?}"
        );
        assert!(
            route.iter().any(|&(x, _)| x >= 9),
            "expected the route to go around the wall end: {route:?}"
        );
        let cells = route_cells(&route);
        assert!(
            cells.len() > 11,
            "expected a detour, got {} cells for an 11-cell run",
            cells.len()
        );
    }

    #[test]
    fn crossings_are_counted_once_per_bridge_cell() {
        let crossing = vec![
            expand_axes(&[(0, 3), (4, 3)]),
            expand_axes(&[(1, 2), (1, 5)]),
        ];
        let none: HashSet<(i32, i32)> = HashSet::new();
        assert_eq!(count_crossings(&crossing, &none), (1, 0));
        let parallel = vec![
            expand_axes(&[(0, 3), (4, 3)]),
            expand_axes(&[(0, 4), (4, 4)]),
        ];
        assert_eq!(count_crossings(&parallel, &none), (0, 0));
        let twice = vec![expand_axes(&[(0, 3), (8, 3), (8, 6), (4, 6), (4, 2)])];
        assert_eq!(
            count_crossings(&twice, &none),
            (0, 0),
            "one route cannot bridge itself"
        );
        let two_bridges = vec![
            expand_axes(&[(0, 3), (8, 3)]),
            expand_axes(&[(2, 0), (2, 9)]),
            expand_axes(&[(6, 0), (6, 9)]),
        ];
        assert_eq!(count_crossings(&two_bridges, &none), (2, 0));
    }

    #[test]
    fn ports_follow_the_far_endpoint_order() {
        let nodes = vec![
            node("s", 20, 0, 9, 0),
            node("t1", 0, 10, 4, 1),
            node("t2", 20, 10, 4, 1),
            node("t3", 40, 10, 4, 1),
        ];
        let edges = vec![
            EdgeSpec::new(0, 3),
            EdgeSpec::new(0, 1),
            EdgeSpec::new(0, 2),
        ];
        let (ports, _) = assign_ports(&nodes, &edges, FlowAxis::TopToBottom);
        assert!(
            ports[1].0.0 < ports[2].0.0 && ports[2].0.0 < ports[0].0.0,
            "source ports braid: {:?}",
            ports.iter().map(|pair| pair.0).collect::<Vec<_>>()
        );
    }

    #[test]
    fn labels_avoid_node_boxes() {
        let nodes = vec![node("a", 10, 0, 8, 0), node("b", 10, 8, 8, 1)];
        let edges = vec![EdgeSpec::new(0, 1).with_label("writes")];
        let plan = plan(&nodes, &edges, FlowAxis::TopToBottom);
        let anchor = plan.routes[0].as_ref().unwrap().label.unwrap();
        let len = "writes".len() as i32;
        for x in anchor.0 - len / 2..=anchor.0 + len / 2 {
            for node in &nodes {
                assert!(!node.contains(x, anchor.1), "label covers a node");
            }
        }
    }

    fn ring(node: &NodeBox, cell: (i32, i32)) -> i32 {
        ring_of(node, cell.0, cell.1)
    }

    #[test]
    fn a_long_run_moves_out_of_an_unrelated_box_margin() {
        let nodes = vec![
            node("a", 0, 0, 6, 0),
            node("b", 0, 30, 6, 1),
            node("c", 3, 8, 10, 1),
        ];
        let edges = vec![EdgeSpec::new(0, 1)];
        let plan = plan(&nodes, &edges, FlowAxis::TopToBottom);
        assert!(plan.unrouted.is_empty(), "{:?}", plan.unrouted);
        assert_eq!(
            plan.passes_near_unrelated_node, 0,
            "the run still hugs c: {:?}",
            plan.near_misses
        );
        assert!(plan.near_misses.is_empty());
        let points = &plan.routes[0].as_ref().expect("route").points;
        assert!(
            points.iter().any(|&(x, _)| x == 0),
            "expected the corridor to step out to the free lane: {points:?}"
        );
    }

    #[test]
    fn a_hug_with_no_way_past_is_named_not_hidden() {
        let nodes = vec![node("a", 0, 0, 4, 0), node("b", 0, 12, 4, 1), node("c", 5, 4, 9, 1)];
        let edges = vec![EdgeSpec::new(0, 1)];
        let mut routes: Vec<Option<Planned>> = vec![None];
        routes[0] = Some(Planned {
            points: vec![(3, 3), (3, 10)],
            ..Planned::default()
        });
        for cell in [(3, 3), (3, 4), (3, 5)] {
            assert_eq!(ring(&nodes[2], cell), 2, "the fixture must hug at ring 2");
        }
        let (total, misses) = measure_near_misses(&nodes, &edges, &routes);
        assert_eq!(total, 6, "{misses:?}");
        assert_eq!(misses.len(), 1);
        assert_eq!(misses[0].node, "c");
        assert_eq!(misses[0].ring, 2);
        assert!(!misses[0].bus, "a plain edge is not a trunk bus");
        let line = misses[0].line();
        assert!(line.starts_with("near-miss: route e0"), "{line}");
        assert!(line.contains("node 'c'"), "{line}");
    }

    #[test]
    fn a_route_may_run_alongside_its_own_boxes() {
        let nodes = vec![node("a", 0, 0, 6, 0), node("b", 0, 10, 6, 1)];
        let edges = vec![EdgeSpec::new(0, 1)];
        let plan = plan(&nodes, &edges, FlowAxis::TopToBottom);
        assert_eq!(plan.passes_near_unrelated_node, 0);
        assert!(plan.near_misses.is_empty());
    }

    #[test]
    fn a_fallen_back_label_gets_a_gutter_at_the_cell_it_took() {
        let nodes = vec![node("a", 0, 0, 6, 0), node("b", 0, 10, 6, 1)];
        let edges = vec![EdgeSpec::new(0, 1).with_label("wide label")];
        let mut plan = Plan {
            ambiguous_labels: vec![(0, "wide label".to_string())],
            routes: vec![Some(Planned {
                label: Some((12, 5)),
                ..Planned::default()
            })],
            ..Plan::default()
        };
        let slots: HashMap<usize, LabelSlot> = HashMap::new();
        let wanted = synthesized_slots(&edges, &plan, &slots);
        assert_eq!(
            wanted.get(&0),
            Some(&LabelSlot {
                anchor: (12, 5),
                width: 10
            }),
            "the band must reserve the cell the text took"
        );
        assert!(synthesized_slots(&edges, &plan, &wanted).is_empty());
        let stale: HashMap<usize, LabelSlot> = HashMap::from([(
            0,
            LabelSlot {
                anchor: (2, 2),
                width: 10,
            },
        )]);
        assert_eq!(
            synthesized_slots(&edges, &plan, &stale)
                .get(&0)
                .map(|slot| slot.anchor),
            Some((12, 5))
        );
        plan.ambiguous_labels.clear();
        assert!(synthesized_slots(&edges, &plan, &slots).is_empty());
    }

    #[test]
    fn an_undrawn_route_outranks_an_unowned_label() {
        let owned = Plan {
            labels_placed: 1,
            labels_total: 1,
            ..Plan::default()
        };
        let unowned = Plan {
            labels_placed: 1,
            labels_total: 1,
            labels_ambiguous: 1,
            labels_leadered: 1,
            ..Plan::default()
        };
        let unrouted = Plan {
            unrouted: vec![0],
            ..Plan::default()
        };
        assert!(ownership_score(&owned) < ownership_score(&unowned));
        assert!(ownership_score(&unowned) < ownership_score(&unrouted));
    }

    #[test]
    fn span_distance_measures_every_character_not_the_centre() {
        let span = (0, 11, 4);
        let touching = [(11, 5)];
        assert_eq!(span_distance(span.0, span.1, span.2, &touching), 1);
        let under: Vec<(i32, i32)> = (0..=11).map(|x| (x, 5)).collect();
        assert_eq!(span_distance(span.0, span.1, span.2, &under), 1);
        assert_eq!(nearest_centre(&touching, 6, 4), 6);
        assert_eq!(span_distance(span.0, span.1, span.2, &[(40, 40)]), 36);
    }

    fn nearest_centre(cells: &[(i32, i32)], cx: i32, cy: i32) -> i32 {
        cells
            .iter()
            .map(|&(x, y)| (x - cx).abs() + (y - cy).abs())
            .min()
            .unwrap_or(i32::MAX)
    }

    #[test]
    fn a_leader_tick_joins_the_text_to_its_run_or_stays_empty() {
        let none: HashSet<(i32, i32)> = HashSet::new();
        let tick = leader_tick(0, 11, 4, &[(5, 6)], &none);
        assert_eq!(tick, vec![(5, 5)]);
        let tick = leader_tick(0, 11, 4, &[(13, 4)], &none);
        assert_eq!(tick, vec![(12, 4)]);
        assert!(leader_tick(0, 11, 4, &[(14, 6)], &none).is_empty());
        let mut drawn: HashSet<(i32, i32)> = HashSet::new();
        drawn.insert((5, 5));
        assert!(leader_tick(0, 11, 4, &[(5, 6)], &drawn).is_empty());
    }

    #[test]
    fn a_label_keeps_out_of_a_foreign_routes_ring() {
        let nodes = vec![
            node("a", 0, 0, 6, 0),
            node("b", 0, 14, 6, 1),
            node("c", 16, 0, 6, 0),
            node("d", 16, 14, 6, 1),
        ];
        let edges = vec![
            EdgeSpec::new(0, 1).with_label("one story"),
            EdgeSpec::new(2, 3),
        ];
        let plan = plan(&nodes, &edges, FlowAxis::TopToBottom);
        assert_eq!(plan.labels_placed, 1, "{:?}", plan.skipped_labels);
        assert_eq!(
            plan.labels_ambiguous, 0,
            "an owned label: {:?}",
            plan.ambiguous_labels
        );
        let anchor = plan.routes[0].as_ref().and_then(|route| route.label).unwrap();
        let len = "one story".chars().count() as i32;
        let lo = anchor.0 - len / 2;
        let own: Vec<(i32, i32)> = plan.routes[0].as_ref().map(|r| route_cells(&r.points)).unwrap_or_default();
        let others: Vec<(i32, i32)> = plan
            .routes
            .iter()
            .skip(1)
            .flatten()
            .flat_map(|route| route_cells(&route.points))
            .collect();
        let own_d = span_distance(lo, lo + len - 1, anchor.1, &own);
        assert!(
            own_d <= OWN_REACH,
            "the text must sit within {OWN_REACH} cells of own run, got {own_d}"
        );
        let other_d = span_distance(lo, lo + len - 1, anchor.1, &others);
        assert!(
            other_d >= FOREIGN_REACH,
            "a foreign route reaches the text's reading band: {other_d}"
        );
    }
}
