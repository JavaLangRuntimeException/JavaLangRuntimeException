import { useEffect, useLayoutEffect, useMemo, useRef, useState, type CSSProperties, type ReactNode } from "react";
import { cx } from "@/utils/cx";
import type { FlowClock } from "./clock";
import { arrowHead, wireGeometry, zoneGeometry, zonePath } from "./geometry";
import { pickLayout } from "./layout";
import { buildTimeline, easeInOut, frameAt, progressOf, scenarioPath, travelTime } from "./timeline";
import type { FlowEdge, FlowGeometry, FlowLayout, FlowScenario, PacketKind, Placement, Rect, Timeline, WireGeometry } from "./types";

// 箱（HTML）を CSS Grid に置き、その下に線（SVG）を敷き、線の上をパケットが流れる図。
// 箱の位置は描いたあとに測る（文字の幅・折り返しに線が追従する）。毎フレームの更新は DOM を直接書き換え、React を通さない

/** 箱。element はレイアウトごとに描き分けたいときは関数にする */
export type FlowNode = { id: string; element: ReactNode | ((layout: string) => ReactNode) };

export type FlowStageProps = {
  nodes: FlowNode[];
  edges: FlowEdge[];
  layouts: FlowLayout[];
  scenario: FlowScenario | null;
  /** false なら今の絵で止める */
  playing: boolean;
  /** 動きを減らす設定。パケットを出さず、通り道をすべて示す */
  still: boolean;
  clock?: FlowClock;
  /** 1 周したとき（次の流れへ進めるなど） */
  onLoop?: () => void;
  onTimeline?: (timeline: Timeline | null) => void;
  className?: string;
};

const TRAIL = 26;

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

type PacketRefs = { g: SVGGElement; trail: SVGPathElement; dot: SVGCircleElement; d: string; length: number };

const setData = (el: Element, name: string, value: string | null) => {
  if (el.getAttribute(name) === value) return;
  if (value === null) el.removeAttribute(name);
  else el.setAttribute(name, value);
};

export function FlowStage({ nodes, edges, layouts, scenario, playing, still, clock, onLoop, onTimeline, className }: FlowStageProps) {
  const rootRef = useRef<HTMLDivElement>(null);
  const gridRef = useRef<HTMLDivElement>(null);
  const [layoutId, setLayoutId] = useState(() => pickLayout(layouts, Infinity).id);
  const layout = layouts.find((l) => l.id === layoutId) ?? pickLayout(layouts, Infinity);
  const [geometry, setGeometry] = useState<FlowGeometry | null>(null);
  const [inView, setInView] = useState(false);

  const edgeMap = useMemo(() => new Map(edges.map((e) => [e.id, e])), [edges]);
  const path = useMemo(() => (scenario ? scenarioPath(scenario, edgeMap) : null), [scenario, edgeMap]);
  const timeline = useMemo(
    () => (scenario && geometry ? buildTimeline(scenario, { edges: edgeMap, travel: (id) => travelTime(geometry.wires.get(id)?.length ?? 0) }) : null),
    [scenario, geometry, edgeMap],
  );

  const nodeKey = nodes.map((n) => n.id).join(" ");
  const nodeEls = useRef(new Map<string, HTMLElement>());
  const hotEls = useRef(new Map<string, SVGGElement>());
  const packetEls = useRef<(PacketRefs | undefined)[]>([]);
  const tRef = useRef(0);
  const scenarioRef = useRef<string | null>(null);
  // 毎フレームの描画が読む最新の値と、測る・描く処理（描くたびに差し替える）
  const live = useRef({ timeline, path, still, clock, onLoop });
  const measure = useRef(() => {});
  const draw = useRef((t: number) => void t);
  useLayoutEffect(() => {
    live.current = { timeline, path, still, clock, onLoop };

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
      const { timeline: tl, path: p, still: complete, clock: c } = live.current;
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
        const visible = !complete && t >= packet.start && t < packet.end;
        refs.g.style.visibility = visible ? "visible" : "hidden";
        if (!visible) return;
        const d = refs.trail.getAttribute("d") ?? "";
        if (refs.d !== d) {
          refs.d = d;
          refs.length = refs.trail.getTotalLength();
        }
        const k = easeInOut(progressOf(packet.start, packet.end, t));
        const s = packet.reverse ? refs.length * (1 - k) : refs.length * k;
        const pt = refs.trail.getPointAtLength(s);
        refs.dot.setAttribute("cx", pt.x.toFixed(1));
        refs.dot.setAttribute("cy", pt.y.toFixed(1));
        refs.trail.style.strokeDasharray = `${TRAIL} ${refs.length + TRAIL}`;
        refs.trail.style.strokeDashoffset = String(packet.reverse ? -s : -(s - TRAIL));
      });
      c?.set({ t: complete ? tl.end : t, timeline: tl, still: complete });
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
    onTimeline?.(timeline);
  }, [timeline, onTimeline]);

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
      draw.current(t);
      id = requestAnimationFrame(tick);
    });
    return () => cancelAnimationFrame(id);
  }, [timeline, scenario?.id, playing, still, inView]);

  const hidden = new Set(layout.hidden ?? []);
  const wires = geometry && geometry.layout === layout.id ? [...geometry.wires.values()] : [];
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
        {geometry && geometry.layout === layout.id && (
          <svg aria-hidden="true" className="pointer-events-none absolute inset-0 overflow-visible" width={geometry.width} height={geometry.height}>
            <g className="text-background-secondary-default">
              {geometry.zones.map((z) => (
                <path key={z.id} d={zonePath(z.rects)} fill="currentColor" />
              ))}
            </g>
            <g className="font-mono text-text-tertiary" fontSize={13}>
              {geometry.zones.map((z) =>
                z.label && z.rects[0] ? (
                  <text key={z.id} x={z.rects[0].x + 12} y={z.rects[0].y + 20} fill="currentColor">
                    {z.label}
                  </text>
                ) : null,
              )}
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
            <g>
              {timeline?.packets.map((p, i) => {
                const wire = geometry.wires.get(p.edge);
                if (!wire) return null;
                return (
                  <g
                    key={`${scenario?.id}:${i}`}
                    className={PACKET_CLASS[p.kind]}
                    style={{ visibility: "hidden" }}
                    ref={(el) => {
                      if (!el) return;
                      const trail = el.querySelector("path");
                      const dot = el.querySelector("circle");
                      if (trail && dot) packetEls.current[i] = { g: el, trail, dot, d: "", length: 0 };
                      return () => {
                        packetEls.current[i] = undefined;
                      };
                    }}
                  >
                    <path d={wire.d} fill="none" stroke="currentColor" strokeWidth={2.5} strokeLinecap="round" opacity={0.5} />
                    <circle r={4} fill="currentColor" />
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

function Wire({ wire, width }: { wire: WireGeometry; width: number }) {
  return (
    <>
      <path d={wire.d} fill="none" stroke="currentColor" strokeWidth={width} strokeLinejoin="round" />
      <path d={arrowHead(wire.points, 3 + width)} fill="currentColor" />
    </>
  );
}
