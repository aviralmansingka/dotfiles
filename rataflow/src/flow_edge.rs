use crate::ANIMATION_STEP_MS;
use rataflow::{EdgeContent, EdgePathContext, EdgeRenderContext, Path, Position, StepEdge};
use ratatui::buffer::Buffer;
use ratatui::layout::Rect;
use ratatui::style::{Color, Style};
use std::collections::HashSet;

const MIN_DOT_SPACING: f64 = 7.0;

const DOT_SPACING_PER_SPEED: f64 = 3.0;

const DOT: char = '●';

pub const MIN_DOT_CELLS: usize = 3;

pub const DEFAULT_FLOW_RATE: f64 = 0.5;

pub const DEFAULT_DURATION_MS: u64 = 2000;

#[derive(Debug, Clone)]
pub struct Route {
    pub points: Vec<(f64, f64)>,
    pub src: rataflow::HandlePosition,
    pub tgt: rataflow::HandlePosition,
    pub label: Option<(f64, f64)>,
    pub junctions: Vec<(f64, f64)>,
    pub dot_cells: Vec<(f64, f64)>,
    pub detached_src: bool,
    pub label_leader: Vec<(f64, f64)>,
}

impl Route {
    pub fn new(
        points: Vec<(f64, f64)>,
        src: rataflow::HandlePosition,
        tgt: rataflow::HandlePosition,
        label: Option<(f64, f64)>,
    ) -> Self {
        Self {
            points,
            src,
            tgt,
            label,
            junctions: Vec::new(),
            dot_cells: Vec::new(),
            detached_src: false,
            label_leader: Vec::new(),
        }
    }

    pub fn with_junctions(mut self, junctions: Vec<(f64, f64)>) -> Self {
        self.junctions = junctions;
        self
    }

    pub fn with_dot_cells(mut self, dot_cells: Vec<(f64, f64)>) -> Self {
        self.dot_cells = dot_cells;
        self
    }

    pub fn with_detached_src(mut self, detached: bool) -> Self {
        self.detached_src = detached;
        self
    }

    pub fn with_label_leader(mut self, cells: Vec<(f64, f64)>) -> Self {
        self.label_leader = cells;
        self
    }

    pub fn translate(&mut self, dx: f64, dy: f64) {
        let shift = |cell: &mut (f64, f64)| {
            cell.0 += dx;
            cell.1 += dy;
        };
        self.points.iter_mut().for_each(shift);
        self.junctions.iter_mut().for_each(shift);
        self.dot_cells.iter_mut().for_each(shift);
        self.label_leader.iter_mut().for_each(shift);
        if let Some(label) = self.label.as_mut() {
            shift(label);
        }
    }

    pub fn bounds(&self) -> Option<(f64, f64, f64, f64)> {
        let mut bounds: Option<(f64, f64, f64, f64)> = None;
        let mut grow = |x: f64, y: f64| {
            bounds = Some(match bounds {
                None => (x, y, x, y),
                Some((x0, y0, x1, y1)) => (x0.min(x), y0.min(y), x1.max(x), y1.max(y)),
            });
        };
        for &(x, y) in self.points.iter().chain(self.dot_cells.iter()) {
            grow(x, y);
        }
        if let Some((x, y)) = self.label {
            grow(x, y);
        }
        bounds
    }

    pub fn origin_cell(&self) -> Option<(f64, f64)> {
        origin_cell(&self.points, &self.junctions)
    }

    pub fn dot_span(&self, to_terminal: impl Fn(f64, f64) -> (i32, i32)) -> Vec<(i32, i32)> {
        let mut span: Vec<(i32, i32)> = Vec::new();
        if let Some((x, y)) = self.origin_cell() {
            span.push(to_terminal(x, y));
        }
        for &(x, y) in &self.dot_cells {
            let cell = to_terminal(x, y);
            if span.last() != Some(&cell) {
                span.push(cell);
            }
        }
        span
    }
}

pub fn origin_cell(points: &[(f64, f64)], junctions: &[(f64, f64)]) -> Option<(f64, f64)> {
    points
        .iter()
        .find(|cell| !junctions.contains(cell))
        .copied()
}

#[derive(Debug, Clone, Copy, Default, PartialEq)]
pub enum Timing {
    #[default]
    Static,
    Constant(f64),
    SameArrival { duration_ms: u64 },
}

