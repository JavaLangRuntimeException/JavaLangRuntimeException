import type { FlowCall, FlowEdge, FlowPacket, FlowScenario, FlowSpan, Timeline } from "./types";

// 呼び出しの木（FlowScenario）を、時刻つきのパケット・処理の区間に並べる。描画からは独立した純粋な計算

/** 時間の既定値（ms） */
export const TIMING = {
  /** 最初のパケットが出るまで */
  lead: 320,
  /** 届いてから次を呼ぶ（返す）までの処理 */
  work: 140,
  /** 順番の呼び出しの間 */
  gap: 80,
  /** 返事を待たない呼び出しのあと、呼んだ側が次へ進むまで */
  oneway: 120,
  /** 最後に止まって見せる時間 */
  tail: 1800,
} as const;

export type Timing = { [K in keyof typeof TIMING]: number };

/** 線の長さ（px）から移動時間（ms）。短い線でも見える長さに、長い線でも待たせない長さに収める */
export function travelTime(length: number): number {
  return Math.round(Math.min(900, Math.max(300, length / 0.34)));
}

export type BuildOptions = {
  edges: ReadonlyMap<string, FlowEdge>;
  /** 線ごとの移動時間（ms）。省略すると線の長さを使わず一律 */
  travel?: (edgeId: string) => number;
  timing?: Partial<Timing>;
};

type Result = { done: number; error: boolean };

export function buildTimeline(scenario: FlowScenario, options: BuildOptions): Timeline {
  const timing: Timing = { ...TIMING, ...options.timing };
  const travel = options.travel ?? (() => travelTime(0));
  const packets: FlowPacket[] = [];
  const spans: FlowSpan[] = [];
  const edges = new Set<string>();
  const nodes = new Set<string>([scenario.root]);
  let nextId = 1;

  const call = (c: FlowCall, caller: string, t: number, depth: number, parent: number): Result => {
    const edge = options.edges.get(c.edge);
    if (!edge) throw new Error(`flow: unknown edge "${c.edge}"`);
    const reverse = Boolean(c.reverse);
    const [src, dst] = reverse ? [edge.to, edge.from] : [edge.from, edge.to];
    if (src !== caller) throw new Error(`flow: edge "${c.edge}" starts at "${src}", not at the caller "${caller}"`);
    edges.add(edge.id);
    nodes.add(dst);
    const hop = travel(edge.id);
    const oneway = Boolean(c.oneway);
    packets.push({ edge: edge.id, reverse, kind: oneway ? "async" : "req", start: t, end: t + hop });
    const arrive = t + hop;
    const span: FlowSpan = {
      id: nextId++,
      parent,
      node: dst,
      op: c.op,
      depth,
      start: arrive,
      end: arrive,
      error: false,
      oneway,
      value: c.value,
      highlight: c.highlight,
    };
    spans.push(span);
    const children = run(c.calls ?? [], Boolean(c.parallel), dst, arrive + (c.work ?? timing.work), depth + 1, span.id);
    span.end = children.done + (c.after ?? 0);
    span.error = Boolean(c.error) || children.error;
    // 返事を待たない呼び出しは、失敗しても呼んだ側には伝わらない
    if (oneway) return { done: t + timing.oneway, error: false };
    packets.push({ edge: edge.id, reverse: !reverse, kind: span.error ? "err" : "res", start: span.end, end: span.end + hop });
    return { done: span.end + hop, error: span.error && !c.handled };
  };

  const run = (calls: FlowCall[], parallel: boolean, caller: string, t: number, depth: number, parent: number): Result => {
    if (calls.length === 0) return { done: t, error: false };
    if (parallel) {
      const results = calls.map((c) => call(c, caller, t, depth, parent));
      return { done: Math.max(...results.map((r) => r.done)), error: results.some((r) => r.error) };
    }
    // together の呼び出しは 1 つ前と同時に出し、まとめて返事を待つ
    let start = t;
    let done = t;
    for (const [i, c] of calls.entries()) {
      const joined = i > 0 && Boolean(c.together);
      const at = joined ? start : i === 0 ? t : done + timing.gap;
      const r = call(c, caller, at, depth, parent);
      start = at;
      done = joined ? Math.max(done, r.done) : r.done;
      // 失敗したら残りは呼ばない
      if (r.error) return { done, error: true };
    }
    return { done, error: false };
  };

  const rootResult = run(scenario.calls, Boolean(scenario.parallel), scenario.root, timing.lead, 1, 0);
  const root: FlowSpan = {
    id: 0,
    parent: null,
    node: scenario.root,
    op: scenario.op,
    depth: 0,
    start: timing.lead,
    end: rootResult.done,
    error: rootResult.error,
    oneway: false,
    highlight: scenario.highlight,
  };
  const all = [root, ...spans].sort((a, b) => a.start - b.start || a.depth - b.depth || a.id - b.id);
  const end = Math.max(root.end, ...spans.map((s) => s.end), ...packets.map((p) => p.end));
  return { packets, spans: all, end, total: end + timing.tail, edges, nodes };
}

/** 呼び出しの木に出てくる箱と線（描く前に分かる。動かさない表示で使う） */
export function scenarioPath(scenario: FlowScenario, edges: ReadonlyMap<string, FlowEdge>) {
  const nodes = new Set<string>([scenario.root]);
  const used = new Set<string>();
  const walk = (calls: FlowCall[]) => {
    for (const c of calls) {
      const edge = edges.get(c.edge);
      if (!edge) continue;
      used.add(edge.id);
      nodes.add(edge.from);
      nodes.add(edge.to);
      walk(c.calls ?? []);
    }
  };
  walk(scenario.calls);
  const highlights = new Set<string>(scenario.highlight ?? []);
  const collect = (calls: FlowCall[]) => {
    for (const c of calls) {
      for (const h of c.highlight ?? []) highlights.add(h);
      collect(c.calls ?? []);
    }
  };
  collect(scenario.calls);
  return { nodes, edges: used, highlights };
}

export type FlowFrame = {
  /** 処理中の箱 */
  active: Set<string>;
  /** パケットが通っている線 */
  hot: Set<string>;
  /** 処理中の呼び出しが光らせている要素 */
  highlights: Set<string>;
  /** 箱ごとの最新の値（value を持つ呼び出しが届いたもの） */
  values: Map<string, number>;
};

/** 時刻 t の状態 */
export function frameAt(timeline: Timeline, t: number): FlowFrame {
  const active = new Set<string>();
  const hot = new Set<string>();
  const highlights = new Set<string>();
  const values = new Map<string, number>();
  const latest = new Map<string, number>();
  for (const s of timeline.spans) {
    if (t >= s.start && t < s.end) {
      active.add(s.node);
      for (const h of s.highlight ?? []) highlights.add(h);
    }
    if (s.value !== undefined && t >= s.start && s.start >= (latest.get(s.node) ?? -Infinity)) {
      latest.set(s.node, s.start);
      values.set(s.node, s.value);
    }
  }
  for (const p of timeline.packets) if (t >= p.start && t < p.end) hot.add(p.edge);
  return { active, hot, highlights, values };
}

/** 区間の進み具合（0〜1） */
export const progressOf = (start: number, end: number, t: number) => (end <= start ? (t >= end ? 1 : 0) : Math.min(1, Math.max(0, (t - start) / (end - start))));

/** パケットの動き（ゆっくり出て、ゆっくり着く） */
export const easeInOut = (p: number) => (p < 0.5 ? 2 * p * p : 1 - (-2 * p + 2) ** 2 / 2);
