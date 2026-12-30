import { describe, expect, it } from "vitest";
import {
  anchorPoint,
  arrowHead,
  cumulativeLengths,
  labelPosition,
  pathData,
  pointAt,
  routePoints,
  simplify,
  trackPoints,
  wireGeometry,
  zoneGeometry,
  zonePath,
} from "./geometry";
import { pickLayout } from "./layout";
import type { FlowLayout, Rect } from "./types";

// a: 左上、b: a の右（縦に重なる）、c: a の下（横に重なる）、d: 右下（どちらにも重ならない）
const rects = new Map<string, Rect>([
  ["a", { x: 0, y: 0, w: 100, h: 40 }],
  ["b", { x: 200, y: 10, w: 100, h: 40 }],
  ["c", { x: 20, y: 120, w: 100, h: 40 }],
  ["d", { x: 300, y: 300, w: 80, h: 40 }],
  ["row", { x: 0, y: 30, w: 10, h: 10 }],
]);

describe("anchorPoint", () => {
  it("辺の上の位置（at・px・align）", () => {
    expect(anchorPoint({ node: "a", side: "right" }, rects)).toEqual({ x: 100, y: 20 });
    expect(anchorPoint({ node: "a", side: "bottom", at: 0.25 }, rects)).toEqual({ x: 25, y: 40 });
    expect(anchorPoint({ node: "a", side: "left", px: 6 }, rects)).toEqual({ x: 0, y: 6 });
    expect(anchorPoint({ node: "a", side: "top", px: -10 }, rects)).toEqual({ x: 90, y: 0 });
    expect(anchorPoint({ node: "a", side: "right", align: "row" }, rects)).toEqual({ x: 100, y: 35 });
  });
  it("辺からはみ出さない・知らない箱は誤り", () => {
    expect(anchorPoint({ node: "a", side: "right", px: 500 }, rects)).toEqual({ x: 100, y: 40 });
    expect(() => anchorPoint({ node: "zz", side: "top" }, rects)).toThrow(/unknown node/);
  });
});

describe("routePoints", () => {
  const edge = (from: string, to: string) => ({ id: `${from}-${to}`, from, to });

  it("auto: 縦に重なれば横にまっすぐ、横に重なれば縦にまっすぐ", () => {
    expect(routePoints(edge("a", "b"), undefined, rects)).toEqual([
      { x: 100, y: 25 },
      { x: 200, y: 25 },
    ]);
    expect(routePoints(edge("a", "c"), undefined, rects)).toEqual([
      { x: 60, y: 40 },
      { x: 60, y: 120 },
    ]);
  });

  it("auto: どちらにも重ならなければ Z 字", () => {
    const pts = routePoints(edge("a", "d"), { shape: "auto" }, rects);
    expect(pts[0]).toEqual({ x: 50, y: 40 });
    expect(pts[pts.length - 1]).toEqual({ x: 340, y: 300 });
    expect(pts).toHaveLength(4);
  });

  it("hv・hvh・vhv・straight", () => {
    const from = { node: "a", side: "right" as const };
    const to = { node: "d", side: "top" as const };
    expect(routePoints(edge("a", "d"), { shape: "hv", from, to }, rects)).toEqual([
      { x: 100, y: 20 },
      { x: 340, y: 20 },
      { x: 340, y: 300 },
    ]);
    const hvh = routePoints(edge("a", "d"), { shape: "hvh", from, to: { node: "d", side: "left" }, mid: 0.25 }, rects);
    expect(hvh).toEqual([
      { x: 100, y: 20 },
      { x: 150, y: 20 },
      { x: 150, y: 320 },
      { x: 300, y: 320 },
    ]);
    const vhv = routePoints(edge("a", "d"), { shape: "vhv", from: { node: "a", side: "bottom" }, to }, rects);
    expect(vhv).toEqual([
      { x: 50, y: 40 },
      { x: 50, y: 170 },
      { x: 340, y: 170 },
      { x: 340, y: 300 },
    ]);
    // straight は始点の高さのまま横へ
    expect(routePoints(edge("a", "b"), { shape: "straight", from, to: { node: "b", side: "left" } }, rects)).toEqual([
      { x: 100, y: 20 },
      { x: 200, y: 20 },
    ]);
  });

  it("bracket: 横へ出て、縦に進み、戻る", () => {
    const pts = routePoints(
      edge("a", "c"),
      { shape: "bracket", from: { node: "a", side: "right", at: 0.75 }, to: { node: "c", side: "right", at: 0.25 }, offset: 16 },
      rects,
    );
    expect(pts).toEqual([
      { x: 100, y: 30 },
      { x: 136, y: 30 },
      { x: 136, y: 130 },
      { x: 120, y: 130 },
    ]);
  });
});

