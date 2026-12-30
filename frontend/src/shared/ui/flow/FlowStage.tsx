import { useEffect, useLayoutEffect, useMemo, useRef, useState, type CSSProperties, type ReactNode } from "react";
import { cx } from "@/utils/cx";
import { arrowHead, pointAt, wireGeometry, zoneGeometry, zonePath } from "./geometry";
import { pickLayout } from "./layout";
import { buildTimeline, easeInOut, frameAt, progressOf, scenarioPath, travelTime } from "./timeline";
import { trafficLane, trafficProgress, type TrafficFlow, type TrafficLane } from "./traffic";
import type { FlowEdge, FlowGeometry, FlowLayout, FlowScenario, PacketKind, Placement, Point, Rect, WireGeometry } from "./types";

// 箱（HTML）を CSS Grid に置き、その下に線（SVG）を敷き、線の上をパケットが流れる図。
// 箱の位置は描いたあとに測る（文字の幅・折り返しに線が追従する）。毎フレームの更新は DOM を直接書き換え、React を通さない

/**
 * 箱。element はレイアウトごとに描き分けたいときは関数にする。
 * plate なら箱の面を図（SVG）の側で線の下に描き、線が箱の上を通れるようにする（箱の要素は背景を透かしておく）
 */
export type FlowNode = { id: string; element: ReactNode | ((layout: string) => ReactNode); plate?: boolean };

export type FlowStageProps = {
  nodes: FlowNode[];
  edges: FlowEdge[];
  layouts: FlowLayout[];
  scenario: FlowScenario | null;
  /** false なら今の絵で止める */
  playing: boolean;
  /** 動きを減らす設定。パケットを出さず、通り道をすべて示す */
  still: boolean;
  /** 背景の流れ（流れとは別に、線をずっと行き来する小さなパケット）。省略すると出さない */
  traffic?: TrafficFlow[];
  /** 背景の流れの多さ（既定 1。2 なら間隔が半分） */
  trafficRate?: number;
  /** 1 周したとき（次の流れへ進めるなど） */
  onLoop?: () => void;
  className?: string;
};

const TRAIL = 26;
/** パケットのすぐ後ろに続く点（出る時刻の遅れ ms・半径・濃さ）。1 回の呼び出しを、ひと続きのパケットの列に見せる */
const FOLLOWERS = [
  { lag: 70, r: 3, opacity: 0.7 },
  { lag: 140, r: 2.25, opacity: 0.45 },
] as const;
/** 届いたところに広がる輪（ms） */
const RING = 480;
/** パケットが届いたあとも描く時間（後ろの点・輪） */
const AFTER = Math.max(RING, ...FOLLOWERS.map((f) => f.lag));
/** 背景の流れの時計の始まり。開いたときから線の上にパケットがいるよう、先に進めておく */
const TRAFFIC_START = 60_000;
/** 背景の流れの点（流れのパケットより小さく淡く） */
const TRAFFIC_DOT = { r: 2.25, opacity: 0.7 };

const PACKET_CLASS: Record<PacketKind, string> = {
  req: "text-accent-400",
  res: "text-chart-7",
  async: "text-chart-8",
  err: "text-text-error-primary",
};

const placementStyle = (p: Placement | undefined): CSSProperties | undefined =>
  p && { gridArea: p.area, gridColumn: p.col, gridRow: p.row, justifySelf: p.justify, alignSelf: p.align };

const sameRects = (a: Map<string, Rect>, b: Map<string, Rect>) => {
  if (a.size !== b.size) return false;
  for (const [id, r] of a) {
    const o = b.get(id);
    if (!o || Math.abs(o.x - r.x) > 0.5 || Math.abs(o.y - r.y) > 0.5 || Math.abs(o.w - r.w) > 0.5 || Math.abs(o.h - r.h) > 0.5) return false;
  }
  return true;
};

type PacketRefs = {
  g: SVGGElement;
  trail: SVGPathElement;
  lead: SVGCircleElement;
  followers: SVGCircleElement[];
  ring: SVGCircleElement;
  d: string;
  length: number;
  /** 届く点（線の終わり。帰りのパケットなら始まり） */
  arrive: Point;
};

type Lane = { lane: TrafficLane; wire: WireGeometry; progress: Float64Array };

const setData = (el: Element, name: string, value: string | null) => {
  if (el.getAttribute(name) === value) return;
  if (value === null) el.removeAttribute(name);
  else el.setAttribute(name, value);
};

