import { useState } from "react";
import { useSearchParams } from "react-router";
import { useHostingOptions, useLogs, useService, useServiceAction } from "@/api/console";
import { describeMutationError } from "@/api/errors";
import { confirmAction } from "@/components/Confirm";
import { btn, btnDanger, Field, input } from "@/components/Form";
import { EmptyState, PageHeader, Panel, Skeleton } from "@/components/Page";
import { QueryError } from "@/components/QueryError";
import { formatBytes, formatDateTime } from "@/lib/format";
import { prettyLog } from "@/lib/resources";
import { CoreDisabled } from "@/pages/TablesPage";

type Group = { name: string; lines: number; bytes: number; lastMs: number };

const ranges = [
  { ms: 15 * 60_000, label: "15 分" },
  { ms: 3_600_000, label: "1 時間" },
  { ms: 86_400_000, label: "1 日" },
  { ms: 14 * 86_400_000, label: "14 日" },
];

export function LogsPage() {
  const options = useHostingOptions();
  const enabled = options.data?.coreEnabled === true;
  // 開いているグループは URL に持つ（関数の画面などから、じかに開ける）
  const [params, setParams] = useSearchParams();
  const group = params.get("group") ?? "";
  const groups = useService<Group[] | null>("logs/groups", {}, { enabled: enabled && group === "" });
  return (
    <>
      <PageHeader title="CloudWatch Logs" description="関数と Web Apps のサーバーが標準出力に書いたものを集めて、14 日残します。関数は、何も設定しなくても集まります。" />
      {options.isPending ? (
        <Skeleton className="h-40" />
      ) : options.isError ? (
        <QueryError error={options.error} onRetry={() => void options.refetch()} />
      ) : !enabled ? (
        <CoreDisabled />
      ) : group !== "" ? (
        <Search key={group} group={group} onClose={() => setParams({})} />
      ) : (
        <Panel title="ロググループ">
          {groups.isPending ? (
            <div className="p-4">
              <Skeleton className="h-24" />
            </div>
          ) : groups.isError ? (
            <div className="p-4">
              <QueryError error={groups.error} onRetry={() => void groups.refetch()} />
            </div>
          ) : !groups.data?.length ? (
            <EmptyState title="まだログがありません">関数が動いて何か出力すると、ここに出ます。</EmptyState>
          ) : (
            <div className="overflow-x-auto">
              <table className="w-full min-w-[520px] text-left">
                <thead className="border-b border-line bg-surface-2 text-[13px] text-ink-2">
                  <tr>
                    <th className="px-4 py-2 font-semibold">名前</th>
                    <th className="px-4 py-2 font-semibold">最後の行</th>
                    <th className="px-4 py-2 text-right font-semibold">行</th>
                    <th className="px-4 py-2 text-right font-semibold">大きさ</th>
                  </tr>
                </thead>
                <tbody className="divide-y divide-line [&>tr:hover]:bg-surface-2">
                  {groups.data.map((g) => (
                    <tr key={g.name}>
                      <td className="px-4 py-2.5">
                        <button type="button" className="text-left font-mono text-[13px] font-medium break-all text-accent hover:underline pointer-coarse:min-h-[44px]" onClick={() => setParams({ group: g.name })}>
                          {g.name}
                        </button>
                      </td>
                      <td className="px-4 py-2.5 whitespace-nowrap text-ink-2">{g.lastMs ? formatDateTime(g.lastMs) : "—"}</td>
                      <td className="px-4 py-2.5 text-right">{g.lines.toLocaleString()}</td>
                      <td className="px-4 py-2.5 text-right whitespace-nowrap">{formatBytes(g.bytes)}</td>
                    </tr>
                  ))}
                </tbody>
              </table>
            </div>
          )}
        </Panel>
      )}
    </>
  );
}