impl Timing {
    pub fn is_same_arrival(self) -> bool {
        matches!(self, Timing::SameArrival { .. })
    }

    pub fn duration_ms(self) -> Option<u64> {
        match self {
            Timing::SameArrival { duration_ms } => Some(duration_ms),
            _ => None,
        }
    }

    pub fn rate(self) -> Option<f64> {
        match self {
            Timing::Constant(rate) => Some(rate),
            _ => None,
        }
    }
}

pub fn dot_index(cells: usize, timing: Timing, phase: usize) -> Option<usize> {
    if cells < MIN_DOT_CELLS {
        return None;
    }
    let last = cells - 1;
    let index = match timing {
        Timing::Static => 0,
        Timing::Constant(rate) => {
            let travelled = (phase as f64 * rate.max(0.0)).floor();
            if travelled < 1.0 {
                0
            } else {
                (travelled as usize) % last
            }
        }
        Timing::SameArrival { duration_ms } => {
            let steps = (duration_ms / ANIMATION_STEP_MS).max(1) as usize;
            let step = phase % (steps + 1);
            (step * last + steps / 2) / steps
        }
    };
    Some(index.min(last))
}

fn dot_period(cells: usize) -> usize {
    (cells / 3).clamp(MIN_DOT_CELLS, MIN_DOT_SPACING as usize)
}

#[derive(Debug, Clone, Copy, Default, PartialEq, Eq)]
pub enum DotMode {
    #[default]
    Periodic,
    None,
    Single,
}

#[derive(Debug, Clone, Default)]
pub struct FlowEdge {
    step: StepEdge,
    timing: Timing,
    phase: usize,
    route: Option<Route>,
    dots: DotMode,
    dashed: bool,
    dot_color: Option<Color>,
}

impl FlowEdge {
    pub fn plain() -> Self {
        Self::default()
    }

    pub fn constant(rate: f64) -> Self {
        Self {
            timing: Timing::Constant(rate),
            ..Self::default()
        }
    }

    pub fn same_arrival(duration_ms: u64) -> Self {
        Self {
            timing: Timing::SameArrival { duration_ms },
            ..Self::default()
        }
    }

    pub fn with_duration_ms(mut self, duration_ms: u64) -> Self {
        self.timing = Timing::SameArrival { duration_ms };
        self
    }

    pub fn with_dots(mut self, dots: DotMode) -> Self {
        self.dots = dots;
        self
    }

    pub fn with_dashed(mut self, dashed: bool) -> Self {
        self.dashed = dashed;
        self
    }

    pub fn with_dot_color(mut self, color: Option<Color>) -> Self {
        self.dot_color = color;
        self
    }

    pub fn set_dot_color(&mut self, color: Option<Color>) {
        self.dot_color = color;
    }

    pub fn route(&self) -> Option<&Route> {
        self.route.as_ref()
    }

    pub fn dot_color(&self) -> Option<Color> {
        self.dot_color
    }

    pub fn dots_mode(&self) -> DotMode {
        self.dots
    }

    pub fn is_flowing(&self) -> bool {
        !matches!(self.timing, Timing::Static)
    }

    pub fn timing(&self) -> Timing {
        self.timing
    }

    pub fn same_arrival_ms(&self) -> Option<u64> {
        self.timing.duration_ms()
    }

    pub fn dashed(&self) -> bool {
        self.dashed
    }

    pub fn with_route(mut self, route: Route) -> Self {
        self.route = Some(route);
        self
    }

    pub fn set_route(&mut self, route: Route) {
        self.route = Some(route);
    }

    pub fn set_phase(&mut self, phase: usize) {
        self.phase = phase;
    }

    pub fn label_cell(&self) -> Option<(f64, f64)> {
        self.route.as_ref().and_then(|route| route.label)
    }

    pub fn planned(&self) -> Option<&Route> {
        self.route.as_ref()
    }

    pub fn translate(&mut self, dx: f64, dy: f64) {
        if let Some(route) = self.route.as_mut() {
            route.translate(dx, dy);
        }
    }
}