const show = (el: SVGElement, on: boolean) => {
  const value = on ? "" : "none";
  if (el.style.display !== value) el.style.display = value;
};

const place = (el: SVGCircleElement, p: Point) => {
  el.setAttribute("cx", p.x.toFixed(1));
  el.setAttribute("cy", p.y.toFixed(1));
};

export function FlowStage({ nodes, edges, layouts, scenario, playing, still, traffic, trafficRate = 1, onLoop, className }: FlowStageProps) {
  const rootRef = useRef<HTMLDivElement>(null);
  const gridRef = useRef<HTMLDivElement>(null);
  const trafficRef = useRef<SVGGElement>(null);
  const [layoutId, setLayoutId] = useState(() => pickLayout(layouts, Infinity).id);
  const layout = layouts.find((l) => l.id === layoutId) ?? pickLayout(layouts, Infinity);
  const [geometry, setGeometry] = useState<FlowGeometry | null>(null);
  const [inView, setInView] = useState(false);
  const current = geometry && geometry.layout === layout.id ? geometry : null;

  const edgeMap = useMemo(() => new Map(edges.map((e) => [e.id, e])), [edges]);
  const path = useMemo(() => (scenario ? scenarioPath(scenario, edgeMap) : null), [scenario, edgeMap]);
  const timeline = useMemo(
    () => (scenario && geometry ? buildTimeline(scenario, { edges: edgeMap, travel: (id) => travelTime(geometry.wires.get(id)?.length ?? 0) }) : null),
    [scenario, geometry, edgeMap],
  );
  // 背景の流れ: 線ごと・向きごとの間隔と速さ（線の長さで決まるので、測り直したら作り直す）
  const lanes = useMemo<Lane[]>(() => {
    if (!traffic || !current || still) return [];
    return traffic.flatMap((flow) => {
      const wire = current.wires.get(flow.edge);
      const length = wire?.trackLengths[wire.trackLengths.length - 1] ?? 0;
      if (!wire || length < 12) return [];
      const lane = trafficLane(flow, length, trafficRate);
      return [{ lane, wire, progress: new Float64Array(lane.slots) }];
    });
  }, [traffic, current, still, trafficRate]);

  const nodeKey = nodes.map((n) => n.id).join(" ");
  const nodeEls = useRef(new Map<string, HTMLElement>());
  const hotEls = useRef(new Map<string, SVGGElement>());
  const packetEls = useRef<(PacketRefs | undefined)[]>([]);
  const tRef = useRef(0);
  const trafficT = useRef(TRAFFIC_START);
  const scenarioRef = useRef<string | null>(null);
  // 毎フレームの描画が読む最新の値と、測る・描く処理（描くたびに差し替える）
  const live = useRef({ timeline, path, still, onLoop, lanes });
  const measure = useRef(() => {});
  const draw = useRef((t: number) => void t);
  useLayoutEffect(() => {
    live.current = { timeline, path, still, onLoop, lanes };

    /** 箱の位置を測り、線・面を求める（変わっていなければ何もしない） */
    measure.current = () => {
      const grid = gridRef.current;
      if (!grid) return;
      const base = grid.getBoundingClientRect();
      if (base.width === 0) return;
      // 祖先が拡大縮小されていても、図の中の座標（CSS の px）に直す
      const k = grid.offsetWidth / base.width || 1;
      const rects = new Map<string, Rect>();
      const els = new Map<string, HTMLElement>();
      for (const el of grid.querySelectorAll<HTMLElement>("[data-flow-node]")) {
        const id = el.dataset.flowNode;
        const r = el.getBoundingClientRect();
        if (!id || (r.width === 0 && r.height === 0)) continue;
        rects.set(id, { x: (r.left - base.left) * k, y: (r.top - base.top) * k, w: r.width * k, h: r.height * k });
        els.set(id, el);
      }
      nodeEls.current = els;
      setGeometry((prev) => {
        if (prev && prev.layout === layout.id && sameRects(prev.rects, rects)) return prev;
        const wires = new Map<string, WireGeometry>();
        for (const edge of edges) {
          try {
            wires.set(edge.id, wireGeometry(edge, layout.routes?.[edge.id], rects, layout.labels?.[edge.id]));
          } catch (err) {
            // そのレイアウトで出さない箱につながる線は描かない
            const hidden = layout.hidden ?? [];
            if (import.meta.env.DEV && !hidden.includes(edge.from) && !hidden.includes(edge.to)) console.warn(err);
          }
        }
        const zones = (layout.zones ?? []).map((z) => zoneGeometry(z, rects));
        return { layout: layout.id, width: grid.offsetWidth, height: grid.offsetHeight, rects, wires, zones };
      });
    };

    /** 時刻 t の絵にする。動きを減らす設定なら、通り道をすべて点けた止まった絵 */
    draw.current = (t: number) => {
      const { timeline: tl, path: p, still: complete, lanes: ls } = live.current;
      drawTraffic(trafficRef.current, ls, trafficT.current);
      if (!tl || !p) {
        for (const el of nodeEls.current.values()) setData(el, "data-active", null);
        for (const el of hotEls.current.values()) setData(el, "data-hot", null);
        return;
      }
      const frame = frameAt(tl, complete ? tl.end : t);
      for (const [id, el] of nodeEls.current) {
        const on = complete ? p.nodes.has(id) || p.highlights.has(id) : frame.active.has(id) || frame.highlights.has(id);
        setData(el, "data-active", on ? "true" : null);
        const value = frame.values.get(id);
        setData(el, "data-value", value === undefined ? null : String(value));
        if (value === undefined) el.style.removeProperty("--flow-value");
        else el.style.setProperty("--flow-value", String(value));
      }
      for (const [id, el] of hotEls.current) setData(el, "data-hot", complete || frame.hot.has(id) ? "true" : null);
      tl.packets.forEach((packet, i) => {
        const refs = packetEls.current[i];
        if (!refs) return;
        const visible = !complete && t >= packet.start && t < packet.end + AFTER;
        refs.g.style.visibility = visible ? "visible" : "hidden";
        if (!visible) return;
        const d = refs.trail.getAttribute("d") ?? "";
        if (refs.d !== d) {
          refs.d = d;
          refs.length = refs.trail.getTotalLength();
          const end = refs.trail.getPointAtLength(packet.reverse ? 0 : refs.length);
          refs.arrive = { x: end.x, y: end.y };
        }
        /** 時刻 time に、線の始まりからどれだけ進んだところにいるか */
        const along = (time: number) => {
          const k = easeInOut(progressOf(packet.start, packet.end, time));
          return packet.reverse ? refs.length * (1 - k) : refs.length * k;
        };
        // 先頭の点と尾
        const moving = t < packet.end;
        show(refs.lead, moving);
        show(refs.trail, moving);
        if (moving) {
          const s = along(t);
          place(refs.lead, refs.trail.getPointAtLength(s));
          refs.trail.style.strokeDasharray = `${TRAIL} ${refs.length + TRAIL}`;
          refs.trail.style.strokeDashoffset = String(packet.reverse ? -s : -(s - TRAIL));
        }
        // 少し遅れて続く点
        FOLLOWERS.forEach((f, j) => {
          const el = refs.followers[j];
          if (!el) return;
          const tf = t - f.lag;
          const on = tf >= packet.start && tf < packet.end;
          show(el, on);
          if (on) place(el, refs.trail.getPointAtLength(along(tf)));
        });
        // 届いたところに広がる輪
        const since = t - packet.end;
        const ring = since >= 0 && since < RING;
        show(refs.ring, ring);
        if (ring) {
          const q = since / RING;
          place(refs.ring, refs.arrive);
          refs.ring.setAttribute("r", (4 + 10 * q).toFixed(1));
          refs.ring.setAttribute("opacity", (0.75 * (1 - q)).toFixed(2));
        }
      });
    };
  });

  // 幅に合うレイアウトを選ぶ
  useLayoutEffect(() => {
    const el = rootRef.current;
    if (!el) return;
    const update = () => setLayoutId(pickLayout(layouts, el.clientWidth).id);
    update();
    const ro = new ResizeObserver(update);
    ro.observe(el);
    return () => ro.disconnect();
  }, [layouts]);

  // 描くたびに測り直し、今の時刻の絵を当て直す（箱が作り直されても状態が消えないように）
  useLayoutEffect(() => {
    measure.current();
    for (const [id, el] of nodeEls.current) setData(el, "data-path", path && (path.nodes.has(id) || path.highlights.has(id)) ? "true" : null);
    draw.current(tRef.current);
  });

  // 大きさが変わったら測り直す（フォントの読み込み・折り返しの変化も含む）
  useEffect(() => {
    const grid = gridRef.current;
    if (!grid) return;
    let id = 0;
    const schedule = () => {
      cancelAnimationFrame(id);
      id = requestAnimationFrame(() => measure.current());
    };
    const ro = new ResizeObserver(schedule);
    ro.observe(grid);
    for (const el of grid.querySelectorAll("[data-flow-node]")) ro.observe(el);
    void document.fonts?.ready.then(schedule);
    return () => {
      cancelAnimationFrame(id);
      ro.disconnect();
    };
  }, [layout.id, nodeKey]);

  // 画面に入っている間だけ動かす
  useEffect(() => {
    const el = rootRef.current;
    if (!el) return;
    const io = new IntersectionObserver(([entry]) => setInView(entry.isIntersecting), { rootMargin: "120px 0px" });
    io.observe(el);
    return () => io.disconnect();
  }, []);

  useEffect(() => {
    if (!timeline) return;
    // 流れが替わったら最初から（大きさが変わっただけなら続きから）
    if (scenarioRef.current !== (scenario?.id ?? null)) {
      scenarioRef.current = scenario?.id ?? null;
      tRef.current = 0;
    }
    if (tRef.current >= timeline.total) tRef.current = 0;
    draw.current(tRef.current);
    if (still || !playing || !inView) return;
    let last = performance.now();
    let id = requestAnimationFrame(function tick(now) {
      // タブを離れていた間などは飛ばさない
      const dt = Math.min(now - last, 50);
      last = now;
      let t = tRef.current + dt;
      if (t >= timeline.total) {
        t = 0;
        live.current.onLoop?.();
      }
      tRef.current = t;
      trafficT.current += dt;
      draw.current(t);
      id = requestAnimationFrame(tick);
    });
    return () => cancelAnimationFrame(id);
  }, [timeline, scenario?.id, playing, still, inView]);

  const hidden = new Set(layout.hidden ?? []);
  const wires = current ? [...current.wires.values()] : [];
  const onPath = (id: string) => Boolean(path?.edges.has(id));

  return (
    <div ref={rootRef} className={cx("relative", className)} data-flow-layout={layout.id}>
      <div
        ref={gridRef}
        className={cx("relative grid", layout.className)}
        style={{
          gridTemplateColumns: layout.columns,
          gridTemplateRows: layout.rows,
          gridTemplateAreas: layout.areas?.map((a) => `"${a}"`).join(" "),
          rowGap: layout.rowGap,
          columnGap: layout.columnGap,
        }}
      >
        {/* 線は grid の中に置き、箱と同じ原点で描く（grid が中央寄せ・余白付きでもずれない）。箱より先に描くので下に回る */}
        {current && (
          <svg aria-hidden="true" className="pointer-events-none absolute inset-0 overflow-visible" width={current.width} height={current.height}>
            <g className="text-background-secondary-default">
              {current.zones.map((z) => (
                <path key={z.id} d={zonePath(z.rects)} fill="currentColor" />
              ))}
            </g>
            <g className="font-mono text-text-tertiary" fontSize={13}>
              {current.zones.map((z) =>
                z.label && z.rects[0] ? (
                  <text key={z.id} x={z.rects[0].x + 12} y={z.rects[0].y + 20} fill="currentColor">
                    {z.label}
                  </text>
                ) : null,
              )}
            </g>
            {/* 線が上を通る箱の面（箱の角丸 rounded-lg と同じ） */}
            <g className="text-background-primary-default">
              {nodes.map((n) => {
                const r = n.plate && !hidden.has(n.id) ? current.rects.get(n.id) : undefined;
                return r ? <rect key={n.id} x={r.x} y={r.y} width={r.w} height={r.h} rx={8} fill="currentColor" /> : null;
              })}
            </g>
            <g className="text-separator-border-strong">
              {wires.map((w) => (
                <Wire key={w.id} wire={w} width={1.25} />
              ))}
            </g>
            <g className="text-text-placeholder">
              {wires.filter((w) => onPath(w.id)).map((w) => (
                <Wire key={w.id} wire={w} width={1.25} />
              ))}
            </g>
            <g className="text-accent-400">
              {wires.filter((w) => onPath(w.id)).map((w) => (
                <g
                  key={w.id}
                  ref={(el) => {
                    if (!el) return;
                    hotEls.current.set(w.id, el);
                    return () => {
                      hotEls.current.delete(w.id);
                    };
                  }}
                  className="opacity-0 transition-opacity duration-200 data-[hot=true]:opacity-100"
                >
                  <Wire wire={w} width={2} />
                </g>
              ))}
            </g>
            <g className="font-mono text-text-tertiary" fontSize={13}>
              {wires.map((w) =>
                w.label ? (
                  <text key={w.id} x={w.label.x} y={w.label.y} textAnchor={w.label.anchor} fill="currentColor">
                    {w.label.text}
                  </text>
                ) : null,
              )}
            </g>
            {/* 背景の流れ。線ごと・向きごとに、用意した点を使い回す */}
            <g ref={trafficRef}>
              {lanes.map(({ lane }) => (
                <g key={`${lane.edge}:${lane.reverse ? "<" : ">"}:${lane.kind}`} className={PACKET_CLASS[lane.kind]}>
                  {Array.from({ length: lane.slots }, (_, i) => (
                    <circle key={i} r={TRAFFIC_DOT.r} fill="currentColor" style={{ display: "none" }} />
                  ))}
                </g>
              ))}
            </g>
            <g>
              {timeline?.packets.map((p, i) => {
                const wire = current.wires.get(p.edge);
                if (!wire) return null;
                return (
                  <g
                    key={`${scenario?.id}:${i}`}
                    className={PACKET_CLASS[p.kind]}
                    style={{ visibility: "hidden" }}
                    ref={(el) => {
                      if (!el) return;
                      const trail = el.querySelector("path");
                      const lead = el.querySelector<SVGCircleElement>("[data-lead]");
                      const ring = el.querySelector<SVGCircleElement>("[data-ring]");
                      const followers = [...el.querySelectorAll<SVGCircleElement>("[data-follower]")];
                      if (trail && lead && ring) packetEls.current[i] = { g: el, trail, lead, followers, ring, d: "", length: 0, arrive: { x: 0, y: 0 } };
                      return () => {
                        packetEls.current[i] = undefined;
                      };
                    }}
                  >
                    <path d={wire.d} fill="none" stroke="currentColor" strokeWidth={2.5} strokeLinecap="round" opacity={0.5} />
                    <circle data-ring="" r={4} fill="none" stroke="currentColor" strokeWidth={1.5} />
                    {FOLLOWERS.map((f, j) => (
                      <circle key={j} data-follower="" r={f.r} fill="currentColor" opacity={f.opacity} />
                    ))}
                    <circle data-lead="" r={4} fill="currentColor" />
                  </g>
                );
              })}
            </g>
          </svg>
        )}
        {nodes
          .filter((n) => !hidden.has(n.id))
          .map((n) => (
            <div key={n.id} data-flow-node={n.id} className="group/flow relative flex min-w-0" style={placementStyle(layout.place?.[n.id])}>
              {typeof n.element === "function" ? n.element(layout.id) : n.element}
            </div>
          ))}
      </div>
    </div>
  );
}

