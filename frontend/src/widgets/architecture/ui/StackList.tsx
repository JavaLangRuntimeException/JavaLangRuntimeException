import { Fragment } from "react";
import type { StackGroup } from "../model/stack";
import { Logo } from "./NodeCard";

// 使っているものの一覧（層ごとに、名前と版の定義リスト）。動かさない
export function StackList({ groups }: { groups: StackGroup[] }) {
  return (
    <div className="grid gap-x-10 gap-y-8 sm:grid-cols-2 xl:grid-cols-3">
      {groups.map((group) => (
        <section key={group.id} aria-labelledby={`stack-${group.id}`} className="min-w-0">
          <h3 id={`stack-${group.id}`} lang="en" className="meta border-b border-separator-border-strong pb-2">
            {group.label}
          </h3>
          <dl>
            {group.items.map((item) => (
              <div key={item.name} className="group/card flex items-center justify-between gap-4 border-b border-separator-border py-1.5">
                <dt className="flex min-w-0 flex-1 items-center gap-2 text-[14px] leading-5 text-text-secondary">
                  {item.logo ? <Logo name={item.logo} /> : <span aria-hidden="true" className="size-5 shrink-0" />}
                  <span className="min-w-0 [overflow-wrap:anywhere]">{item.name}</span>
                </dt>
                <dd className="max-w-[58%] shrink-0 text-right font-mono text-[13px] leading-[18px] text-text-tertiary">
                  {item.value.split(" · ").map((part, i) => (
                    <Fragment key={i}>
                      {i > 0 && " · "}
                      <span className="inline-block max-w-full [overflow-wrap:anywhere]">{part}</span>
                    </Fragment>
                  ))}
                </dd>
              </div>
            ))}
          </dl>
        </section>
      ))}
    </div>
  );
}
