import { useCallback, useMemo, useState } from "react";
import { RiPauseLine, RiPlayLine } from "@remixicon/react";
import { Button } from "@/components/base/buttons/button";
import { useT } from "@/shared/lib/i18n";
import { FlowStage, trafficFlows, type FlowNode } from "@/shared/ui/flow";
import { useStill } from "@/shared/ui/motion";
import { cx } from "@/utils/cx";
import type { ArchNode, ArchScene } from "../model/types";
import { Logo, NodeCard } from "./NodeCard";

// 1 つの図: 図（流れを順に繰り返す）、パケットの色の凡例と一時停止、選んだ箱の詳細

export function FlowScene({ scene, label }: { scene: ArchScene; label: string }) {
  const t = useT();
  const still = useStill();
  const [index, setIndex] = useState(0);
  const [playing, setPlaying] = useState(true);
  const [selected, setSelected] = useState<string | null>(null);
  const [hovered, setHovered] = useState<string | null>(null);

  const scenario = scene.scenarios[index] ?? scene.scenarios[0];
  const byId = useMemo(() => new Map(scene.nodes.map((n) => [n.id, n])), [scene]);
  const inspected = byId.get(hovered ?? selected ?? scenario.focus ?? scenario.root);

  const onLoop = useCallback(() => setIndex((i) => (i + 1) % scene.scenarios.length), [scene.scenarios.length]);
  const onSelect = useCallback((id: string) => setSelected((cur) => (cur === id ? null : id)), []);

  const nodes = useMemo<FlowNode[]>(
    () =>
      scene.nodes.map((node) => ({
        id: node.id,
        plate: node.variant === "panel",
        element: (layout: string) => <NodeCard node={node} layout={layout} selected={selected === node.id} onSelect={onSelect} onHover={setHovered} />,
      })),
    [scene.nodes, selected, onSelect],
  );
  // 背景の流れ: 流れの中の呼び出し方（返事を待つか）から、線ごとに何を行き来させるかを決める
  const traffic = useMemo(() => (scene.traffic === 0 ? undefined : trafficFlows(scene.edges, scene.scenarios)), [scene]);

  return (
    <div className="flex flex-col gap-4" role="group" aria-label={label}>
      <FlowStage
        nodes={nodes}
        edges={scene.edges}
        layouts={scene.layouts}
        scenario={scenario}
        playing={playing}
        still={still}
        traffic={traffic}
        trafficRate={scene.traffic}
        onLoop={onLoop}
      />

      <div className="flex items-center justify-between gap-3">
        <Legend />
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

      {/* 全部の箱の詳細を同じ場所に重ね、1 つだけ見せる（流れが替わっても高さが変わらず、下の内容が動かない） */}
      <div className="grid border-t border-separator-border pt-4">
        {scene.nodes.map((node) => (
          <div key={node.id} className={cx("col-start-1 row-start-1 min-w-0", node !== inspected && "invisible")}>
            <Inspector node={node} />
          </div>
        ))}
      </div>
    </div>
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
            <div key={`${k} ${v}`} className="contents">
              <dt className="meta">{k}</dt>
              <dd className="font-mono text-[13px] leading-[1.6] text-text-secondary [overflow-wrap:anywhere]">{v}</dd>
            </div>
          ))}
        </dl>
      )}
    </section>
  );
}
