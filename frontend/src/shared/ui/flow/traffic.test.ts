import { describe, expect, it } from "vitest";
import { TRAFFIC, trafficFlows, trafficLane, trafficProgress, type TrafficLane } from "./traffic";
import type { FlowEdge, FlowScenario } from "./types";

const edges: FlowEdge[] = [
  { id: "a-b", from: "a", to: "b" },
  { id: "b-c", from: "b", to: "c" },
  { id: "c-d", from: "c", to: "d" },
  { id: "d-e", from: "d", to: "e" },
  { id: "x-y", from: "x", to: "y" },
];

const scenarios: FlowScenario[] = [
  // a → b（返事を待つ）→ c（返事を待たない）
  { id: "s1", label: "s1", root: "a", calls: [{ edge: "a-b", calls: [{ edge: "b-c", oneway: true }] }] },
  // d → c（線を逆向きに使う）。d-e は返事を待たない呼び出しと待つ呼び出しの両方
  { id: "s2", label: "s2", root: "d", calls: [{ edge: "c-d", reverse: true }, { edge: "d-e", oneway: true }] },
  { id: "s3", label: "s3", root: "d", calls: [{ edge: "d-e" }] },
];

/** t を少しずつ進めて、点ごとの進み具合を集める */
function sweep(lane: TrafficLane, from: number, to: number, dt = 16) {
  const out = new Float64Array(lane.slots);
  const frames: number[][] = [];
  for (let t = from; t < to; t += dt) {
    trafficProgress(lane, t, out);
    frames.push([...out]);
  }
  return frames;
}

describe("trafficFlows", () => {
  it("返事を待つ向きは行きと帰り、待たないだけの向きは行きだけ、使わない線は行きと帰り", () => {
    const flows = trafficFlows(edges, scenarios);
    const of = (edge: string) => flows.filter((f) => f.edge === edge).map((f) => `${f.reverse ? "<" : ">"}${f.kind}`);
    expect(of("a-b")).toEqual([">req", "<res"]);
    expect(of("b-c")).toEqual([">async"]);
    expect(of("c-d")).toEqual(["<req", ">res"]);
    expect(of("d-e")).toEqual([">req", "<res"]);
    expect(of("x-y")).toEqual([">req", "<res"]);
  });
});

describe("trafficLane", () => {
  const flow = { edge: "a-b", reverse: false, kind: "req" } as const;

  it("同じ線なら毎回同じ間隔・時刻", () => {
    expect(trafficLane(flow, 300)).toEqual(trafficLane(flow, 300));
    expect(trafficLane(flow, 300).period).not.toBe(trafficLane({ ...flow, reverse: true, kind: "res" }, 300).period);
  });

  it("間隔は決めた幅の中、多さ 2 で半分。渡る時間は長さと速さから", () => {
    const lane = trafficLane(flow, 300);
    const [lo, hi] = TRAFFIC.period;
    expect(lane.period).toBeGreaterThanOrEqual(lo);
    expect(lane.period).toBeLessThanOrEqual(hi);
    expect(lane.phase).toBeGreaterThanOrEqual(0);
    expect(lane.phase).toBeLessThan(lane.period);
    expect(trafficLane(flow, 300, 2).period).toBeCloseTo(lane.period / 2);
    expect(lane.travel).toBeCloseTo(300 / TRAFFIC.speed);
    expect(lane.slots).toBe(Math.ceil(lane.travel / lane.period) + 2);
  });
});

describe("trafficProgress", () => {
  const lanes = [
    trafficLane({ edge: "short", reverse: false, kind: "req" }, 40),
    trafficLane({ edge: "long", reverse: true, kind: "res" }, 900),
    trafficLane({ edge: "busy", reverse: false, kind: "async" }, 500, 3),
  ];

  it.each(lanes.map((l) => [l.edge, l] as const))("%s: 点は同じパケットの間ずっと同じで、前にしか進まない", (_, lane) => {
    const frames = sweep(lane, 50_000, 50_000 + lane.period * 40);
    for (let i = 1; i < frames.length; i++) {
      for (let s = 0; s < lane.slots; s++) {
        const prev = frames[i - 1][s];
        const cur = frames[i][s];
        expect(cur === -1 || (cur >= 0 && cur < 1)).toBe(true);
        // 同じ点を次のパケットが使うのは、前のパケットが渡りきって消えてから
        if (prev >= 0 && cur >= 0) expect(cur).toBeGreaterThan(prev);
      }
    }
  });

  it.each(lanes.map((l) => [l.edge, l] as const))("%s: 間隔ごとに 1 つずつ出る", (_, lane) => {
    const periods = 60;
    const frames = sweep(lane, 80_000, 80_000 + lane.period * periods, 8);
    let appeared = 0;
    for (let i = 1; i < frames.length; i++) {
      for (let s = 0; s < lane.slots; s++) if (frames[i - 1][s] === -1 && frames[i][s] >= 0) appeared++;
    }
    expect(Math.abs(appeared - periods)).toBeLessThanOrEqual(2);
  });

  it("同じ時刻なら同じ絵", () => {
    const lane = lanes[1];
    const a = new Float64Array(lane.slots);
    const b = new Float64Array(lane.slots);
    trafficProgress(lane, 123_456, a);
    trafficProgress(lane, 123_456, b);
    expect([...a]).toEqual([...b]);
  });
});
