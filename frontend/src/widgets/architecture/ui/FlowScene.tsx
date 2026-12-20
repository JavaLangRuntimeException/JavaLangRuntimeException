import { useCallback, useMemo, useState, type ReactNode } from "react";
import { RiPauseLine, RiPlayLine } from "@remixicon/react";
import { Button } from "@/components/base/buttons/button";
import { useT } from "@/shared/lib/i18n";
import { FlowStage, TraceWaterfall, useFlowClock, type FlowNode, type Timeline } from "@/shared/ui/flow";
import { useStill } from "@/shared/ui/motion";
import { cx } from "@/utils/cx";
import type { ArchNode, ArchScene } from "../model/types";
import { Logo, NodeCard } from "./NodeCard";

// 1 つの図: 流れの選択（すべてを順に / 1 つを繰り返す）・一時停止、図、パケットの色の凡例、トレース、選んだ箱の詳細

const ALL = "all";

export function FlowScene({ scene, label }: { scene: ArchScene; label: string }) {
  const t = useT();
  const still = useStill();
  const clock = useFlowClock();
  const [mode, setMode] = useState<string>(ALL);
  const [index, setIndex] = useState(0);
  const [playing, setPlaying] = useState(true);
  const [selected, setSelected] = useState<string | null>(null);
  const [hovered, setHovered] = useState<string | null>(null);
  const [timeline, setTimeline] = useState<Timeline | null>(null);

  const scenario = (mode === ALL ? scene.scenarios[index] : scene.scenarios.find((s) => s.id === mode)) ?? scene.scenarios[0];
  const byId = useMemo(() => new Map(scene.nodes.map((n) => [n.id, n])), [scene]);
  const inspected = byId.get(hovered ?? selected ?? scenario.focus ?? scenario.root);

  const onLoop = useCallback(() => {
    if (mode === ALL) setIndex((i) => (i + 1) % scene.scenarios.length);
  }, [mode, scene.scenarios.length]);
  const onSelect = useCallback((id: string) => setSelected((cur) => (cur === id ? null : id)), []);

  const nodes = useMemo<FlowNode[]>(
    () =>
      scene.nodes.map((node) => ({
        id: node.id,
        element: (layout: string) => <NodeCard node={node} layout={layout} selected={selected === node.id} onSelect={onSelect} onHover={setHovered} />,
      })),
    [scene.nodes, selected, onSelect],
  );

  const pick = (id: string) => {
    setMode(id);
    setPlaying(true);
  };

  return (
    <div className="flex flex-col gap-4" role="group" aria-label={label}>
      <div className="flex items-start justify-between gap-3">
        <div role="group" aria-label={t({ ja: "流れ", en: "Flows" })} className="flex flex-wrap gap-1.5">
          <Chip pressed={mode === ALL} onClick={() => pick(ALL)}>
            {t({ ja: "すべて", en: "All" })}
          </Chip>
          {scene.scenarios.map((s) => (
            <Chip key={s.id} pressed={mode === s.id} current={mode === ALL && scenario.id === s.id} onClick={() => pick(s.id)}>
              {s.label}
            </Chip>
          ))}
        </div>
        {!still && (
          <Button
            variant="secondary"
            size="small"
            iconOnly
            leadingIcon={playing ? RiPauseLine : RiPlayLine}
            aria-label={playing ? t({ ja: "一時停止", en: "Pause" }) : t({ ja: "再生", en: "Play" })}
            onClick={() => setPlaying((p) => !p)}
            className="shrink-0"
          />
        )}
      </div>

      <FlowStage
        nodes={nodes}
        edges={scene.edges}
        layouts={scene.layouts}
        scenario={scenario}
        playing={playing}
        still={still}
        clock={clock}
        onLoop={onLoop}
        onTimeline={setTimeline}
      />

      <Legend />

      <div className="grid gap-x-8 gap-y-6 border-t border-separator-border pt-4 lg:grid-cols-[minmax(0,1.6fr)_minmax(0,1fr)]">
        <div className="min-w-0">
          <p className="meta mb-1" lang="en">
            trace · {scenario.label}
          </p>
          <TraceWaterfall timeline={timeline} clock={clock} nodeLabel={(id) => byId.get(id)?.trace ?? byId.get(id)?.name ?? id} label={`trace ${scenario.label}`} />
        </div>
        {inspected && <Inspector node={inspected} />}
      </div>
    </div>
  );
}

function Chip({ pressed, current, onClick, children }: { pressed: boolean; current?: boolean; onClick: () => void; children: ReactNode }) {
  return (
    <button
      type="button"
      aria-pressed={pressed}
      onClick={onClick}
      className={cx(
        "press rounded-md border px-2.5 py-1 font-mono text-[13px] leading-5 outline-none focus-visible:ring-2 focus-visible:ring-border-focus-ring",
        pressed
          ? "border-accent-400 bg-accent-400/10 text-accent-300"
          : current
            ? "border-border-button-hover text-text-primary"
            : "border-separator-border-strong text-text-secondary hover:border-border-button-hover hover:text-text-primary",
      )}
    >
      {children}
    </button>
  );
}

function Legend() {
  const t = useT();
  const items = [
    { dot: "bg-accent-400", label: t({ ja: "リクエスト", en: "request" }) },
    { dot: "bg-chart-7", label: t({ ja: "レスポンス", en: "response" }) },
    { dot: "bg-chart-8", label: t({ ja: "非同期", en: "async" }) },
    { dot: "bg-text-error-primary", label: t({ ja: "エラー", en: "error" }) },
  ];
  return (
    <ul className="flex flex-wrap gap-x-5 gap-y-1">
      {items.map((item) => (
        <li key={item.label} className="meta flex items-center gap-1.5">
          <span aria-hidden="true" className={cx("size-2 rounded-full", item.dot)} />
          {item.label}
        </li>
      ))}
    </ul>
  );
}

function Inspector({ node }: { node: ArchNode }) {
  return (
    <section aria-label={node.name} className="min-w-0">
      <p className="flex items-center gap-2">
        {node.logo && <Logo name={node.logo} />}
        <span className="text-body-1-semibold text-text-primary">{node.name}</span>
        {node.meta && <span className="meta">{node.meta}</span>}
      </p>
      {node.details && node.details.length > 0 && (
        <dl className="mt-2 grid grid-cols-[minmax(0,auto)_minmax(0,1fr)] gap-x-4 gap-y-1">
          {node.details.map(([k, v]) => (
            <div key={k} className="contents">
              <dt className="meta">{k}</dt>
              <dd className="font-mono text-[13px] leading-[1.6] text-text-secondary [overflow-wrap:anywhere]">{v}</dd>
            </div>
          ))}
        </dl>
      )}
    </section>
  );
}