impl EdgeContent for FlowEdge {
    fn compute_path(&self, ctx: &EdgePathContext) -> Path {
        match self.route {
            Some(ref route) if route_points_apply(route, ctx) => Path::new(
                route
                    .points
                    .iter()
                    .map(|&(x, y)| Position::new(x, y))
                    .collect(),
                route.src,
                route.tgt,
            ),
            _ => self.step.compute_path(ctx),
        }
    }

    fn render(&self, ctx: &EdgeRenderContext, buf: &mut Buffer) {
        let palette = ctx.theme.palette();
        let stroke = Style::default().fg(if ctx.selected {
            palette.accent
        } else {
            edge_stroke()
        });
        let Some(path) = terminal_path(ctx) else {
            self.step.render(ctx, buf);
            return;
        };
        let junctions: HashSet<(i32, i32)> = self
            .route
            .as_ref()
            .map(|route| {
                route
                    .junctions
                    .iter()
                    .map(|&(x, y)| ctx.world_to_terminal(Position::new(x, y)))
                    .collect()
            })
            .unwrap_or_default();
        draw_line(&path, stroke, self.dashed, &junctions, buf);

        let arrow = arrow_cell(&path).filter(|&(cell, _)| in_area(buf.area, cell));
        let dot_style = Style::default().fg(self.dot_color.unwrap_or(palette.accent));
        let cells: Vec<(i32, i32)> = self
            .route
            .as_ref()
            .map(|route| route.dot_span(|x, y| ctx.world_to_terminal(Position::new(x, y))))
            .unwrap_or_default();
        let junction_cells: Vec<(i32, i32)> = junctions.iter().copied().collect();
        let head = arrow.map(|(cell, _)| cell);
        let animatable = cells.len() >= MIN_DOT_CELLS && !matches!(self.timing, Timing::Static);
        match self.dots {
            DotMode::None => {}
            DotMode::Single => {
                if let Some(index) = dot_index(cells.len(), self.timing, self.phase) {
                    draw_single_dot(&cells, index, dot_style, head, buf);
                }
            }
            DotMode::Periodic => match self.timing {
                Timing::Static => {}
                Timing::Constant(rate) if animatable => {
                    draw_dots(
                        &path,
                        &junction_cells,
                        rate,
                        self.phase,
                        dot_style,
                        head,
                        buf,
                    );
                }
                Timing::Constant(_) => {}
                Timing::SameArrival { .. } => {
                    draw_same_arrival_dots(&cells, self.timing, self.phase, dot_style, head, buf);
                }
            },
        }

        if let Some((cell, dir)) = arrow {
            buf[(cell.0 as u16, cell.1 as u16)]
                .set_char(arrow_char(dir))
                .set_style(stroke);
        }

        if let Some(anchor) = self.label_cell() {
            let leader = self
                .route
                .as_ref()
                .map(|r| r.label_leader.clone())
                .unwrap_or_default();
            for &(cx, cy) in &leader {
                let (tx, ty) = ctx.world_to_terminal(Position::new(cx, cy));
                if in_area(buf.area, (tx, ty)) {
                    buf[(tx as u16, ty as u16)]
                        .set_char('·')
                        .set_style(stroke);
                }
            }
            let (lx, ly) = ctx.world_to_terminal(Position::new(anchor.0, anchor.1));
            if let Some(label) = ctx.label {
                draw_label(
                    label,
                    lx,
                    ly,
                    Style::default().fg(palette.text),
                    buf.area,
                    buf,
                );
            }
        }
    }
}

pub fn edge_stroke() -> Color {
    Color::Rgb(124, 111, 100)
}

fn route_points_apply(route: &Route, ctx: &EdgePathContext) -> bool {
    let (Some(&first), Some(&last)) = (route.points.first(), route.points.last()) else {
        return false;
    };
    let source_ok = route.detached_src || on_side(first, &ctx.source_bounds, route.src);
    source_ok
        && match ctx.target_bounds {
            Some(ref bounds) => on_side(last, bounds, route.tgt),
            None => false,
        }
}

