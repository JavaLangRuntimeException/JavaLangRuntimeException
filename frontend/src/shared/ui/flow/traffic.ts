import type { FlowCall, FlowEdge, FlowScenario, PacketKind } from "./types";

// 背景の流れ: 選んだ流れ（シナリオ）とは別に、どの線にも小さなパケットがずっと行き来する（いつも動いている感じ）。
// 線ごとの間隔と出る時刻は線の id から決めるので、毎回同じ動きになる。描画からは独立した純粋な計算

/** 1 本の線を、1 つの向きに流れるもの */
export type TrafficFlow = { edge: string; reverse: boolean; kind: Exclude<PacketKind, "err"> };

/** 1 つの向きの流れの、間隔と速さ */
export type TrafficLane = TrafficFlow & {
  /** 出る間隔（ms） */
  period: number;
  /** 最初に出る時刻のずれ（ms） */
  phase: number;
  /** 線を渡りきる時間（ms） */
  travel: number;
  /** 同時に線の上にいる数の上限（用意する点の数） */
  slots: number;
  seed: number;
};

export const TRAFFIC = {
  /** 進む速さ（px/ms）。流れのパケットより遅い一定の速さ */
  speed: 0.11,
  /** 出る間隔（ms）の幅。線ごとにこの間で決める */
  period: [1200, 2800],
  /** 出る時刻の揺らぎ（間隔に対する割合。1 未満） */
  jitter: 0.4,
} as const;

/**
 * 流れの呼び出しから、線ごとに何を行き来させるかを決める。
 *  返事を待つ呼び出しがある向き: 行き（req）と、逆向きの帰り（res）
 *  返事を待たない呼び出しだけの向き: 行きだけ（async）
 *  どの流れでも使わない線: 行きと帰り
 */
export function trafficFlows(edges: FlowEdge[], scenarios: FlowScenario[]): TrafficFlow[] {
  // 線ごと・向きごとに、返事を待つ呼び出しがあるか
  const used = new Map<string, Map<boolean, boolean>>();
  const walk = (calls: FlowCall[]) => {
    for (const c of calls) {
      const dirs = used.get(c.edge) ?? new Map<boolean, boolean>();
      const reverse = Boolean(c.reverse);
      dirs.set(reverse, Boolean(dirs.get(reverse)) || !c.oneway);
      used.set(c.edge, dirs);
      walk(c.calls ?? []);
    }
  };
  for (const s of scenarios) walk(s.calls);

  const flows: TrafficFlow[] = [];
  for (const edge of edges) {
    const dirs = used.get(edge.id) ?? new Map([[false, true]]);
    for (const [reverse, reply] of dirs) {
      flows.push({ edge: edge.id, reverse, kind: reply ? "req" : "async" });
      if (reply) flows.push({ edge: edge.id, reverse: !reverse, kind: "res" });
    }
  }
  return flows;
}

/** 線の長さ（px）から、その向きの流れの間隔・速さを決める。rate は多さ（2 なら間隔が半分） */
export function trafficLane(flow: TrafficFlow, length: number, rate = 1): TrafficLane {
  const seed = hash(`${flow.edge}${flow.reverse ? "<" : ">"}${flow.kind}`);
  const [lo, hi] = TRAFFIC.period;
  const period = (lo + (hi - lo) * unit(seed, -1)) / Math.max(rate, 0.01);
  const travel = Math.max(length, 1) / TRAFFIC.speed;
  return { ...flow, period, phase: period * unit(seed, -2), travel, slots: Math.ceil(travel / period) + 2, seed };
}

/**
 * 時刻 t（ms）に線の上にいるパケットの進み具合（0〜1。いない点は -1）を、点ごとに out へ書く。
 * k 番目のパケットは phase + k·period（＋揺らぎ）に出て travel かけて渡り、k を slots で割った余りの点で描く
 * （1 つのパケットは渡りきるまで同じ点のまま。同時にいるパケットは slots より少ないので点は重ならない）
 */
export function trafficProgress(lane: TrafficLane, t: number, out: Float64Array): void {
  out.fill(-1);
  const k0 = Math.floor((t - lane.phase) / lane.period);
  for (let j = 0; j < lane.slots; j++) {
    const k = k0 - j;
    const start = lane.phase + k * lane.period + lane.period * TRAFFIC.jitter * unit(lane.seed, k);
    const age = t - start;
    if (age < 0 || age >= lane.travel) continue;
    out[((k % lane.slots) + lane.slots) % lane.slots] = age / lane.travel;
  }
}

/** 文字列の 32 ビットのハッシュ（FNV-1a） */
function hash(s: string): number {
  let h = 0x811c9dc5;
  for (let i = 0; i < s.length; i++) {
    h ^= s.charCodeAt(i);
    h = Math.imul(h, 0x01000193);
  }
  return h >>> 0;
}

/** seed と k から決まる 0〜1 の数 */
function unit(seed: number, k: number): number {
  let h = (seed ^ Math.imul(k | 0, 0x9e3779b1)) >>> 0;
  h = Math.imul(h ^ (h >>> 16), 0x85ebca6b);
  h = Math.imul(h ^ (h >>> 13), 0xc2b2ae35);
  h ^= h >>> 16;
  return (h >>> 0) / 4294967296;
}
