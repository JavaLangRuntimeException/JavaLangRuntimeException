import { describe, expect, it } from "vitest";
import { buildTimeline, frameAt, scenarioPath, travelTime } from "./timeline";
import type { FlowEdge, FlowScenario } from "./types";

const edges = new Map<string, FlowEdge>(
  [
    { id: "u-a", from: "user", to: "a" },
    { id: "a-b", from: "a", to: "b" },
    { id: "a-c", from: "a", to: "c" },
    { id: "c-a", from: "c", to: "a" },
  ].map((e) => [e.id, e]),
);
const timing = { lead: 0, work: 50, gap: 10, oneway: 20, tail: 1000 };
const options = { edges, travel: () => 100, timing };

describe("buildTimeline", () => {
  it("呼んで、届いて、処理して、返る（入れ子は内側から返る）", () => {
    const tl = buildTimeline({ id: "s", label: "s", root: "user", op: "GET /", calls: [{ edge: "u-a", calls: [{ edge: "a-b", op: "GET k" }] }] }, options);
    expect(tl.packets).toEqual([
      { edge: "u-a", reverse: false, kind: "req", start: 0, end: 100 },
      { edge: "a-b", reverse: false, kind: "req", start: 150, end: 250 },
      { edge: "a-b", reverse: true, kind: "res", start: 300, end: 400 },
      { edge: "u-a", reverse: true, kind: "res", start: 400, end: 500 },
    ]);
    const span = (node: string) => tl.spans.find((s) => s.node === node);
    expect(span("user")).toMatchObject({ start: 0, end: 500, depth: 0, op: "GET /", error: false });
    expect(span("a")).toMatchObject({ start: 100, end: 400, depth: 1 });
    expect(span("b")).toMatchObject({ start: 250, end: 300, depth: 2, op: "GET k", parent: span("a")?.id });
    expect(tl.end).toBe(500);
    expect(tl.total).toBe(1500);
    expect([...tl.nodes]).toEqual(["user", "a", "b"]);
    expect([...tl.edges]).toEqual(["u-a", "a-b"]);
  });

  it("順番の呼び出しは前が返ってから gap をあけて呼ぶ。work と after は処理の前後に入る", () => {
    const tl = buildTimeline(
      { id: "s", label: "s", root: "user", calls: [{ edge: "u-a", work: 30, after: 40, calls: [{ edge: "a-b" }, { edge: "a-c" }] }] },
      options,
    );
    const req = tl.packets.filter((p) => p.kind === "req");
    // a に 100 で届き、30 処理して b を呼ぶ。b は 130+100 に届き 50 処理して 280 に返し、380 に a へ戻る
    expect(req.map((p) => [p.edge, p.start])).toEqual([
      ["u-a", 0],
      ["a-b", 130],
      ["a-c", 390],
    ]);
    // c から 640 に戻り、40 待ってから返す
    const back = tl.packets.find((p) => p.edge === "u-a" && p.kind === "res");
    expect(back?.start).toBe(680);
  });

  it("parallel は同時に呼び、いちばん遅い返事を待つ", () => {
    const tl = buildTimeline(
      {
        id: "s",
        label: "s",
        root: "user",
        calls: [{ edge: "u-a", parallel: true, calls: [{ edge: "a-b", work: 50 }, { edge: "a-c", work: 300 }] }],
      },
      options,
    );
    const req = tl.packets.filter((p) => p.kind === "req" && p.edge !== "u-a");
    expect(req.map((p) => p.start)).toEqual([150, 150]);
    const back = tl.packets.find((p) => p.edge === "u-a" && p.kind === "res");
    // c: 150 + 100 + 300 + 100 = 650
    expect(back?.start).toBe(650);
  });

  it("oneway は返事を待たず、返りのパケットもない。処理はあとで続く", () => {
    const tl = buildTimeline(
      { id: "s", label: "s", root: "user", calls: [{ edge: "u-a", calls: [{ edge: "a-b", oneway: true, work: 500 }] }] },
      options,
    );
    expect(tl.packets.filter((p) => p.edge === "a-b")).toEqual([{ edge: "a-b", reverse: false, kind: "async", start: 150, end: 250 }]);
    // a は 150 + 20 で返し始める
    expect(tl.packets.find((p) => p.edge === "u-a" && p.kind === "res")?.start).toBe(170);
    // 全体の終わりは b の処理の終わり（250 + 500）
    expect(tl.end).toBe(750);
    expect(tl.spans.find((s) => s.node === "b")).toMatchObject({ oneway: true, start: 250, end: 750 });
  });

  it("失敗は呼び出し元へ伝わり、残りの呼び出しはしない", () => {
    const tl = buildTimeline(
      { id: "s", label: "s", root: "user", calls: [{ edge: "u-a", calls: [{ edge: "a-b", error: true }, { edge: "a-c" }] }] },
      options,
    );
    expect(tl.packets.some((p) => p.edge === "a-c")).toBe(false);
    expect(tl.packets.filter((p) => p.kind === "err").map((p) => p.edge)).toEqual(["a-b", "u-a"]);
    expect(tl.spans.find((s) => s.node === "user")?.error).toBe(true);
    expect(tl.spans.find((s) => s.node === "a")?.error).toBe(true);
  });

  it("handled の失敗は返事だけ失敗の色にし、呼び出し元には伝えず続きも呼ぶ", () => {
    const tl = buildTimeline(
      { id: "s", label: "s", root: "user", calls: [{ edge: "u-a", calls: [{ edge: "a-b", error: true, handled: true }, { edge: "a-c" }] }] },
      options,
    );
    expect(tl.packets.find((p) => p.edge === "a-b" && p.reverse)?.kind).toBe("err");
    expect(tl.packets.some((p) => p.edge === "a-c")).toBe(true);
    expect(tl.spans.find((s) => s.node === "b")?.error).toBe(true);
    expect(tl.spans.find((s) => s.node === "a")?.error).toBe(false);
    expect(tl.packets.find((p) => p.edge === "u-a" && p.reverse)?.kind).toBe("res");
  });

  it("together は 1 つ前と同時に出し、両方の返事を待ってから次へ進む", () => {
    const tl = buildTimeline(
      { id: "s", label: "s", root: "a", calls: [{ edge: "a-b", work: 100 }, { edge: "a-c", work: 300, together: true }, { edge: "a-b" }] },
      options,
    );
    const sends = tl.packets.filter((p) => !p.reverse);
    expect(sends[0].start).toBe(sends[1].start);
    const slow = tl.packets.find((p) => p.edge === "a-c" && p.reverse)!;
    expect(sends[2].start).toBe(slow.end + timing.gap);
  });

  it("reverse は線を逆向きに使う（行きが reverse、返りが順向き）", () => {
    const tl = buildTimeline({ id: "s", label: "s", root: "a", calls: [{ edge: "c-a", reverse: true }] }, options);
    expect(tl.packets.map((p) => [p.reverse, p.kind])).toEqual([
      [true, "req"],
      [false, "res"],
    ]);
    expect(tl.spans.find((s) => s.depth === 1)?.node).toBe("c");
  });

  it("呼び出し元から出ていない線・知らない線は誤り", () => {
    expect(() => buildTimeline({ id: "s", label: "s", root: "user", calls: [{ edge: "a-b" }] }, options)).toThrow(/caller "user"/);
    expect(() => buildTimeline({ id: "s", label: "s", root: "user", calls: [{ edge: "x" }] }, options)).toThrow(/unknown edge/);
  });

  it("区間は始まりの順に並ぶ", () => {
    const tl = buildTimeline(
      { id: "s", label: "s", root: "user", calls: [{ edge: "u-a", calls: [{ edge: "a-b" }, { edge: "a-c" }] }] },
      options,
    );
    const starts = tl.spans.map((s) => s.start);
    expect(starts).toEqual([...starts].sort((x, y) => x - y));
  });
});