function Search({ group, onClose }: { group: string; onClose: () => void }) {
  const [text, setText] = useState("");
  const [search, setSearch] = useState("");
  const [rangeMs, setRangeMs] = useState(3_600_000);
  const [live, setLive] = useState(true);
  const logs = useLogs({ name: group, text: search, rangeMs }, live);
  const remove = useServiceAction();
  const lines = logs.data?.pages.flat() ?? [];
  return (
    <Panel
      title={<span className="font-mono text-[15px] break-all">{group}</span>}
      aside={
        <button type="button" className="whitespace-nowrap text-accent hover:underline pointer-coarse:min-h-[44px]" onClick={onClose}>
          一覧に戻る
        </button>
      }
    >
      <form
        className="flex flex-wrap items-end gap-3 border-b border-line px-4 py-3"
        onSubmit={(e) => {
          e.preventDefault();
          setSearch(text.trim());
        }}
      >
        <div className="min-w-0 flex-1 basis-56">
          <Field label="含む文字">
            <input className={input} value={text} onChange={(e) => setText(e.target.value)} placeholder="error" autoComplete="off" spellCheck={false} />
          </Field>
        </div>
        <Field label="範囲">
          <select className={input} value={rangeMs} onChange={(e) => setRangeMs(Number(e.target.value))}>
            {ranges.map((r) => (
              <option key={r.ms} value={r.ms}>
                {r.label}
              </option>
            ))}
          </select>
        </Field>
        <button type="submit" className={btn}>
          さがす
        </button>
        <label className="inline-flex cursor-pointer items-center gap-2 py-1 pointer-coarse:min-h-[44px]">
          <input type="checkbox" checked={live} onChange={(e) => setLive(e.target.checked)} />
          読み直し続ける
        </label>
      </form>
      {logs.isPending ? (
        <div className="p-4">
          <Skeleton className="h-40" />
        </div>
      ) : logs.isError ? (
        <div className="p-4">
          <QueryError error={logs.error} onRetry={() => void logs.refetch()} />
        </div>
      ) : lines.length === 0 ? (
        <p className="px-4 py-3 text-muted">この範囲にはありません。</p>
      ) : (
        <ol className="divide-y divide-line">
          {lines.map((l) => (
            <li key={l.id}>
              <details className="group px-4 py-1.5 hover:bg-surface-2">
                <summary className="flex cursor-pointer list-none flex-wrap gap-x-4 font-mono text-[13px] sm:flex-nowrap">
                  <time className="shrink-0 text-muted">{formatDateTime(l.atMs)}</time>
                  <span className="min-w-0 flex-1 basis-full truncate sm:basis-0">{l.message}</span>
                </summary>
                <pre className="mt-2 overflow-x-auto rounded border border-line bg-surface p-3 font-mono text-[13px] leading-6 break-all whitespace-pre-wrap">{prettyLog(l.message)}</pre>
                <p className="mt-1 text-xs break-all text-muted">{l.stream}</p>
              </details>
            </li>
          ))}
        </ol>
      )}
      {logs.hasNextPage && (
        <div className="border-t border-line px-4 py-3">
          <button
            type="button"
            className={btn}
            disabled={logs.isFetchingNextPage}
            onClick={() => {
              setLive(false); // 古いほうを読んでいる間は、読み直さない（読んだ全部のページを取り直すため）
              void logs.fetchNextPage();
            }}
          >
            {logs.isFetchingNextPage ? "読んでいます…" : "もっと前を読む"}
          </button>
        </div>
      )}
      <div className="flex flex-wrap items-center gap-3 border-t border-line px-4 py-3">
        <button type="button" className={btnDanger} disabled={remove.isPending} onClick={async () => (await confirmAction(`${group} の今までの行を全部消します。元に戻せません。`, { action: "全部消す" })) && remove.mutate({ operation: "logs/delete", body: { name: group } }, { onSuccess: onClose })}>
          このログを消す
        </button>
        {remove.isError && (
          <p role="alert" className="text-bad">
            {describeMutationError(remove.error)}
          </p>
        )}
      </div>
    </Panel>
  );
}
