import { useEffect, useRef, useState } from "react";
import { ServiceIcon } from "@/components/ServiceIcon";
import { flows, marksAt, type Flow, type FlowName, type Station } from "@/lib/flow";

const STEP_MS = 2400;
const END_MS = 3600;

const reduced = () => window.matchMedia("(prefers-reduced-motion: reduce)").matches;

/**
 * しくみの動く絵。駅（サービス）のあいだを、物が 1 歩ずつ動く。
 * 軽くするため、ライブラリも requestAnimationFrame も使わない（動きは CSS の transform、進めるのはタイマー 1 つ）。
 * 画面に見えている間だけ動き、止められる。動きを減らす設定の人には、勝手に動かさない（文を押すとその場面になる）
 */
export function FlowScene({ name }: { name: FlowName }) {
  const flow: Flow = flows[name];
  const root = useRef<HTMLElement>(null);
  const [step, setStep] = useState(0);
  const [playing, setPlaying] = useState(() => !reduced());
  const [visible, setVisible] = useState(false);

  useEffect(() => {
    const el = root.current;
    if (!el) return;
    const io = new IntersectionObserver(([e]) => setVisible(e?.isIntersecting ?? false), { threshold: 0.35 });
    io.observe(el);
    return () => io.disconnect();
  }, []);

  useEffect(() => {
    if (!playing || !visible) return;
    const last = step === flow.moves.length - 1;
    const t = setTimeout(() => setStep(last ? 0 : step + 1), last ? END_MS : STEP_MS);
    return () => clearTimeout(t);
  }, [playing, visible, step, flow]);

  const move = flow.moves[step]!;
  const before = marksAt(flow, step);
  const n = flow.stations.length;
  return (
    <figure ref={root} className="my-5 overflow-hidden rounded-lg border border-line" aria-label={flow.title}>
      <figcaption className="flex items-center justify-between gap-3 border-b border-line bg-surface-2 px-4 py-1.5">
        <span className="font-semibold text-ink">{flow.title}</span>
        <button type="button" className="rounded px-2 py-1 text-[13px] whitespace-nowrap text-accent hover:bg-surface pointer-coarse:min-h-[44px]" onClick={() => setPlaying((v) => !v)}>
          {playing ? "止める" : "動かす"}
        </button>
      </figcaption>
      <div aria-hidden className="relative px-2 pt-3 pb-4">
        <div className="relative h-9">
          {/* 場面が変わるたびに作り直して、CSS の動きを最初から始める */}
          <div key={step} className={`flow-ride ${move.from === move.to ? "flow-ride--stay" : ""}`} style={{ width: `${100 / n}%`, "--from": `${move.from * 100}%`, "--to": `${move.to * 100}%` } as React.CSSProperties}>
            <span className={`inline-block rounded-full border px-2.5 py-0.5 text-xs font-semibold whitespace-nowrap ${move.mark === "no" ? "border-bad bg-surface text-bad" : "border-primary bg-primary text-primary-ink"}`}>{move.item}</span>
          </div>
        </div>
        <ol className="relative grid" style={{ gridTemplateColumns: `repeat(${n}, minmax(0, 1fr))` }}>
          <li className="absolute top-5 border-t-2 border-dotted border-line-strong" style={{ left: `${50 / n}%`, right: `${50 / n}%` }} />
          {flow.stations.map((s, i) => (
            <li key={i} className="relative flex flex-col items-center gap-1 px-0.5 text-center">
              <StationIcon station={s} active={i === move.to} step={step} mark={before[i]} arriving={i === move.to ? move.mark : undefined} />
              <span className={`text-[11px] leading-4 sm:text-xs ${i === move.to ? "font-semibold text-ink" : "text-ink-2"}`}>{s.label}</span>
            </li>
          ))}
        </ol>
      </div>
      <ol className="border-t border-line py-1">
        {flow.moves.map((m, i) => (
          <li key={i}>
            <button
              type="button"
              aria-current={i === step ? "step" : undefined}
              className={`flex w-full gap-3 px-4 py-1.5 text-left pointer-coarse:min-h-[44px] pointer-coarse:items-center ${i === step ? "bg-accent-soft text-ink" : "text-ink-2 hover:bg-surface-2"}`}
              onClick={() => {
                setStep(i);
                setPlaying(false);
              }}
            >
              <span className="w-4 shrink-0 text-right font-semibold tabular-nums">{i + 1}</span>
              <span>{m.text}</span>
            </button>
          </li>
        ))}
      </ol>
    </figure>
  );
}

function StationIcon({ station, active, step, mark, arriving }: { station: Station; active: boolean; step: number; mark?: "ok" | "no"; arriving?: "ok" | "no" }) {
  const icon = station.icon;
  return (
    <span key={active ? step : "idle"} className={`relative inline-flex ${active ? (arriving === "no" ? "flow-no" : "flow-hop") : ""}`}>
      {icon === "user" || icon === "github" || icon === "clock" ? <PlainIcon id={icon} /> : <ServiceIcon id={icon} size={40} />}
      {active && arriving ? <Mark kind={arriving} late /> : mark && <Mark kind={mark} />}
    </span>
  );
}

function Mark({ kind, late }: { kind: "ok" | "no"; late?: boolean }) {
  return (
    <svg viewBox="0 0 16 16" className={`absolute -right-2 -bottom-1 size-5 ${kind === "ok" ? "text-ok" : "text-bad"} ${late ? "flow-mark" : ""}`}>
      <circle cx="8" cy="8" r="7.5" fill="var(--surface)" />
      <circle cx="8" cy="8" r="6.5" fill="currentColor" />
      <path d={kind === "ok" ? "m5 8.2 2.1 2.1L11 6" : "m5.5 5.5 5 5m0-5-5 5"} fill="none" stroke="var(--surface)" strokeWidth="1.6" />
    </svg>
  );
}

const plain = {
  user: "M12 11a3.5 3.5 0 1 0 0-7 3.5 3.5 0 0 0 0 7ZM5 20c0-4 3-6.5 7-6.5s7 2.5 7 6.5",
  github: "M7 7.5v9M7 7.5a2 2 0 1 0 0-4 2 2 0 0 0 0 4ZM7 20.5a2 2 0 1 0 0-4 2 2 0 0 0 0 4ZM17 9.5a2 2 0 1 0 0-4 2 2 0 0 0 0 4ZM17 9.5c0 4-10 2.5-10 7",
  clock: "M12 20a8 8 0 1 0 0-16 8 8 0 0 0 0 16ZM12 7.5V12H8.5",
};

function PlainIcon({ id }: { id: keyof typeof plain }) {
  return (
    <svg viewBox="0 0 24 24" width="40" height="40" className="shrink-0 rounded-[5px] border border-line-strong bg-surface text-ink-2">
      <path d={plain[id]} fill="none" stroke="currentColor" strokeWidth="1.4" />
    </svg>
  );
}