/** 背景の流れを時刻 t の位置に置く。端に近いところは淡くして、箱から湧き出て箱へ吸い込まれるように見せる */
function drawTraffic(root: SVGGElement | null, lanes: Lane[], t: number) {
  if (!root) return;
  lanes.forEach(({ lane, wire, progress }, i) => {
    const g = root.children[i];
    if (!g) return;
    trafficProgress(lane, t, progress);
    const total = wire.trackLengths[wire.trackLengths.length - 1] ?? 0;
    for (let s = 0; s < lane.slots; s++) {
      const dot = g.children[s] as SVGCircleElement | undefined;
      if (!dot) continue;
      const p = progress[s];
      show(dot, p >= 0);
      if (p < 0) continue;
      place(dot, pointAt(wire.track, wire.trackLengths, (lane.reverse ? 1 - p : p) * total));
      const edge = Math.min(1, p * 10, (1 - p) * 10);
      dot.setAttribute("opacity", (TRAFFIC_DOT.opacity * edge).toFixed(2));
    }
  });
}

function Wire({ wire, width }: { wire: WireGeometry; width: number }) {
  return (
    <>
      <path d={wire.d} fill="none" stroke="currentColor" strokeWidth={width} strokeLinejoin="round" />
      <path d={arrowHead(wire.points, 3 + width)} fill="currentColor" />
    </>
  );
}