describe("frameAt", () => {
  const scenario: FlowScenario = {
    id: "s",
    label: "s",
    root: "user",
    calls: [{ edge: "u-a", highlight: ["route"], calls: [{ edge: "a-b", value: 10 }, { edge: "a-c", value: 25 }, { edge: "a-b", value: 50 }] }],
  };
  const tl = buildTimeline(scenario, options);

  it("処理中の箱・パケットが通っている線・光らせる要素", () => {
    const f = frameAt(tl, 50);
    expect([...f.active]).toEqual(["user"]);
    expect([...f.hot]).toEqual(["u-a"]);
    expect([...f.highlights]).toEqual([]);
    const g = frameAt(tl, 120);
    expect([...g.active].sort()).toEqual(["a", "user"]);
    expect([...g.hot]).toEqual([]);
    expect([...g.highlights]).toEqual(["route"]);
  });

  it("値は届いた中でいちばん新しいもの（届く前は無い）", () => {
    expect(frameAt(tl, 100).values.has("b")).toBe(false);
    const firstB = tl.spans.find((s) => s.node === "b");
    expect(frameAt(tl, firstB!.start).values.get("b")).toBe(10);
    expect(frameAt(tl, tl.end).values.get("b")).toBe(50);
    expect(frameAt(tl, tl.end).values.get("c")).toBe(25);
  });
});

describe("root の highlight", () => {
  it("root が動いている間だけ光り、通り道にも入る", () => {
    const scenario: FlowScenario = { id: "s", label: "s", root: "user", highlight: ["cron"], calls: [{ edge: "u-a" }] };
    const tl = buildTimeline(scenario, options);
    expect([...frameAt(tl, 10).highlights]).toEqual(["cron"]);
    expect(frameAt(tl, tl.end + 1).highlights.size).toBe(0);
    expect([...scenarioPath(scenario, edges).highlights]).toEqual(["cron"]);
  });
});

describe("scenarioPath", () => {
  it("呼び出しの木に出てくる箱・線・光らせる要素を集める", () => {
    const p = scenarioPath(
      { id: "s", label: "s", root: "user", calls: [{ edge: "u-a", highlight: ["route"], calls: [{ edge: "a-b" }] }] },
      edges,
    );
    expect([...p.nodes].sort()).toEqual(["a", "b", "user"]);
    expect([...p.edges].sort()).toEqual(["a-b", "u-a"]);
    expect([...p.highlights]).toEqual(["route"]);
  });
});

describe("travelTime", () => {
  it("短い線も長い線も見える範囲に収める", () => {
    expect(travelTime(0)).toBe(300);
    expect(travelTime(170)).toBe(500);
    expect(travelTime(5000)).toBe(900);
  });
});