fn on_side(point: (f64, f64), bounds: &rataflow::Rect, side: rataflow::HandlePosition) -> bool {
    let (x0, y0) = (bounds.position.x, bounds.position.y);
    let (w, h) = (bounds.dimensions.width, bounds.dimensions.height);
    let near = |a: f64, b: f64| (a - b).abs() < 0.9;
    match side {
        rataflow::HandlePosition::Top => {
            near(point.1, y0 - 1.0) && point.0 >= x0 - 0.5 && point.0 <= x0 + w + 0.5
        }
        rataflow::HandlePosition::Bottom => {
            near(point.1, y0 + h) && point.0 >= x0 - 0.5 && point.0 <= x0 + w + 0.5
        }
        rataflow::HandlePosition::Left => {
            near(point.0, x0 - 1.0) && point.1 >= y0 - 0.5 && point.1 <= y0 + h + 0.5
        }
        rataflow::HandlePosition::Right => {
            near(point.0, x0 + w) && point.1 >= y0 - 0.5 && point.1 <= y0 + h + 0.5
        }
    }
}

fn terminal_path(ctx: &EdgeRenderContext) -> Option<Vec<(i32, i32)>> {
    let points: Vec<(i32, i32)> = ctx
        .path
        .points
        .iter()
        .map(|p| ctx.world_to_terminal(*p))
        .collect();
    if points.len() < 2 {
        return None;
    }
    if points.windows(2).any(|w| {
        let (from, to) = (w[0], w[1]);
        from != to && (from.0 != to.0 && from.1 != to.1)
    }) {
        return None;
    }
    let mut out: Vec<(i32, i32)> = Vec::with_capacity(points.len());
    for point in points {
        if out.last() != Some(&point) {
            out.push(point);
        }
    }
    (out.len() >= 2).then_some(out)
}

fn step_dir(from: (i32, i32), to: (i32, i32)) -> usize {
    if to.0 > from.0 {
        1
    } else if to.0 < from.0 {
        3
    } else if to.1 > from.1 {
        2
    } else {
        0
    }
}

const U_BIT: u8 = 1;
const R_BIT: u8 = 2;
const D_BIT: u8 = 4;
const L_BIT: u8 = 8;

fn dir_bit(dir: usize) -> u8 {
    match dir {
        0 => U_BIT,
        1 => R_BIT,
        2 => D_BIT,
        _ => L_BIT,
    }
}

fn draw_line(
    points: &[(i32, i32)],
    style: Style,
    dashed: bool,
    junctions: &HashSet<(i32, i32)>,
    buf: &mut Buffer,
) {
    let area = buf.area;
    let mut bits: Vec<((i32, i32), u8)> = Vec::new();
    for w in points.windows(2) {
        let (from, to) = (w[0], w[1]);
        let dir = step_dir(from, to);
        let (dx, dy) = ((to.0 - from.0).signum(), (to.1 - from.1).signum());
        let len = (to.0 - from.0).abs() + (to.1 - from.1).abs();
        let back = dir_bit((dir + 2) % 4);
        let ahead = dir_bit(dir);
        for step in 0..=len {
            let cell = (from.0 + dx * step, from.1 + dy * step);
            if !in_area(area, cell) {
                continue;
            }
            let mut bit = 0;
            if step > 0 {
                bit |= back;
            }
            if step < len {
                bit |= ahead;
            }
            match bits.iter_mut().find(|(existing, _)| *existing == cell) {
                Some(entry) => entry.1 |= bit,
                None => bits.push((cell, bit)),
            }
        }
    }
    for (cell, add) in bits {
        merge_cell(cell, add, style, dashed, junctions, buf);
    }
}

fn merge_cell(
    cell: (i32, i32),
    add: u8,
    style: Style,
    dashed: bool,
    junctions: &HashSet<(i32, i32)>,
    buf: &mut Buffer,
) {
    let current = buf[(cell.0 as u16, cell.1 as u16)].symbol().to_string();
    if current.chars().any(|ch| ch.is_alphanumeric()) {
        return;
    }
    let existing = symbol_bits(&current);
    let glyph = if junctions.contains(&cell) {
        glyph_for(existing | add)
    } else if existing != 0 || current == "●" || current == "⌒" {
        '⌒'
    } else if dashed && add & (U_BIT | D_BIT) == 0 {
        '╌'
    } else if dashed && add & (L_BIT | R_BIT) == 0 {
        '╎'
    } else {
        glyph_for(add)
    };
    buf[(cell.0 as u16, cell.1 as u16)]
        .set_char(glyph)
        .set_style(style);
}

