import type { Anchor, FlowEdge, Point, Rect, RouteSpec, WireGeometry, WireLabel, ZoneGeometry, FlowZone } from "./types";

// 箱の位置（矩形）から、線（縦横の折れ線）・角の丸め・文字の位置・背景の面を求める。DOM には触らない

const EPS = 0.5;

export const center = (r: Rect): Point => ({ x: r.x + r.w / 2, y: r.y + r.h / 2 });

/** 箱の辺の上の点 */
export function anchorPoint(a: Anchor, rects: Map<string, Rect>): Point {
  const r = rects.get(a.node);
  if (!r) throw new Error(`flow: unknown node "${a.node}"`);
  const vertical = a.side === "left" || a.side === "right";
  const span = vertical ? r.h : r.w;
  const origin = vertical ? r.y : r.x;
  let along: number;
  const target = a.align ? rects.get(a.align) : undefined;
  if (target) along = vertical ? target.y + target.h / 2 : target.x + target.w / 2;
  else if (a.px !== undefined) along = a.px >= 0 ? origin + a.px : origin + span + a.px;
  else along = origin + span * (a.at ?? 0.5);
  // 辺からはみ出さない
  along = Math.min(Math.max(along, origin), origin + span);
  switch (a.side) {
    case "left":
      return { x: r.x, y: along };
    case "right":
      return { x: r.x + r.w, y: along };
    case "top":
      return { x: along, y: r.y };
    case "bottom":
      return { x: along, y: r.y + r.h };
  }
}

/** 同じ点・一直線上の点を除く */
export function simplify(points: Point[]): Point[] {
  const out: Point[] = [];
  for (const p of points) {
    const last = out[out.length - 1];
    if (last && Math.abs(last.x - p.x) < EPS && Math.abs(last.y - p.y) < EPS) continue;
    out.push(p);
  }
  for (let i = out.length - 2; i >= 1; i--) {
    const a = out[i - 1];
    const b = out[i];
    const c = out[i + 1];
    const sameX = Math.abs(a.x - b.x) < EPS && Math.abs(b.x - c.x) < EPS;
    const sameY = Math.abs(a.y - b.y) < EPS && Math.abs(b.y - c.y) < EPS;
    if (sameX || sameY) out.splice(i, 1);
  }
  return out;
}

const overlap = (a0: number, a1: number, b0: number, b1: number) => [Math.max(a0, b0), Math.min(a1, b1)] as const;

/** 2 つの箱の位置関係から引き方を決める（横に並ぶ → 横、縦に並ぶ → 縦、それ以外は Z 字） */
function autoRoute(from: Rect, to: Rect): Point[] {
  const [y0, y1] = overlap(from.y, from.y + from.h, to.y, to.y + to.h);
  const [x0, x1] = overlap(from.x, from.x + from.w, to.x, to.x + to.w);
  if (y1 - y0 >= 8) {
    const y = (y0 + y1) / 2;
    return from.x + from.w <= to.x ? [{ x: from.x + from.w, y }, { x: to.x, y }] : [{ x: from.x, y }, { x: to.x + to.w, y }];
  }
  if (x1 - x0 >= 8) {
    const x = (x0 + x1) / 2;
    return from.y + from.h <= to.y ? [{ x, y: from.y + from.h }, { x, y: to.y }] : [{ x, y: from.y }, { x, y: to.y + to.h }];
  }
  const a = center(from);
  const b = center(to);
  if (Math.abs(b.x - a.x) >= Math.abs(b.y - a.y)) {
    const sx = b.x > a.x ? from.x + from.w : from.x;
    const ex = b.x > a.x ? to.x : to.x + to.w;
    const mx = (sx + ex) / 2;
    return [{ x: sx, y: a.y }, { x: mx, y: a.y }, { x: mx, y: b.y }, { x: ex, y: b.y }];
  }
  const sy = b.y > a.y ? from.y + from.h : from.y;
  const ey = b.y > a.y ? to.y : to.y + to.h;
  const my = (sy + ey) / 2;
  return [{ x: a.x, y: sy }, { x: a.x, y: my }, { x: b.x, y: my }, { x: b.x, y: ey }];
}

