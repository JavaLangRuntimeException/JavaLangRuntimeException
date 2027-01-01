import { useState } from "react";
import { consoleApi, useFunctions, useQueues, useResourceMutations, useResources, useService, useServiceAction, useUpcoming } from "@/api/console";
import { describeMutationError } from "@/api/errors";
import { confirmAction } from "@/components/Confirm";
import { DeployHistory } from "@/components/Deploy";
import { btn, Field, input, Legend, Status } from "@/components/Form";
import { Mono, Panel } from "@/components/Page";
import { ResourceEditor } from "@/components/ResourceEditor";
import { Back, ResourcePage, ResourceTable, type Resource } from "@/components/ResourceList";
import { formatDateTime } from "@/lib/format";
import { emptySchedule, everyUnits, expressionOf, weekdays, whenOf, whenText, type ScheduleSpec, type When } from "@/lib/resources";

type Run = { id: number; atMs: number; attempts: number; state: string; message: string };
type ScheduleStatus = { nextMs: number; runs: Run[] | null };

const runStates = { ok: ["ok", "成功"], failed: ["bad", "失敗"], waiting: ["warn", "やり直し待ち"], skipped: ["off", "とばした"] } as const;

function RunState({ run }: { run: Run }) {
  const [level, label] = runStates[run.state as keyof typeof runStates] ?? (["off", run.state] as const);
  return <Status level={level} label={run.attempts > 1 ? `${label}（${run.attempts} 回目）` : label} />;
}

const targetText = (s: ScheduleSpec) => (s.queue ? `キュー ${s.queue}` : `${s.function}${s.path || "/"}`);

export function SchedulesPage() {
  const [open, setOpen] = useState<string | null | undefined>(undefined);
  const schedules = useResources("schedules", emptySchedule);
  const status = useService<Record<string, ScheduleStatus>>("schedules/status", {}, { interval: 5_000 });
  const current = schedules.data?.find((s) => s.name === open);
  const close = () => setOpen(undefined);
  return (
    <ResourcePage title="EventBridge Scheduler" description="決まった時刻や間隔で、関数を呼ぶかキューにメッセージを入れます。失敗したら、間をあけてやり直します。" create="スケジュールを作る" listing={open === undefined} onCreate={() => setOpen(null)}>
      {open === null ? (
        <Editor resource={null} onClose={close} />
      ) : current ? (
        <Detail key={current.name} resource={current} status={status.data?.[current.name]} onClose={close} />
      ) : (
        <ResourceTable
          kind="schedules"
          title="スケジュール"
          query={schedules}
          onOpen={setOpen}
          empty={{ title: "まだスケジュールがありません", note: "「毎朝 9 時に集計の関数を呼ぶ」のように、いつ・何を呼ぶかを決めて作ります。" }}
          columns={[
            { label: "いつ", cell: ({ spec }) => whenText(spec.expression) },
            { label: "呼ぶもの", cell: ({ spec }) => <Mono>{targetText(spec)}</Mono> },
            { label: "次", cell: ({ name, spec }) => (spec.paused ? <Status level="off" label="停止中" /> : status.data?.[name]?.nextMs ? <span className="whitespace-nowrap">{formatDateTime(status.data[name].nextMs)}</span> : "—") },
            { label: "前回", cell: ({ name }) => (status.data?.[name]?.runs?.[0] ? <RunState run={status.data[name].runs![0]!} /> : "—") },
          ]}
        />
      )}
    </ResourcePage>
  );
}

function Detail({ resource, status, onClose }: { resource: Resource<ScheduleSpec>; status?: ScheduleStatus; onClose: () => void }) {
  const [editing, setEditing] = useState(resource.spec === null || !!resource.source?.problem);
  const run = useServiceAction();
  const { name, spec } = resource;
  if (editing || !spec) return <Editor resource={resource} onClose={() => (spec ? setEditing(false) : onClose())} onDeleted={onClose} />;
  return (
    <div className="space-y-4">
      <Panel title={name} aside={<Back onClick={onClose} />}>
        <div className="space-y-4 px-4 py-4">
          <dl className="grid gap-x-8 gap-y-3 sm:grid-cols-[auto_1fr]">
            <dt className="text-muted">いつ</dt>
            <dd>
              {whenText(spec.expression)}（{spec.timeZone}） <Mono>{spec.expression}</Mono>
            </dd>
            <dt className="text-muted">呼ぶもの</dt>
            <dd>
              <Mono>{targetText(spec)}</Mono>
            </dd>
            <dt className="text-muted">次</dt>
            <dd>{spec.paused ? <Status level="off" label="停止中" /> : status?.nextMs ? formatDateTime(status.nextMs) : "ありません"}</dd>
            <dt className="text-muted">失敗したとき</dt>
            <dd>{spec.maxRetries > 0 ? `${spec.maxRetries} 回まで、間をあけてやり直す` : "やり直さない"}</dd>
          </dl>
          <div className="flex flex-wrap gap-3">
            <button type="button" className={btn} onClick={() => setEditing(true)}>
              設定を変える
            </button>
            <button type="button" className={btn} disabled={run.isPending} onClick={() => run.mutate({ operation: "schedules/run", body: { name } })}>
              今すぐ実行
            </button>
          </div>
          {run.isError && (
            <p role="alert" className="text-bad">
              {describeMutationError(run.error)}
            </p>
          )}
        </div>
      </Panel>
      <Panel title="実行の結果">
        {!status?.runs?.length ? (
          <p className="px-4 py-3 text-muted">まだありません。</p>
        ) : (
          <ul className="divide-y divide-line">
            {status.runs.map((r) => (
              <li key={r.id} className="flex flex-wrap gap-x-6 gap-y-1 px-4 py-2.5">
                <span>{formatDateTime(r.atMs)}</span>
                <RunState run={r} />
                {r.message && <span className="basis-full break-all text-ink-2">{r.message}</span>}
              </li>
            ))}
          </ul>
        )}
      </Panel>
      <DeployHistory kind="schedules" name={name} revision={resource.source?.revision} />
    </div>
  );
}