fn symbol_bits(symbol: &str) -> u8 {
    match symbol {
        "─" | "╌" => L_BIT | R_BIT,
        "│" | "╎" => U_BIT | D_BIT,
        "╭" => R_BIT | D_BIT,
        "╮" => L_BIT | D_BIT,
        "╯" => L_BIT | U_BIT,
        "╰" => R_BIT | U_BIT,
        "┬" => L_BIT | R_BIT | D_BIT,
        "┴" => L_BIT | R_BIT | U_BIT,
        "├" => U_BIT | D_BIT | R_BIT,
        "┤" => U_BIT | D_BIT | L_BIT,
        "┼" => L_BIT | R_BIT | U_BIT | D_BIT,
        _ => 0,
    }
}

fn glyph_for(bits: u8) -> char {
    match bits {
        b if b == (L_BIT | R_BIT) => '─',
        b if b == (U_BIT | D_BIT) => '│',
        b if b == L_BIT || b == R_BIT => '─',
        b if b == U_BIT || b == D_BIT => '│',
        b if b == (L_BIT | D_BIT) => '╮',
        b if b == (L_BIT | U_BIT) => '╯',
        b if b == (R_BIT | D_BIT) => '╭',
        b if b == (R_BIT | U_BIT) => '╰',
        b if b == (L_BIT | R_BIT | D_BIT) => '┬',
        b if b == (L_BIT | R_BIT | U_BIT) => '┴',
        b if b == (U_BIT | D_BIT | R_BIT) => '├',
        b if b == (U_BIT | D_BIT | L_BIT) => '┤',
        _ => '┼',
    }
}

fn arrow_cell(points: &[(i32, i32)]) -> Option<((i32, i32), usize)> {
    let last = *points.last()?;
    let prev = *points.get(points.len().saturating_sub(2))?;
    if last == prev {
        return None;
    }
    Some((last, step_dir(prev, last)))
}

fn arrow_char(dir: usize) -> char {
    match dir {
        0 => '▲',
        1 => '▶',
        2 => '▼',
        _ => '◀',
    }
}

fn draw_single_dot(
    cells: &[(i32, i32)],
    index: usize,
    style: Style,
    arrow: Option<(i32, i32)>,
    buf: &mut Buffer,
) {
    let Some(&cell) = cells.get(index) else {
        return;
    };
    if !in_area(buf.area, cell) || Some(cell) == arrow {
        return;
    }
    let (ux, uy) = (cell.0 as u16, cell.1 as u16);
    let current = buf[(ux, uy)].symbol();
    if current == "⌒" || symbol_bits(current).count_ones() >= 3 {
        return;
    }
    buf[(ux, uy)].set_char(DOT).set_style(style);
}

fn draw_same_arrival_dots(
    cells: &[(i32, i32)],
    timing: Timing,
    phase: usize,
    style: Style,
    arrow: Option<(i32, i32)>,
    buf: &mut Buffer,
) {
    let Some(lead) = dot_index(cells.len(), timing, phase) else {
        return;
    };
    let period = dot_period(cells.len());
    let mut index = lead;
    while index < cells.len() {
        draw_single_dot(cells, index, style, arrow, buf);
        index += period;
    }
}