describe("simplify・pathData・長さ", () => {
  it("重なる点と一直線上の点を除く", () => {
    expect(
      simplify([
        { x: 0, y: 0 },
        { x: 0, y: 0 },
        { x: 10, y: 0 },
        { x: 20, y: 0 },
        { x: 20, y: 10 },
      ]),
    ).toEqual([
      { x: 0, y: 0 },
      { x: 20, y: 0 },
      { x: 20, y: 10 },
    ]);
  });

  it("角を二次ベジェで丸める（短い区間では半径を縮める）", () => {
    const d = pathData(
      [
        { x: 0, y: 0 },
        { x: 100, y: 0 },
        { x: 100, y: 10 },
      ],
      8,
    );
    expect(d).toBe("M0 0 L95 0 Q100 0 100 5 L100 10");
  });

  it("折れ線の上の点", () => {
    const pts = [
      { x: 0, y: 0 },
      { x: 100, y: 0 },
      { x: 100, y: 50 },
    ];
    const cum = cumulativeLengths(pts);
    expect(cum).toEqual([0, 100, 150]);
    expect(pointAt(pts, cum, 50)).toEqual({ x: 50, y: 0 });
    expect(pointAt(pts, cum, 125)).toEqual({ x: 100, y: 25 });
    expect(pointAt(pts, cum, 999)).toEqual({ x: 100, y: 50 });
    expect(pointAt(pts, cum, -1)).toEqual({ x: 0, y: 0 });
  });

  it("描いた形に沿う折れ線: 角は丸めた曲線をなぞり、まっすぐな線はそのまま", () => {
    const straight = [
      { x: 0, y: 0 },
      { x: 80, y: 0 },
    ];
    expect(trackPoints(straight)).toEqual(straight);
    const corner = [
      { x: 0, y: 0 },
      { x: 100, y: 0 },
      { x: 100, y: 100 },
    ];
    const track = trackPoints(corner, 8);
    expect(track[0]).toEqual({ x: 0, y: 0 });
    expect(track[track.length - 1]).toEqual({ x: 100, y: 100 });
    // 角の点は通らず、丸めた曲線の真ん中（二次ベジェの u = 0.5）を通る
    expect(track).not.toContainEqual({ x: 100, y: 0 });
    expect(track).toContainEqual({ x: 98, y: 2 });
    // 角を丸めたぶん、折れ線より少し短い
    const total = cumulativeLengths(track).at(-1) ?? 0;
    expect(total).toBeGreaterThan(195);
    expect(total).toBeLessThan(200);
  });
});

describe("labelPosition", () => {
  const pts = [
    { x: 0, y: 0 },
    { x: 40, y: 0 },
    { x: 40, y: 200 },
    { x: 60, y: 200 },
  ];
  it("既定はいちばん長い区間。縦の区間なら右に添える", () => {
    expect(labelPosition(pts, { text: "gRPC" })).toEqual({ text: "gRPC", x: 47, y: 104.5, anchor: "start" });
  });
  it("区間と向きを選べる（負の数は後ろから）", () => {
    expect(labelPosition(pts, { text: "x", seg: 0 })).toEqual({ text: "x", x: 20, y: -6, anchor: "middle" });
    expect(labelPosition(pts, { text: "x", seg: -1, side: "below" })).toEqual({ text: "x", x: 50, y: 216, anchor: "middle" });
    expect(labelPosition(pts, { text: "x", seg: 1, side: "left", at: 0 })).toEqual({ text: "x", x: 33, y: 4.5, anchor: "end" });
  });
});

describe("wireGeometry", () => {
  it("線の文字は線の label を既定にし、レイアウトで消せる", () => {
    const edge = { id: "e", from: "a", to: "b", label: "h2c" };
    expect(wireGeometry(edge, undefined, rects, undefined).label?.text).toBe("h2c");
    expect(wireGeometry(edge, undefined, rects, null).label).toBeUndefined();
    expect(wireGeometry(edge, undefined, rects, { text: "HTTP/2" }).label?.text).toBe("HTTP/2");
    expect(wireGeometry(edge, undefined, rects, undefined).length).toBe(100);
  });
  it("点を動かすための折れ線（track）と、その累積の長さを持つ", () => {
    const wire = wireGeometry({ id: "e", from: "a", to: "d" }, undefined, rects, undefined);
    expect(wire.track[0]).toEqual(wire.points[0]);
    expect(wire.track.at(-1)).toEqual(wire.points.at(-1));
    expect(wire.trackLengths).toHaveLength(wire.track.length);
    expect(wire.trackLengths.at(-1)).toBeLessThan(wire.length);
  });
});

describe("zones", () => {
  it("箱の外接矩形を pad だけ広げる。見つからない箱の組は飛ばす", () => {
    const z = zoneGeometry(
      {
        id: "z",
        label: "kind",
        boxes: [
          { nodes: ["a", "c"], pad: 10 },
          { nodes: ["missing"] },
          { nodes: ["b"], pad: [30, 0, 5, 20] },
        ],
      },
      rects,
    );
    expect(z.rects).toEqual([
      { x: -10, y: -10, w: 140, h: 180 },
      { x: 180, y: -20, w: 120, h: 75 },
    ]);
    expect(zonePath(z.rects).match(/Z/g)).toHaveLength(2);
  });
});

describe("arrowHead", () => {
  it("終点を先にして、最後の区間の向きに描く", () => {
    const d = arrowHead(
      [
        { x: 0, y: 0 },
        { x: 100, y: 0 },
      ],
      5,
    );
    expect(d).toBe("M100 0L92 5L92 -5Z");
  });
});

describe("pickLayout", () => {
  const layout = (id: string, minWidth: number): FlowLayout => ({ id, minWidth, columns: "1fr" });
  const layouts = [layout("narrow", 0), layout("wide", 900), layout("mid", 600)];
  it("収まるうちでいちばん広いもの", () => {
    expect(pickLayout(layouts, 1200).id).toBe("wide");
    expect(pickLayout(layouts, 700).id).toBe("mid");
    expect(pickLayout(layouts, 320).id).toBe("narrow");
    expect(pickLayout([layout("only", 500)], 100).id).toBe("only");
  });
});