const modes = [
  { id: "every", label: "一定の間隔" },
  { id: "daily", label: "毎日" },
  { id: "weekly", label: "毎週" },
  { id: "custom", label: "式で書く" },
] as const;

/** 選び方を変えたときの、はじめの値。時刻は引き継ぐ */
function switchMode(mode: When["mode"], now: When): When {
  const time = "time" in now ? now.time : "09:00";
  if (mode === "every") return { mode, count: 10, unit: "minutes" };
  if (mode === "daily") return { mode, time };
  if (mode === "weekly") return { mode, day: "MON", time };
  return { mode, expression: expressionOf(now) };
}

function WhenInput({ value, onChange }: { value: When; onChange: (w: When) => void }) {
  return (
    <fieldset>
      <Legend info={<>一回だけ動かすときは、「式で書く」で <code>at(2027-01-31T09:00:00)</code> のように書きます。cron は「分 時 日 月 曜日 年」の順です（AWS と同じ）。</>}>いつ</Legend>
      <div className="mb-3 flex flex-wrap gap-2">
        {modes.map((m) => (
          <label key={m.id} className={`inline-flex cursor-pointer items-center rounded border px-3 py-1.5 pointer-coarse:min-h-[44px] ${value.mode === m.id ? "border-accent bg-accent-soft" : "border-line-strong hover:bg-surface-2"}`}>
            <input type="radio" name="when" className="sr-only" checked={value.mode === m.id} onChange={() => onChange(switchMode(m.id, value))} />
            {m.label}
          </label>
        ))}
      </div>
      <div className="flex flex-wrap items-center gap-2">
        {value.mode === "every" && (
          <>
            <input className={`${input} max-w-24`} type="number" min={1} aria-label="間隔" value={value.count} onChange={(e) => onChange({ ...value, count: Number(e.target.value) })} />
            <select className={`${input} max-w-28`} aria-label="間隔の単位" value={value.unit} onChange={(e) => onChange({ ...value, unit: e.target.value as "minutes" })}>
              {everyUnits.map((u) => (
                <option key={u.id} value={u.id}>
                  {u.label}ごと
                </option>
              ))}
            </select>
          </>
        )}
        {value.mode === "weekly" && (
          <select className={`${input} max-w-28`} aria-label="曜日" value={value.day} onChange={(e) => onChange({ ...value, day: e.target.value })}>
            {weekdays.map((d) => (
              <option key={d.id} value={d.id}>
                {d.label}曜日
              </option>
            ))}
          </select>
        )}
        {(value.mode === "daily" || value.mode === "weekly") && <input className={`${input} max-w-32`} type="time" aria-label="時刻" value={value.time} onChange={(e) => onChange({ ...value, time: e.target.value })} />}
        {value.mode === "custom" && <input className={`${input} max-w-md font-mono text-[13px]`} aria-label="式" value={value.expression} placeholder="cron(0 9 ? * MON-FRI *)" onChange={(e) => onChange({ ...value, expression: e.target.value })} spellCheck={false} />}
      </div>
    </fieldset>
  );
}

