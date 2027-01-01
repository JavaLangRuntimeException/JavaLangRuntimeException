import { useState } from "react";
import { useHostingOptions, useResourceMutations, useResources, useService, useServiceAction } from "@/api/console";
import { describeMutationError } from "@/api/errors";
import { confirmAction } from "@/components/Confirm";
import { btn, btnPrimary, Field, input, Status } from "@/components/Form";
import { Panel, Skeleton } from "@/components/Page";
import { QueryError } from "@/components/QueryError";
import { formatBytes, formatDateTime } from "@/lib/format";
import { emptySnapshot } from "@/lib/resources";

type Snapshot = { id: string; database: string; kind: string; state: string; atMs: number; bytes: number; message: string };
type Restore = { snapshot: string; target: string; state: string; atMs: number; message: string };
type Listing = { snapshots: Snapshot[] | null; restores: Restore[] | null; freeBytes: number };

const states = { creating: ["warn", "作成中"], available: ["ok", "使える"], failed: ["bad", "失敗"] } as const;

function State({ state, restore, message }: { state: string; restore?: boolean; message: string }) {
  const [level, label] = states[state as keyof typeof states] ?? (["off", state] as const);
  return (
    <>
      <Status level={level} label={restore ? { creating: "戻しています", available: "戻しました", failed: "失敗" }[state] ?? state : label} />
      {message && <span className="block text-xs break-all text-bad">{message}</span>}
    </>
  );
}

/** RDS のスナップショット。手で取る・毎日取る・別のデータベースに戻す */
export function Snapshots({ database }: { database: string }) {
  const core = useHostingOptions().data?.coreEnabled === true;
  const list = useService<Listing>("snapshots/list", {}, { enabled: core, interval: 5_000 });
  const action = useServiceAction();
  const [restoring, setRestoring] = useState<string | null>(null);
  const [target, setTarget] = useState("");
  if (!core) return null;
  const snapshots = (list.data?.snapshots ?? []).filter((s) => s.database === database);
  const restores = (list.data?.restores ?? []).filter((r) => snapshots.some((s) => s.id === r.snapshot));
  return (
    <Panel
      title="スナップショット"
      aside={
        <button type="button" className="text-accent hover:underline disabled:opacity-50 pointer-coarse:min-h-[44px]" disabled={action.isPending} onClick={() => action.mutate({ operation: "snapshots/create", body: { database } })}>
          今すぐ取る
        </button>
      }
    >
      <Policy database={database} />
      {action.isError && (
        <p role="alert" className="border-b border-line px-4 py-2 text-bad">
          {describeMutationError(action.error)}
        </p>
      )}
      {restoring !== null && (
        <form
          className="space-y-3 border-b border-line bg-surface-2 px-4 py-4"
          onSubmit={(e) => {
            e.preventDefault();
            action.mutate({ operation: "snapshots/restore", body: { id: restoring, target: target.trim() } }, { onSuccess: () => setRestoring(null) });
          }}
        >
          <Field label="戻した中身を入れる、新しいデータベースの名前" hint="今のデータベースは上書きしません。中を確かめてから、関数のつなぎ先を新しいほうに変えてください">
            <input className={`${input} max-w-sm`} value={target} onChange={(e) => setTarget(e.target.value)} autoComplete="off" spellCheck={false} />
          </Field>
          <div className="flex flex-wrap gap-3">
            <button type="submit" className={btnPrimary} disabled={action.isPending || target.trim() === ""}>
              {action.isPending ? "頼んでいます…" : "新しいデータベースに戻す"}
            </button>
            <button type="button" className={btn} onClick={() => setRestoring(null)}>
              やめる
            </button>
          </div>
        </form>
      )}
      {list.isPending ? (
        <div className="p-4">
          <Skeleton className="h-16" />
        </div>
      ) : list.isError ? (
        <div className="p-4">
          <QueryError error={list.error} onRetry={() => void list.refetch()} />
        </div>
      ) : snapshots.length === 0 ? (
        <p className="px-4 py-3 text-muted">まだありません。</p>
      ) : (
        <ul className="divide-y divide-line">
          {snapshots.map((s) => (
            <li key={s.id} className="flex flex-wrap items-center gap-x-5 gap-y-1 px-4 py-2.5">
              <span className="min-w-0 flex-1 basis-56">
                <span className="block font-medium">{formatDateTime(s.atMs)}</span>
                <span className="block text-xs text-muted">
                  {s.kind === "automatic" ? "自動" : "手動"}
                  {s.state === "available" && `・${formatBytes(s.bytes)}`}
                </span>
              </span>
              <span>
                <State state={s.state} message={s.message} />
              </span>
              <span className="ml-auto flex gap-1">
                {s.state === "available" && (
                  <button
                    type="button"
                    className="rounded px-2 py-1 text-accent hover:bg-surface-2 pointer-coarse:min-h-[44px] pointer-coarse:min-w-[44px]"
                    onClick={() => {
                      setRestoring(s.id);
                      setTarget(`${database}-copy`.slice(0, 40));
                    }}
                  >
                    戻す
                  </button>
                )}
                {s.state !== "creating" && (
                  <button
                    type="button"
                    className="rounded px-2 py-1 text-bad hover:bg-surface-2 pointer-coarse:min-h-[44px] pointer-coarse:min-w-[44px]"
                    aria-label={`${formatDateTime(s.atMs)} のスナップショットを消す`}
                    disabled={action.isPending}
                    onClick={async () => (await confirmAction(`${formatDateTime(s.atMs)} のスナップショットを消します。元に戻せません。`)) && action.mutate({ operation: "snapshots/delete", body: { id: s.id } })}
                  >
                    消す
                  </button>
                )}
              </span>
            </li>
          ))}
        </ul>
      )}
      {restores.length > 0 && (
        <ul className="border-t border-line bg-surface-2 px-4 py-2.5">
          {restores.map((r) => (
            <li key={`${r.snapshot}-${r.target}-${r.atMs}`} className="flex flex-wrap gap-x-4">
              <span>{formatDateTime(r.atMs)}</span>
              <span>→ {r.target}</span>
              <State state={r.state} message={r.message} restore />
            </li>
          ))}
        </ul>
      )}
      {list.data && <p className="border-t border-line px-4 py-2 text-xs text-muted">置き場所の空き {formatBytes(list.data.freeBytes)}。スナップショットは同じ Mac mini の中にあるので、本体が壊れたときの備えにはなりません。</p>}
    </Panel>
  );
}