/** 線の折れ線（始点 → 終点） */
export function routePoints(edge: FlowEdge, spec: RouteSpec | undefined, rects: Map<string, Rect>): Point[] {
  if (!spec || spec.shape === "auto") {
    const from = rects.get(edge.from);
    const to = rects.get(edge.to);
    if (!from || !to) throw new Error(`flow: edge "${edge.id}" has an unknown node`);
    return simplify(autoRoute(from, to));
  }
  const a = anchorPoint(spec.from, rects);
  const b = anchorPoint(spec.to, rects);
  const horizontalStart = spec.from.side === "left" || spec.from.side === "right";
  switch (spec.shape) {
    case "straight":
      return simplify(horizontalStart ? [a, { x: b.x, y: a.y }] : [a, { x: a.x, y: b.y }]);
    case "h":
      return simplify([a, { x: b.x, y: a.y }]);
    case "v":
      return simplify([a, { x: a.x, y: b.y }]);
    case "hv":
      return simplify([a, { x: b.x, y: a.y }, b]);
    case "vh":
      return simplify([a, { x: a.x, y: b.y }, b]);
    case "hvh": {
      const mx = a.x + (b.x - a.x) * (spec.mid ?? 0.5);
      return simplify([a, { x: mx, y: a.y }, { x: mx, y: b.y }, b]);
    }
    case "vhv": {
      const my = a.y + (b.y - a.y) * (spec.mid ?? 0.5);
      return simplify([a, { x: a.x, y: my }, { x: b.x, y: my }, b]);
    }
    case "bracket": {
      if (horizontalStart) {
        const x = spec.from.side === "right" ? Math.max(a.x, b.x) + spec.offset : Math.min(a.x, b.x) - spec.offset;
        return simplify([a, { x, y: a.y }, { x, y: b.y }, b]);
      }
      const y = spec.from.side === "bottom" ? Math.max(a.y, b.y) + spec.offset : Math.min(a.y, b.y) - spec.offset;
      return simplify([a, { x: a.x, y }, { x: b.x, y }, b]);
    }
  }
}

const dist = (a: Point, b: Point) => Math.hypot(b.x - a.x, b.y - a.y);

/** 角を丸めた SVG の path（角は二次ベジェ） */
export function pathData(points: Point[], radius = 8): string {
  if (points.length === 0) return "";
  const f = (n: number) => Math.round(n * 10) / 10;
  let d = `M${f(points[0].x)} ${f(points[0].y)}`;
  for (let i = 1; i < points.length - 1; i++) {
    const prev = points[i - 1];
    const p = points[i];
    const next = points[i + 1];
    const r = Math.min(radius, dist(prev, p) / 2, dist(p, next) / 2);
    const inLen = dist(prev, p) || 1;
    const outLen = dist(p, next) || 1;
    const s = { x: p.x - ((p.x - prev.x) / inLen) * r, y: p.y - ((p.y - prev.y) / inLen) * r };
    const e = { x: p.x + ((next.x - p.x) / outLen) * r, y: p.y + ((next.y - p.y) / outLen) * r };
    d += ` L${f(s.x)} ${f(s.y)} Q${f(p.x)} ${f(p.y)} ${f(e.x)} ${f(e.y)}`;
  }
  const last = points[points.length - 1];
  if (points.length > 1) d += ` L${f(last.x)} ${f(last.y)}`;
  return d;
}

/**
 * pathData と同じ形（角を丸めた折れ線）を、細かい折れ線にする。点を線の上に沿って動かすのに使う
 * （丸めた角を steps 個の短い線で近似する。折れ線の角のままだと、点が角で線の外へはみ出す）
 */
export function trackPoints(points: Point[], radius = 8, steps = 6): Point[] {
  if (points.length < 3) return points.slice();
  const out: Point[] = [points[0]];
  for (let i = 1; i < points.length - 1; i++) {
    const prev = points[i - 1];
    const p = points[i];
    const next = points[i + 1];
    const r = Math.min(radius, dist(prev, p) / 2, dist(p, next) / 2);
    const inLen = dist(prev, p) || 1;
    const outLen = dist(p, next) || 1;
    const s = { x: p.x - ((p.x - prev.x) / inLen) * r, y: p.y - ((p.y - prev.y) / inLen) * r };
    const e = { x: p.x + ((next.x - p.x) / outLen) * r, y: p.y + ((next.y - p.y) / outLen) * r };
    out.push(s);
    for (let k = 1; k <= steps; k++) {
      const u = k / steps;
      const a = (1 - u) * (1 - u);
      const b = 2 * (1 - u) * u;
      const c = u * u;
      out.push({ x: a * s.x + b * p.x + c * e.x, y: a * s.y + b * p.y + c * e.y });
    }
  }
  out.push(points[points.length - 1]);
  return simplify(out);
}

export function cumulativeLengths(points: Point[]): number[] {
  const out = [0];
  for (let i = 1; i < points.length; i++) out.push(out[i - 1] + dist(points[i - 1], points[i]));
  return out;
}

/** 折れ線の上で、始点から d 進んだ点 */
export function pointAt(points: Point[], cumulative: number[], d: number): Point {
  if (points.length === 0) return { x: 0, y: 0 };
  if (d <= 0) return points[0];
  const total = cumulative[cumulative.length - 1];
  if (d >= total) return points[points.length - 1];
  let i = 1;
  while (i < cumulative.length - 1 && cumulative[i] < d) i++;
  const a = points[i - 1];
  const b = points[i];
  const seg = cumulative[i] - cumulative[i - 1] || 1;
  const k = (d - cumulative[i - 1]) / seg;
  return { x: a.x + (b.x - a.x) * k, y: a.y + (b.y - a.y) * k };
}