function Editor({ resource, onClose, onDeleted = onClose }: { resource: Resource<ScheduleSpec> | null; onClose: () => void; onDeleted?: () => void }) {
  const [name, setName] = useState(resource?.name ?? "");
  const [spec, setSpec] = useState<ScheduleSpec>(resource?.spec ?? emptySchedule);
  const [when, setWhen] = useState<When>(() => whenOf(resource?.spec?.expression ?? emptySchedule.expression));
  const [target, setTarget] = useState<"function" | "queue">(resource?.spec?.queue ? "queue" : "function");
  const [showErrors, setShowErrors] = useState(false);
  const { apply, remove } = useResourceMutations("schedules");
  const functions = useFunctions(true).data?.functions.map((f) => f.spec?.name ?? "") ?? [];
  const queues = useQueues(true).data?.queues.map((q) => q.spec?.name ?? "") ?? [];
  const set = (patch: Partial<ScheduleSpec>) => setSpec((s) => ({ ...s, ...patch }));
  const final: ScheduleSpec = { ...spec, expression: expressionOf(when), ...(target === "queue" ? { function: "", path: "" } : { queue: "" }) };
  const chosen = target === "queue" ? final.queue : final.function;
  const specJson = JSON.stringify(final);
  const upcoming = useUpcoming(name.trim(), JSON.stringify({ ...final, ...(chosen === "" ? { function: "preview", path: "/", queue: "" } : {}) }));
  return (
    <ResourceEditor
      title={resource ? resource.name : "スケジュールを作る"}
      source={resource?.source ?? null}
      yamlLabel="Kubernetes の YAML（Schedule）"
      yamlHint="taramanji cloud の Schedule（CRD）です。"
      formValid={() => {
        setShowErrors(true);
        return name.trim() !== "" && chosen !== "";
      }}
      preview={async () => (await consoleApi.previewResource({ kind: "schedules", name: name.trim(), specJson })).yaml}
      onSave={(yaml) => apply.mutate({ name: name.trim(), specJson: yaml === null ? specJson : "", yaml: yaml ?? "", revision: resource?.source?.revision ?? "" }, { onSuccess: onClose })}
      onDelete={async () => resource && (await confirmAction(`スケジュール ${resource.name} を消します。`)) && remove.mutate({ name: resource.name, revision: resource.source?.revision ?? "" }, { onSuccess: onDeleted })}
      onClose={onClose}
      saving={apply.isPending || remove.isPending}
      error={apply.error ?? remove.error}
    >
      <Field label="名前" error={showErrors && name.trim() === "" ? "名前を入れてください" : undefined} hint="英小文字・数字・ハイフンで 40 文字まで。あとから変えられません">
        <input className={`${input} max-w-sm`} value={name} disabled={resource !== null} onChange={(e) => setName(e.target.value)} placeholder="daily-report" autoComplete="off" spellCheck={false} />
      </Field>
      <WhenInput value={when} onChange={setWhen} />
      <div className="max-w-sm">
        <Field label="時間帯">
          <input className={input} value={spec.timeZone} onChange={(e) => set({ timeZone: e.target.value })} placeholder="Asia/Tokyo" autoComplete="off" spellCheck={false} />
        </Field>
      </div>
      <p role="status" className="rounded border border-line bg-surface-2 px-3 py-2">
        {upcoming.isError ? <span className="text-bad">{describeMutationError(upcoming.error)}</span> : upcoming.data?.length ? <>次は {upcoming.data.slice(0, 3).map((ms) => formatDateTime(ms)).join("、")}</> : upcoming.isPending ? "計算しています…" : "この先、動く時刻がありません"}
      </p>
      <fieldset>
        <Legend>呼ぶもの</Legend>
        <div className="grid gap-3 sm:grid-cols-3">
          <select className={input} aria-label="呼ぶものの種類" value={target} onChange={(e) => setTarget(e.target.value as "function")}>
            <option value="function">関数</option>
            <option value="queue">キュー</option>
          </select>
          <select className={input} aria-label={target === "queue" ? "キュー" : "関数"} value={chosen} onChange={(e) => set(target === "queue" ? { queue: e.target.value } : { function: e.target.value })}>
            <option value="">選んでください</option>
            {[...new Set([...(target === "queue" ? queues : functions), chosen])].filter(Boolean).map((n) => (
              <option key={n}>{n}</option>
            ))}
          </select>
          {target === "function" && <input className={`${input} font-mono text-[13px]`} aria-label="パス" value={spec.path} onChange={(e) => set({ path: e.target.value })} placeholder="/" spellCheck={false} />}
        </div>
        {showErrors && chosen === "" && <p className="mt-1 text-xs text-bad">呼ぶものを選んでください</p>}
      </fieldset>
      <Field label="渡す中身（なくてもよい）" hint={target === "queue" ? "キューに入れるメッセージです" : "POST の本文です。{ で始まれば JSON として送ります"}>
        <textarea className={`${input} h-24 font-mono text-[13px]`} value={spec.input} spellCheck={false} onChange={(e) => set({ input: e.target.value })} placeholder='{"kind":"daily"}' />
      </Field>
      <div className="max-w-40">
        <Field label="やり直す回数（0〜10）">
          <input className={input} type="number" min={0} max={10} value={spec.maxRetries} onChange={(e) => set({ maxRetries: Number(e.target.value) })} />
        </Field>
      </div>
      <label className="inline-flex cursor-pointer items-center gap-2 pointer-coarse:min-h-[44px]">
        <input type="checkbox" checked={spec.paused} onChange={(e) => set({ paused: e.target.checked })} />
        止めておく
      </label>
    </ResourceEditor>
  );
}