fn draw_dots(
    points: &[(i32, i32)],
    junctions: &[(i32, i32)],
    speed: f64,
    phase: usize,
    style: Style,
    arrow: Option<(i32, i32)>,
    buf: &mut Buffer,
) {
    let area = buf.area;
    let origin = origin_cell(
        &points
            .iter()
            .map(|&(x, y)| (x as f64, y as f64))
            .collect::<Vec<_>>(),
        &junctions
            .iter()
            .map(|&(x, y)| (x as f64, y as f64))
            .collect::<Vec<_>>(),
    )
    .map(|(x, y)| (x as i32, y as i32));
    let behind = points
        .iter()
        .take_while(|cell| junctions.contains(cell))
        .count() as i32;
    let offset = phase as f64 * speed;
    let total: i32 = points
        .windows(2)
        .map(|w| (w[1].0 - w[0].0).abs() + (w[1].1 - w[0].1).abs())
        .sum();
    let mut spacing = MIN_DOT_SPACING.max(DOT_SPACING_PER_SPEED * speed);
    if spacing > total as f64 / 2.0 {
        spacing = (total as f64 / 2.0).max(speed * 1.5 + 0.5);
    }
    let first = points[0];
    let last = *points.last().expect("checked len >= 2");
    let corners: HashSet<(i32, i32)> = points
        .iter()
        .skip(1)
        .take(points.len().saturating_sub(2))
        .copied()
        .collect();
    let mut traveled: i32 = 0;
    for w in points.windows(2) {
        let (from, to) = (w[0], w[1]);
        let len = (to.0 - from.0).abs() + (to.1 - from.1).abs();
        let (dx, dy) = ((to.0 - from.0).signum(), (to.1 - from.1).signum());
        for step in 0..len {
            let cell = (from.0 + dx * step, from.1 + dy * step);
            let distance = traveled + step - behind;
            let is_origin = Some(cell) == origin;
            if (cell == first && !is_origin) || cell == last || Some(cell) == arrow {
                continue;
            }
            if corners.contains(&cell) && !is_origin {
                continue;
            }
            let on_dot = (distance as f64 - offset).rem_euclid(spacing) < 1.0;
            if !on_dot || !in_area(area, cell) {
                continue;
            }
            let ux = cell.0 as u16;
            let uy = cell.1 as u16;
            if !is_origin
                && (buf[(ux, uy)].symbol() == "⌒"
                    || symbol_bits(buf[(ux, uy)].symbol()).count_ones() >= 3)
            {
                continue;
            }
            buf[(ux, uy)].set_char(DOT).set_style(style);
        }
        traveled += len;
    }
}

fn in_area(area: Rect, cell: (i32, i32)) -> bool {
    cell.0 >= area.x as i32
        && cell.0 < (area.x + area.width) as i32
        && cell.1 >= area.y as i32
        && cell.1 < (area.y + area.height) as i32
}

fn draw_label(label: &str, x: i32, y: i32, style: Style, area: Rect, buf: &mut Buffer) {
    let x_min = area.x as i32;
    let y_min = area.y as i32;
    let y_max = (area.y + area.height) as i32;
    if y < y_min || y >= y_max {
        return;
    }
    let char_count = label.chars().count() as i32;
    let line_x = x - char_count / 2;
    let clip_start = (x_min - line_x).max(0) as usize;
    if clip_start >= char_count as usize {
        return;
    }
    let clipped: String = label.chars().skip(clip_start).collect();
    if !clipped.is_empty() {
        buf.set_string(line_x.max(x_min) as u16, y as u16, &clipped, style);
    }
}

#[cfg(test)]
mod tests {
    use super::*;

    #[test]
    fn corners_merge_from_connectivity() {
        let mut bits = R_BIT;
        bits |= D_BIT;
        assert_eq!(glyph_for(bits), '╭');
        assert_eq!(glyph_for(R_BIT | U_BIT), '╰');
        assert_eq!(glyph_for(L_BIT | D_BIT), '╮');
        assert_eq!(glyph_for(U_BIT | L_BIT), '╯');
    }

    #[test]
    fn crossings_and_tees_are_distinct() {
        assert_eq!(glyph_for(L_BIT | R_BIT | U_BIT | D_BIT), '┼');
        assert_eq!(glyph_for(L_BIT | R_BIT | D_BIT), '┬');
        assert_eq!(glyph_for(U_BIT | D_BIT | R_BIT), '├');
    }

    #[test]
    fn crossings_are_bridges_in_both_draw_orders_even_with_dots() {
        let horizontal = [(1, 4), (9, 4)];
        let vertical = [(5, 1), (5, 8)];
        for (first, second) in [(horizontal, vertical), (vertical, horizontal)] {
            for phase in 0..10 {
                let mut buf = Buffer::empty(Rect::new(0, 0, 12, 10));
                let style = Style::default().fg(edge_stroke());
                draw_line(&first, style, false, &HashSet::new(), &mut buf);
                draw_dots(&first, &[], 1.0, phase, style, None, &mut buf);
                draw_line(&second, style, false, &HashSet::new(), &mut buf);
                draw_dots(&second, &[], 1.0, phase, style, None, &mut buf);
                assert_eq!(buf[(5, 4)].symbol(), "⌒");
                assert!(
                    !buf.content
                        .iter()
                        .any(|c| matches!(c.symbol(), "┼" | "┬" | "┴" | "├" | "┤"))
                );
            }
        }
    }