/** 毎日取るかどうか。リポジトリの YAML（SnapshotPolicy）で持つ */
function Policy({ database }: { database: string }) {
  const policies = useResources("snapshots", emptySnapshot);
  const { apply, remove } = useResourceMutations("snapshots");
  const current = policies.data?.find((p) => p.name === database);
  const spec = current?.spec;
  const [draft, setDraft] = useState<{ hour: number; retentionDays: number } | null>(null);
  const revision = current?.source?.revision ?? "";
  const error = apply.error ?? remove.error;
  if (policies.isPending) return null;
  const shown = draft ?? spec ?? emptySnapshot;
  return (
    <div className="space-y-3 border-b border-line px-4 py-3">
      {draft === null ? (
        <div className="flex flex-wrap items-center gap-3">
          <p>{spec ? `毎日 ${spec.hour} 時に自動で取り、${spec.retentionDays} 日残します。` : current ? "自動で取る決まりの YAML を読めません。" : "自動では取っていません。"}</p>
          <button type="button" className={`${btn} ml-auto`} onClick={() => setDraft(shown)}>
            {spec ? "変える" : "毎日取る"}
          </button>
        </div>
      ) : (
        <>
          <div className="flex flex-wrap items-end gap-3">
            <Field label="取る時刻">
              <select className={input} value={shown.hour} onChange={(e) => setDraft({ ...shown, hour: Number(e.target.value) })}>
                {Array.from({ length: 24 }, (_, h) => (
                  <option key={h} value={h}>
                    {h} 時
                  </option>
                ))}
              </select>
            </Field>
            <Field label="残す日数（1〜35）">
              <input className={`${input} max-w-28`} type="number" min={1} max={35} value={shown.retentionDays} onChange={(e) => setDraft({ ...shown, retentionDays: Number(e.target.value) })} />
            </Field>
          </div>
          <div className="flex flex-wrap gap-3">
            <button type="button" className={btnPrimary} disabled={apply.isPending} onClick={() => apply.mutate({ name: database, specJson: JSON.stringify(shown), yaml: "", revision }, { onSuccess: () => setDraft(null) })}>
              {apply.isPending ? "保存中…" : "保存する"}
            </button>
            <button type="button" className={btn} onClick={() => setDraft(null)}>
              やめる
            </button>
            {current && (
              <button
                type="button"
                className={`${btn} text-bad`}
                disabled={remove.isPending}
                onClick={async () => (await confirmAction(`${database} を自動で取るのをやめます。今あるスナップショットは残ります。`, { action: "自動をやめる" })) && remove.mutate({ name: database, revision }, { onSuccess: () => setDraft(null) })}
              >
                自動をやめる
              </button>
            )}
          </div>
        </>
      )}
      {error != null && (
        <p role="alert" className="text-bad">
          {describeMutationError(error)}
        </p>
      )}
    </div>
  );
}
