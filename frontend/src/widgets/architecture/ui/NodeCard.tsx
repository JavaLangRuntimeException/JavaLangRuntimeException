import { Fragment } from "react";
import { cx } from "@/utils/cx";
import type { ArchNode } from "../model/types";

// 構成図の箱。図（FlowStage）が外側の要素に data-path（流れの通り道）・data-active（処理中）を付けるので、
// group/flow でそれを受けて色を変える。押すと詳細（Inspector）に出す

/** ロゴ。同じ比率の面に小さく置き、普段は彩度を落とし、処理中・ホバー・フォーカス・選択中は本来の色 */
export function Logo({ name, className }: { name: string; className?: string }) {
  return (
    <span aria-hidden="true" className={cx("flex size-5 shrink-0 items-center justify-center rounded bg-background-tertiary-default", className)}>
      <img
        src={`/architecture/${name}.svg`}
        alt=""
        width={14}
        height={14}
        className="size-3.5 opacity-70 grayscale transition duration-200 group-hover/card:opacity-100 group-hover/card:grayscale-0 group-focus-visible/card:opacity-100 group-focus-visible/card:grayscale-0 group-aria-pressed/card:opacity-100 group-aria-pressed/card:grayscale-0 group-data-[active=true]/flow:opacity-100 group-data-[active=true]/flow:grayscale-0"
      />
    </span>
  );
}

export function NodeCard({
  node,
  layout,
  selected,
  onSelect,
  onHover,
}: {
  node: ArchNode;
  layout: string;
  selected: boolean;
  onSelect: (id: string) => void;
  onHover: (id: string | null) => void;
}) {
  if (node.variant === "route") {
    return (
      <span className="mx-2 flex min-w-0 flex-1 flex-col self-center rounded-md px-2 py-0.5 font-mono text-[13px] leading-[18px] text-text-tertiary transition-colors duration-200 group-data-[path=true]/flow:text-text-secondary group-data-[active=true]/flow:bg-accent-400/15 group-data-[active=true]/flow:text-accent-300">
        {(node.lines ?? [node.name]).map((line) => (
          <span key={line} className="[overflow-wrap:anywhere]">
            {line}
          </span>
        ))}
      </span>
    );
  }
  // 狭い画面では行を横に詰める（入るだけ並べ、語の途中では折らない）
  const columns = node.rows && node.rows.length > 2 && layout !== "wide" ? "grid-cols-[repeat(auto-fill,minmax(8.5rem,1fr))]" : "grid-cols-1";
  return (
    <button
      type="button"
      aria-pressed={selected}
      onClick={() => onSelect(node.id)}
      onPointerEnter={() => onHover(node.id)}
      onPointerLeave={() => onHover(null)}
      className={cx(
        "group/card flex w-full min-w-0 flex-col justify-center gap-0.5 rounded-lg border bg-background-primary-default px-2.5 py-1.5 text-left outline-none transition-colors duration-200",
        "border-separator-border hover:border-border-button-hover group-data-[path=true]/flow:border-border-button-hover group-data-[active=true]/flow:border-accent-400",
        "focus-visible:ring-2 focus-visible:ring-border-focus-ring aria-pressed:bg-background-tertiary-default",
        node.external && "border-dashed",
        node.variant === "panel" && layout === "wide" && "justify-start pt-3",
      )}
    >
      <span className="flex min-w-0 items-center gap-2">
        {node.logo && <Logo name={node.logo} />}
        <span className="min-w-0 text-[14px] leading-5 font-medium text-text-secondary transition-colors duration-200 [overflow-wrap:anywhere] group-data-[path=true]/flow:text-text-primary">
          {node.name.split("/").map((part, i) => (
            <Fragment key={i}>
              {i > 0 && (
                <>
                  /<wbr />
                </>
              )}
              {part}
            </Fragment>
          ))}
        </span>
      </span>
      {node.meta && <Meta text={node.meta} />}
      {node.meter && <Meter labels={node.meter} />}
      {node.gauge && <Gauge label={node.gauge} />}
      {node.rows && (
        <span className={cx("mt-1 grid gap-1", columns)}>
          {node.rows.map((row) => (
            <span
              key={row.id}
              data-flow-node={row.id}
              className="rounded px-1.5 py-0.5 font-mono text-[13px] leading-[18px] text-text-tertiary transition-colors duration-200 [overflow-wrap:anywhere] data-[path=true]:text-text-secondary data-[active=true]:bg-accent-400/15 data-[active=true]:text-accent-300"
            >
              {row.label}
            </span>
          ))}
        </span>
      )}
    </button>
  );
}

/**
 * 割合の帯（Argo Rollouts の重みなど）。値は図が外側の要素に付ける CSS 変数 --flow-value（0〜100）で、
 * 数字は CSS のカウンターで出す（毎フレームの更新に React を通さない）
 */
function Meter({ labels: [left, right] }: { labels: [string, string] }) {
  return (
    <span className="mt-1.5 flex flex-col gap-1" style={{ counterReset: "flow-a calc(100 - var(--flow-value, 0)) flow-b var(--flow-value, 0)" }}>
      <span aria-hidden="true" className="flex h-1.5 overflow-hidden rounded-full bg-border-button-hover">
        <span className="ms-auto h-full bg-chart-7 transition-[width] duration-500" style={{ width: "calc(var(--flow-value, 0) * 1%)" }} />
      </span>
      <span className="flex justify-between font-mono text-[13px] leading-[18px] text-text-tertiary">
        <span className="after:content-[counter(flow-a)'%'] after:ps-1">{left}</span>
        <span className="text-text-secondary after:content-[counter(flow-b)'%'] after:ps-1">{right}</span>
      </span>
    </span>
  );
}

/**
 * メタ情報の 1 行。「 · 」で区切った語ごとに 1 つの塊にして、語の途中（go-redis のハイフンなど）では折らない。
 * 枠より長い語だけは中で折る
 */
function Meta({ text }: { text: string }) {
  return (
    <span className="font-mono text-[13px] leading-[18px] text-text-tertiary">
      {text.split(" · ").map((part, i) => (
        <Fragment key={i}>
          {i > 0 && " · "}
          <span className="inline-block max-w-full [overflow-wrap:anywhere]">{part}</span>
        </Fragment>
      ))}
    </span>
  );
}

/** 値（--flow-value）をそのまま数で出す（関数の台数など）。数は CSS のカウンター */
function Gauge({ label }: { label: string }) {
  return (
    <span className="mt-1 flex items-baseline gap-2 font-mono text-[13px] leading-[18px] text-text-tertiary" style={{ counterReset: "flow-g var(--flow-value, 0)" }}>
      {label}
      <span className="text-text-primary transition-colors after:content-[counter(flow-g)] group-data-[value]/flow:text-chart-7" />
    </span>
  );
}