/** 線に添える文字の位置。区間の指定がなければいちばん長い区間に置く */
export function labelPosition(points: Point[], label: WireLabel): NonNullable<WireGeometry["label"]> | undefined {
  if (points.length < 2) return undefined;
  const segments = points.length - 1;
  // 負の数は後ろから数える（-1 が最後の区間）
  let seg = label.seg === undefined ? longestSegment(points) : label.seg < 0 ? segments + label.seg : label.seg;
  seg = Math.min(Math.max(seg, 0), segments - 1);
  const a = points[seg];
  const b = points[seg + 1];
  const k = label.at ?? 0.5;
  const p = { x: a.x + (b.x - a.x) * k, y: a.y + (b.y - a.y) * k };
  const horizontal = Math.abs(a.y - b.y) < EPS;
  const side = label.side ?? (horizontal ? "above" : "right");
  switch (side) {
    case "above":
      return { text: label.text, x: p.x, y: p.y - 6, anchor: "middle" };
    case "below":
      return { text: label.text, x: p.x, y: p.y + 16, anchor: "middle" };
    case "left":
      return { text: label.text, x: p.x - 7, y: p.y + 4.5, anchor: "end" };
    case "right":
      return { text: label.text, x: p.x + 7, y: p.y + 4.5, anchor: "start" };
  }
}

function longestSegment(points: Point[]): number {
  let best = 0;
  let bestLen = -1;
  for (let i = 0; i < points.length - 1; i++) {
    const len = dist(points[i], points[i + 1]);
    if (len > bestLen + EPS) {
      best = i;
      bestLen = len;
    }
  }
  return best;
}

export function wireGeometry(
  edge: FlowEdge,
  spec: RouteSpec | undefined,
  rects: Map<string, Rect>,
  label: WireLabel | null | undefined,
  radius?: number,
): WireGeometry {
  const points = routePoints(edge, spec, rects);
  const cumulative = cumulativeLengths(points);
  const track = trackPoints(points, radius);
  const text = label === null ? undefined : (label ?? (edge.label ? { text: edge.label } : undefined));
  return {
    id: edge.id,
    points,
    d: pathData(points, radius),
    length: cumulative[cumulative.length - 1] ?? 0,
    cumulative,
    track,
    trackLengths: cumulativeLengths(track),
    label: text ? labelPosition(points, text) : undefined,
  };
}

const pads = (pad: number | [number, number, number, number] | undefined): [number, number, number, number] =>
  pad === undefined ? [10, 10, 10, 10] : typeof pad === "number" ? [pad, pad, pad, pad] : pad;

/** 背景の面。boxes ごとに箱の外接矩形を広げる（見つからない箱は飛ばす） */
export function zoneGeometry(zone: FlowZone, rects: Map<string, Rect>): ZoneGeometry {
  const out: Rect[] = [];
  for (const box of zone.boxes) {
    const found = box.nodes.map((n) => rects.get(n)).filter((r): r is Rect => Boolean(r));
    if (found.length === 0) continue;
    const x0 = Math.min(...found.map((r) => r.x));
    const y0 = Math.min(...found.map((r) => r.y));
    const x1 = Math.max(...found.map((r) => r.x + r.w));
    const y1 = Math.max(...found.map((r) => r.y + r.h));
    const [t, r, b, l] = pads(box.pad);
    out.push({ x: x0 - l, y: y0 - t, w: x1 - x0 + l + r, h: y1 - y0 + t + b });
  }
  return { id: zone.id, label: zone.label, rects: out };
}

/**
 * 矩形の和を 1 本の path にする（どれも同じ向きに回るので、重なった所も 1 回だけ塗られて継ぎ目が出ない）。
 * 角は矩形ごとに丸める。L 字にするときは、内側の角が隠れるよう矩形どうしを radius 以上重ねる
 */
export function zonePath(rects: Rect[], radius = 12): string {
  return rects
    .map((r) => {
      const k = Math.min(radius, r.w / 2, r.h / 2);
      const f = (n: number) => Math.round(n * 10) / 10;
      return `M${f(r.x + k)} ${f(r.y)}H${f(r.x + r.w - k)}Q${f(r.x + r.w)} ${f(r.y)} ${f(r.x + r.w)} ${f(r.y + k)}V${f(r.y + r.h - k)}Q${f(r.x + r.w)} ${f(r.y + r.h)} ${f(r.x + r.w - k)} ${f(r.y + r.h)}H${f(r.x + k)}Q${f(r.x)} ${f(r.y + r.h)} ${f(r.x)} ${f(r.y + r.h - k)}V${f(r.y + k)}Q${f(r.x)} ${f(r.y)} ${f(r.x + k)} ${f(r.y)}Z`;
    })
    .join("");
}

/** 線の終点の矢じり（終点を先にした三角形） */
export function arrowHead(points: Point[], size = 5): string {
  if (points.length < 2) return "";
  const tip = points[points.length - 1];
  const from = points[points.length - 2];
  const len = dist(from, tip) || 1;
  const ux = (tip.x - from.x) / len;
  const uy = (tip.y - from.y) / len;
  const back = Math.min(size * 1.6, len);
  const bx = tip.x - ux * back;
  const by = tip.y - uy * back;
  const f = (n: number) => Math.round(n * 10) / 10;
  return `M${f(tip.x)} ${f(tip.y)}L${f(bx - uy * size)} ${f(by + ux * size)}L${f(bx + uy * size)} ${f(by - ux * size)}Z`;
}
