import { Fragment, useEffect, useRef } from "react";
import { cx } from "@/utils/cx";
import type { FlowClock } from "./clock";
import { progressOf } from "./timeline";
import type { FlowSpan, Timeline } from "./types";

// 図と同じ時刻で進む、呼び出しの区間の表（APM のトレースの見た目）。バーの伸びは毎フレーム DOM を直接書き換える

type Row = { span: FlowSpan; li: HTMLLIElement; fill: HTMLSpanElement };

const stateOf = (span: FlowSpan, t: number) => (t < span.start ? "wait" : t < span.end ? "run" : "done");

export function TraceWaterfall({
  timeline,
  clock,
  nodeLabel,
  className,
  label,
}: {
  timeline: Timeline | null;
  clock: FlowClock;
  nodeLabel: (id: string) => string;
  className?: string;
  label?: string;
}) {
  const rows = useRef(new Map<number, Row>());

  useEffect(() => {
    const paint = ({ t, timeline: tl }: { t: number; timeline: Timeline | null }) => {
      if (!tl || tl !== timeline) return;
      for (const row of rows.current.values()) {
        const state = row.span.error && t >= row.span.end ? "error" : stateOf(row.span, t);
        if (row.li.dataset.state !== state) row.li.dataset.state = state;
        row.fill.style.scale = `${progressOf(row.span.start, row.span.end, t)} 1`;
      }
    };
    paint(clock.current());
    return clock.subscribe(paint);
  }, [clock, timeline]);

  if (!timeline) return null;
  const end = timeline.end || 1;
  return (
    <ol aria-label={label} className={cx("flex flex-col", className)}>
      {timeline.spans.map((span) => (
        <li
          key={span.id}
          data-state="wait"
          data-kind={span.error ? "error" : span.oneway ? "async" : "sync"}
          ref={(li) => {
            if (!li) return;
            const fill = li.querySelector<HTMLSpanElement>("[data-fill]");
            if (fill) rows.current.set(span.id, { span, li, fill });
            return () => {
              rows.current.delete(span.id);
            };
          }}
          className="group/row grid grid-cols-[minmax(0,1fr)] gap-x-4 gap-y-1 border-b border-separator-border py-1.5 last:border-b-0 sm:grid-cols-[minmax(0,10rem)_minmax(0,1fr)_minmax(0,28%)] sm:items-center"
        >
          <span
            className="min-w-0 truncate font-mono text-[13px] text-text-tertiary transition-colors group-data-[state=done]/row:text-text-secondary group-data-[state=error]/row:text-text-error-primary group-data-[state=run]/row:text-text-primary"
            style={{ paddingLeft: `${Math.min(span.depth, 6) * 0.5}rem` }}
          >
            {nodeLabel(span.node)}
          </span>
          <span className="min-w-0 font-mono text-[13px] text-text-tertiary transition-colors [overflow-wrap:anywhere] group-data-[state=done]/row:text-text-secondary group-data-[state=error]/row:text-text-error-primary group-data-[state=run]/row:text-text-primary max-sm:pl-3">
            <Breakable text={span.op ?? ""} />
          </span>
          <span aria-hidden="true" className="relative h-1.5 rounded-full bg-background-tertiary-default max-sm:ml-3">
            <span
              className="absolute inset-y-0 rounded-full bg-separator-border-strong"
              style={{ left: `${(span.start / end) * 100}%`, width: `max(3px, ${((span.end - span.start) / end) * 100}%)` }}
            >
              <span
                data-fill=""
                className="block h-full origin-left rounded-full bg-accent-400 group-data-[kind=async]/row:bg-chart-8 group-data-[state=done]/row:bg-border-button-hover group-data-[state=error]/row:bg-text-error-primary"
                style={{ scale: "0 1" }}
              />
            </span>
          </span>
        </li>
      ))}
    </ol>
  );
}

/** パスやパッケージ名は「/」「.」の後ろで折れるようにする（語の途中で折らない） */
function Breakable({ text }: { text: string }) {
  const parts = text.split(/(?<=[/.])/);
  return parts.map((part, i) => (
    <Fragment key={i}>
      {part}
      {i < parts.length - 1 && <wbr />}
    </Fragment>
  ));
}