    #[test]
    fn known_glyphs_round_trip() {
        for (symbol, bits) in [
            ("─", L_BIT | R_BIT),
            ("│", U_BIT | D_BIT),
            ("╭", R_BIT | D_BIT),
            ("╯", L_BIT | U_BIT),
            ("└", 0),
            ("├", U_BIT | D_BIT | R_BIT),
        ] {
            assert_eq!(symbol_bits(symbol), bits, "{symbol}");
        }
    }

    #[test]
    fn arrows_point_along_the_last_segment() {
        assert_eq!(
            arrow_cell(&[(2, 2), (2, 3)]),
            Some(((2, 3), 2)),
            "short stems still have a head"
        );
        assert_eq!(arrow_char(0), '▲');
        assert_eq!(arrow_char(1), '▶');
        assert_eq!(arrow_char(2), '▼');
        assert_eq!(arrow_char(3), '◀');
    }

    #[test]
    fn same_arrival_dots_walk_the_span_by_progress() {
        let timing = Timing::SameArrival {
            duration_ms: DEFAULT_DURATION_MS,
        };
        let cells = 21;
        assert_eq!(dot_index(cells, timing, 0), Some(0));
        assert_eq!(dot_index(cells, timing, 10), Some(10));
        assert_eq!(dot_index(cells, timing, 20), Some(20));
        assert_eq!(dot_index(cells, timing, 21), Some(0), "then it wraps");

        let quick = Timing::SameArrival { duration_ms: 600 };
        assert_eq!(dot_index(cells, quick, 6), Some(20));
        assert_eq!(dot_index(cells, quick, 3), Some(10));
        assert_eq!(dot_index(cells, quick, 7), Some(0));

        let short = 5;
        let long = 25;
        for phase in 0..=20 {
            let a = dot_index(short, timing, phase).unwrap();
            let b = dot_index(long, timing, phase).unwrap();
            assert!(a < short && b < long);
        }
        assert_eq!(dot_index(short, timing, 20), Some(4));
        assert_eq!(dot_index(long, timing, 20), Some(24));
        assert_ne!(
            dot_index(short, timing, 4),
            dot_index(long, timing, 4),
            "intermediate steps differ by span"
        );
    }

    #[test]
    fn a_constant_route_advances_by_its_rate_and_skips_the_arrowhead() {
        let legacy = Timing::Constant(1.0);
        assert!(!legacy.is_same_arrival());
        assert_eq!(legacy.duration_ms(), None);
        assert_eq!(legacy.rate(), Some(1.0));
        let cells = 10;
        assert_eq!(dot_index(cells, legacy, 0), Some(0));
        assert_eq!(dot_index(cells, legacy, 1), Some(1));
        assert_eq!(dot_index(cells, legacy, 9), Some(0), "never the head cell");
        let slow = Timing::Constant(DEFAULT_FLOW_RATE);
        assert_eq!(DEFAULT_FLOW_RATE, 0.5);
        assert_eq!(dot_index(cells, slow, 0), Some(0));
        assert_eq!(dot_index(cells, slow, 1), Some(0));
        assert_eq!(dot_index(cells, slow, 2), Some(1));
        assert_eq!(dot_index(cells, slow, 8), Some(4));
        let same_arrival = Timing::SameArrival { duration_ms: 600 };
        assert!(same_arrival.is_same_arrival());
        assert_eq!(same_arrival.duration_ms(), Some(600));
        assert_eq!(same_arrival.rate(), None);
        assert_ne!(
            dot_index(cells, same_arrival, 1),
            Some(1),
            "the constant mode and the opt-in must not agree"
        );
    }

    #[test]
    fn a_span_too_short_to_animate_has_no_dot_index() {
        let timing = Timing::SameArrival {
            duration_ms: DEFAULT_DURATION_MS,
        };
        assert_eq!(dot_index(0, timing, 0), None);
        assert_eq!(dot_index(1, timing, 0), None);
        assert_eq!(dot_index(2, timing, 0), None);
        assert_eq!(dot_index(3, timing, 0), Some(0));
        assert_eq!(MIN_DOT_CELLS, 3);
    }
}
