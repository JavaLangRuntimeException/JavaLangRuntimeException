import { useState } from "react";
import { consoleApi, useBuckets, useFunctions, useHostingOptions, useQueueMessages, useQueueMutations, useQueues } from "@/api/console";
import { confirmAction } from "@/components/Confirm";
import { describeMutationError } from "@/api/errors";
import type { Queue } from "@/api/gen/taramanji/cloud/v1/console_pb";
import { DeployBadge, DeployHistory } from "@/components/Deploy";
import { btn, btnDanger, btnPrimary, Field, input, Legend, Status } from "@/components/Form";
import { EmptyState, Mono, PageHeader, Panel, Skeleton } from "@/components/Page";
import { QueryError } from "@/components/QueryError";
import { ResourceEditor } from "@/components/ResourceEditor";
import { num } from "@/lib/capacity";
import { ago } from "@/lib/deploy";
import { envPrefix, toggle } from "@/lib/hosting";
import { emptyQueueForm, loopBuckets, MAX_SOURCES, queueFormErrors, queueFormOf, queueSpecOf, type QueueForm } from "@/lib/queue";
import { StoreDisabled } from "@/pages/FunctionsPage";

export function QueuesPage() {
  const options = useHostingOptions();
  const enabled = options.data?.queuesEnabled === true;
  const queues = useQueues(enabled);
  // undefined = 一覧、null = 新しく作る、文字列 = その名前のキュー
  const [open, setOpen] = useState<string | null | undefined>(undefined);
  const current = queues.data?.queues.find((q) => q.spec?.name === open);
  const close = () => setOpen(undefined);

  return (
    <>
      <PageHeader
        title="Queues"
        description="メッセージをためて、関数を順番に呼びます。ファイルを置いたとき、関数が終わったときなどに、次の処理を始められます。"
        actions={
          enabled &&
          open === undefined && (
            <button type="button" className={btnPrimary} onClick={() => setOpen(null)}>
              キューを作る
            </button>
          )
        }
      />
      {options.isPending ? (
        <Skeleton className="h-40" />
      ) : options.isError ? (
        <QueryError error={options.error} onRetry={() => void options.refetch()} />
      ) : !options.data.storeEnabled ? (
        <StoreDisabled repository={options.data.repository} />
      ) : !enabled ? (
        <p role="status" className="rounded-md border border-line bg-surface px-4 py-3 text-warn">
          この環境ではキューを使えません（cloud-queue が動いていません）。
        </p>
      ) : open === null ? (
        <Editor queue={null} onClose={close} />
      ) : current ? (
        <Detail key={open} queue={current} onClose={close} />
      ) : (
        <Panel title="キュー">
          {queues.isPending ? (
            <div className="p-4">
              <Skeleton className="h-24" />
            </div>
          ) : queues.isError ? (
            <div className="p-4">
              <QueryError error={queues.error} onRetry={() => void queues.refetch()} />
            </div>
          ) : queues.data.queues.length === 0 ? (
            <EmptyState title="まだキューがありません">バケットにファイルを置いたら関数を呼ぶ、関数の結果を次の関数に渡す、といった流れを作れます。失敗したメッセージは自動でやり直し、だめなら取っておきます。</EmptyState>
          ) : (
            <QueueTable queues={queues.data.queues} onOpen={setOpen} />
          )}
        </Panel>
      )}
    </>
  );
}

function QueueTable({ queues, onOpen }: { queues: Queue[]; onOpen: (name: string) => void }) {
  return (
    <div className="overflow-x-auto">
      <table className="w-full min-w-[720px] text-left">
        <thead className="border-b border-line bg-surface-2 text-[13px] text-ink-2">
          <tr>
            <th className="px-4 py-2 font-semibold">名前</th>
            <th className="px-4 py-2 font-semibold">流れ</th>
            <th className="px-4 py-2 text-right font-semibold">待ち</th>
            <th className="px-4 py-2 text-right font-semibold">処理中</th>
            <th className="px-4 py-2 text-right font-semibold">失敗</th>
            <th className="px-4 py-2 font-semibold">デプロイ</th>
          </tr>
        </thead>
        <tbody className="divide-y divide-line [&>tr:hover]:bg-surface-2">
          {queues.map((q) => {
            const count = (n: bigint) => (q.statsReady ? String(n) : "—");
            return (
              <tr key={q.spec?.name} className="align-top">
                <td className="px-4 py-2.5">
                  <button type="button" className="font-medium text-accent hover:underline" onClick={() => onOpen(q.spec?.name ?? "")}>
                    {q.spec?.name}
                  </button>
                </td>
                <td className="px-4 py-2.5">{q.source?.problem ? <Status level="bad" label="YAML に問題" /> : <Flow queue={q} />}</td>
                <td className="px-4 py-2.5 text-right tabular-nums">{count(q.visible)}</td>
                <td className="px-4 py-2.5 text-right tabular-nums">{count(q.inFlight)}</td>
                <td className={`px-4 py-2.5 text-right tabular-nums ${q.statsReady && q.dead > 0n ? "font-semibold text-bad" : ""}`}>{count(q.dead)}</td>
                <td className="px-4 py-2.5">
                  <DeployBadge kind="queues" name={q.spec?.name ?? ""} revision={q.source?.revision} />
                </td>
              </tr>
            );
          })}
        </tbody>
      </table>
    </div>
  );
}

/** 何から入り、どこへ出るか */
function Flow({ queue: q }: { queue: Queue }) {
  const from = [...new Set((q.spec?.sources ?? []).map((s) => `バケット ${s.bucket}`)), ...q.functions.map((f) => `関数 ${f}`), ...q.webApps.map((w) => `Web アプリ ${w}`)];
  return (
    <span className="text-ink-2">
      {from.join("・") || "（入れるものがまだない）"} → {q.spec?.trigger ? `関数 ${q.spec.trigger.function}` : "つないだものが自分で取り出す"}
    </span>
  );
}

function Detail({ queue, onClose }: { queue: Queue; onClose: () => void }) {
  const [editing, setEditing] = useState(queue.source?.problem !== "");
  const spec = queue.spec;
  const name = spec?.name ?? "";
  if (editing) {
    return (
      <div className="space-y-4">
        <Editor queue={queue} onClose={() => (queue.source?.problem ? onClose() : setEditing(false))} onDeleted={onClose} />
        <DeployHistory kind="queues" name={name} revision={queue.source?.revision} />
      </div>
    );
  }
  const prefix = envPrefix("queue", name);
  return (
    <div className="space-y-4">
      <Panel
        title={name}
        aside={
          <button type="button" className="text-accent hover:underline" onClick={onClose}>
            一覧に戻る
          </button>
        }
      >
        <div className="space-y-4 px-4 py-4">
          <dl className="grid gap-x-8 gap-y-3 sm:grid-cols-[auto_1fr]">
            <dt className="text-muted">流れ</dt>
            <dd>
              <Flow queue={queue} />
            </dd>
            <dt className="text-muted">やり直し</dt>
            <dd>
              {spec?.visibilitySeconds} 秒で終わらなければやり直し、{spec?.maxReceives} 回失敗したら「失敗したメッセージ」に移します。{spec?.retentionDays} 日たったものは消えます。
            </dd>
            <dt className="text-muted">今</dt>
            <dd>
              {queue.statsReady ? (
                <>
                  待ち {String(queue.visible)}・処理中 {String(queue.inFlight)}・失敗 {String(queue.dead)}
                  {num(queue.oldestMs) > 0 && <span className="text-muted">（一番古い待ちは {ago(queue.oldestMs)}）</span>}
                </>
              ) : (
                "数を読めませんでした"
              )}
            </dd>
          </dl>
          <button type="button" className={btn} onClick={() => setEditing(true)}>
            設定を変える
          </button>
        </div>
      </Panel>
      <Messages name={name} dead />
      <Messages name={name} dead={false} />
      <Panel title="関数・Web アプリから使う">
        <div className="space-y-2 px-4 py-3 text-ink-2">
          <p>
            関数か SSR の Web アプリの「つなぐ」でこのキューを選ぶと、<Mono>{prefix}URL</Mono> と <Mono>{prefix}TOKEN</Mono> が環境変数に入ります。
          </p>
          <pre className="overflow-x-auto rounded bg-surface-2 px-3 py-2 font-mono text-[12px] leading-5 text-ink">{`# 入れる（256 KiB まで。?delay=60 で 60 秒後に届く）
curl -X POST "$${prefix}URL" -H "Authorization: Bearer $${prefix}TOKEN" -d '{"id":1}'
# 自分で取り出す → 終わったら receipt で消す
curl -X POST "$${prefix}URL/receive?max=10&wait=20" -H "Authorization: Bearer $${prefix}TOKEN"
curl -X DELETE "$${prefix}URL/messages/<receipt>" -H "Authorization: Bearer $${prefix}TOKEN"`}</pre>
          <p>同じメッセージが 2 回届くことがあります。2 回処理しても困らないようにしてください（関数には X-Cloud-Message-Id が届きます）。</p>
        </div>
      </Panel>
      <DeployHistory kind="queues" name={name} revision={queue.source?.revision} />
    </div>
  );
}

function Messages({ name, dead }: { name: string; dead: boolean }) {
  const messages = useQueueMessages(name, dead);
  const { send, redrive, purge } = useQueueMutations();
  const [body, setBody] = useState("");
  const list = messages.data?.messages ?? [];
  const error = send.error ?? redrive.error ?? purge.error;
  const busy = send.isPending || redrive.isPending || purge.isPending;
  return (
    <Panel title={dead ? "失敗したメッセージ" : "待っているメッセージ"} aside="新しい順に 50 件">
      <div className="flex flex-wrap items-center gap-2 border-b border-line px-4 py-3">
        {dead ? (
          <button type="button" className={btn} disabled={busy || list.length === 0} onClick={() => redrive.mutate({ name })}>
            全部やり直す
          </button>
        ) : (
          <form
            className="flex min-w-0 flex-1 gap-2"
            onSubmit={(e) => {
              e.preventDefault();
              send.mutate({ name, body }, { onSuccess: () => setBody("") });
            }}
          >
            <input className={`${input} font-mono text-[13px]`} aria-label="試しに入れるメッセージ" placeholder='{"id":1}' value={body} onChange={(e) => setBody(e.target.value)} spellCheck={false} />
            <button type="submit" className={`${btn} shrink-0`} disabled={busy || body === ""}>
              試しに入れる
            </button>
          </form>
        )}
        <button
          type="button"
          className={btnDanger}
          disabled={busy || (dead && list.length === 0)}
          onClick={async () => (await confirmAction(dead ? `${name} の失敗したメッセージを全部消します。元に戻せません。` : `${name} のメッセージを、失敗したものも含めて全部消します。元に戻せません。`, { action: "全部消す" })) && purge.mutate({ name, dead })}
        >
          全部消す
        </button>
      </div>
      {error && (
        <p role="alert" className="border-b border-line px-4 py-2 text-bad">
          {describeMutationError(error)}
        </p>
      )}
      {messages.isPending ? (
        <div className="p-4">
          <Skeleton className="h-16" />
        </div>
      ) : messages.isError ? (
        <div className="p-4">
          <QueryError error={messages.error} onRetry={() => void messages.refetch()} />
        </div>
      ) : list.length === 0 ? (
        <p className="px-4 py-3 text-muted">ありません</p>
      ) : (
        <ul className="divide-y divide-line">
          {list.map((m) => (
            <li key={m.id} className="px-4 py-2.5">
              <p className="flex flex-wrap gap-x-3 text-xs text-muted">
                <span>{ago(m.sentMs)}</span>
                <span>{m.receives} 回目</span>
                {m.source && <span>{m.source === "storage" ? "バケットの変更" : m.source}</span>}
              </p>
              <pre className="mt-1 max-h-32 overflow-auto font-mono text-[12px] leading-5 break-all whitespace-pre-wrap text-ink">{m.binary ? "（文字ではないデータ）" : m.body}</pre>
              {m.lastError && <p className="mt-1 text-xs break-all text-bad">{m.lastError}</p>}
            </li>
          ))}
        </ul>
      )}
    </Panel>
  );
}

function Editor({ queue, onClose, onDeleted = onClose }: { queue: Queue | null; onClose: () => void; onDeleted?: () => void }) {
  const isNew = queue === null;
  const [form, setForm] = useState<QueueForm>(() => (queue?.spec && !queue.source?.problem ? queueFormOf(queue.spec) : { ...emptyQueueForm(), name: queue?.spec?.name ?? "" }));
  const [showErrors, setShowErrors] = useState(false);
  const { apply, remove } = useQueueMutations();
  const functions = useFunctions(true).data?.functions ?? [];
  const buckets = useBuckets(true).data?.buckets.map((b) => b.name) ?? [];
  const errors = queueFormErrors(form);
  const err = (k: keyof QueueForm) => (showErrors ? errors[k] : undefined);
  const set = (patch: Partial<QueueForm>) => setForm((f) => ({ ...f, ...patch }));
  const names = functions.map((f) => f.spec?.name ?? "").filter((n) => n !== "");
  const loops = loopBuckets(form, functions.find((f) => f.spec?.name === form.function)?.spec?.buckets ?? []);

  return (
    <ResourceEditor
      title={isNew ? "キューを作る" : (queue.spec?.name ?? "")}
      source={queue?.source ?? null}
      yamlLabel="Kubernetes の YAML（Queue）"
      yamlHint="taramanji cloud の Queue（CRD）です。決められた項目のほかは書けません。"
      formValid={() => {
        setShowErrors(true);
        return Object.keys(errors).length === 0;
      }}
      preview={async () => (await consoleApi.previewQueue({ spec: queueSpecOf(form) })).yaml}
      onSave={(yaml) => apply.mutate({ spec: yaml === null ? queueSpecOf(form) : { name: form.name.trim() }, yaml: yaml ?? "", revision: queue?.source?.revision ?? "" }, { onSuccess: onClose })}
      onDelete={async () => queue?.spec && (await confirmAction(`キュー ${queue.spec.name} を消します。`)) && remove.mutate({ name: queue.spec.name, revision: queue.source?.revision ?? "" }, { onSuccess: onDeleted })}
      onClose={onClose}
      saving={apply.isPending || remove.isPending}
      error={apply.error ?? remove.error}
    >
      <Field label="名前" error={err("name")} hint="英小文字・数字・ハイフンで 40 文字まで。あとから変えられません">
        <input className={`${input} max-w-sm`} value={form.name} disabled={!isNew} onChange={(e) => set({ name: e.target.value })} placeholder="thumbnails" autoComplete="off" spellCheck={false} />
      </Field>

      <SourceEditor form={form} buckets={buckets} error={err("sources")} onChange={set} />

      <fieldset>
        <Legend info={<>メッセージが来ると、その本文を関数に <code>POST</code> します。関数が 2xx を返せば終わり、それ以外と時間切れはやり直します。この呼び出しはクラスターの中だけを通るので、API Gateway で外に出す必要はありません。</>}>出ていく先</Legend>
        <div className="grid gap-4 sm:grid-cols-3">
          <Field label="呼ぶ関数">
            <select className={input} value={form.function} onChange={(e) => set({ function: e.target.value })}>
              <option value="">呼ばない（自分で取り出す）</option>
              {names.map((n) => (
                <option key={n} value={n}>
                  {n}
                </option>
              ))}
              {form.function !== "" && !names.includes(form.function) && <option value={form.function}>{form.function}（見つかりません）</option>}
            </select>
          </Field>
          {form.function !== "" && (
            <>
              <Field label="パス" error={err("path")} hint="関数に届く POST のパス">
                <input className={`${input} font-mono text-[13px]`} value={form.path} onChange={(e) => set({ path: e.target.value })} placeholder="/" spellCheck={false} />
              </Field>
              <Field label="同時に呼ぶ数" error={err("concurrency")} hint="1〜10。関数は 1 台なので、増やしすぎに注意">
                <input className={input} inputMode="numeric" value={form.concurrency} onChange={(e) => set({ concurrency: e.target.value })} />
              </Field>
            </>
          )}
        </div>
        {loops.length > 0 && (
          <p role="status" className="mt-2 rounded border border-line bg-surface-2 px-3 py-2 text-warn">
            関数 {form.function} は、バケット {loops.join("・")} にもつながっています。関数が同じバケットにファイルを置くと、そのファイルでまた呼ばれて止まらなくなることがあります。置く先のバケットを分けるか、名前の条件で外してください。
          </p>
        )}
      </fieldset>

      <fieldset>
        <Legend>やり直し</Legend>
        <div className="grid gap-4 sm:grid-cols-3">
          <Field label="処理を待つ秒数" error={err("visibilitySeconds")} hint="これを過ぎたら、失敗としてやり直す" info={<>関数を呼ぶキューは 120 秒まで、自分で取り出すキューは 3600 秒までです。関数が 0 台から起きる時間も含みます。</>}>
            <input className={input} inputMode="numeric" value={form.visibilitySeconds} onChange={(e) => set({ visibilitySeconds: e.target.value })} />
          </Field>
          <Field label="あきらめる回数" error={err("maxReceives")} hint="これだけ失敗したら、取っておく">
            <input className={input} inputMode="numeric" value={form.maxReceives} onChange={(e) => set({ maxReceives: e.target.value })} />
          </Field>
          <Field label="残す日数" error={err("retentionDays")} hint="1〜14 日。過ぎたものは消える">
            <input className={input} inputMode="numeric" value={form.retentionDays} onChange={(e) => set({ retentionDays: e.target.value })} />
          </Field>
        </div>
      </fieldset>
    </ResourceEditor>
  );
}

const eventLabels = [
  ["created", "置いた"],
  ["deleted", "消した"],
] as const;

function SourceEditor({ form, buckets, error, onChange }: { form: QueueForm; buckets: string[]; error?: string; onChange: (p: Partial<QueueForm>) => void }) {
  const update = (i: number, patch: Partial<QueueForm["sources"][number]>) => onChange({ sources: form.sources.map((s, j) => (j === i ? { ...s, ...patch } : s)) });
  return (
    <fieldset>
      <Legend info={<>バケットのファイルを置いた・消したときに、<code>{'{"event":"created","bucket":"…","key":"…","size":…}'}</code> というメッセージが入ります。名前の始まりと終わりで絞れます。関数や Web アプリから入れるときは、そちらの「つなぐ」でこのキューを選んでください。</>}>バケットの変更を入れる</Legend>
      <ul className="space-y-2">
        {form.sources.map((s, i) => (
          <li key={i} className="flex flex-wrap items-center gap-2 rounded border border-line px-3 py-2">
            <select className={`${input} max-w-[14rem]`} aria-label="バケット" value={s.bucket} onChange={(e) => update(i, { bucket: e.target.value })}>
              <option value="">バケットを選ぶ</option>
              {[...buckets, ...(s.bucket && !buckets.includes(s.bucket) ? [s.bucket] : [])].map((b) => (
                <option key={b} value={b}>
                  {b}
                </option>
              ))}
            </select>
            <input className={`${input} max-w-[10rem] font-mono text-[13px]`} aria-label="名前の始まり" placeholder="始まり: uploads/" value={s.prefix} onChange={(e) => update(i, { prefix: e.target.value })} spellCheck={false} />
            <input className={`${input} max-w-[10rem] font-mono text-[13px]`} aria-label="名前の終わり" placeholder="終わり: .png" value={s.suffix} onChange={(e) => update(i, { suffix: e.target.value })} spellCheck={false} />
            {eventLabels.map(([id, label]) => (
              <label key={id} className="inline-flex cursor-pointer items-center gap-1.5">
                <input type="checkbox" checked={s.events.includes(id)} onChange={() => update(i, { events: toggle(s.events, id) })} />
                {label}
              </label>
            ))}
            <button type="button" className={`${btn} ml-auto`} aria-label={`${s.bucket || "この行"} を外す`} onClick={() => onChange({ sources: form.sources.filter((_, j) => j !== i) })}>
              外す
            </button>
          </li>
        ))}
      </ul>
      <button type="button" className={`${btn} mt-2`} disabled={form.sources.length >= MAX_SOURCES} onClick={() => onChange({ sources: [...form.sources, { bucket: "", prefix: "", suffix: "", events: ["created"] }] })}>
        バケットを足す
      </button>
      {error && <p className="mt-1 text-xs text-bad">{error}</p>}
    </fieldset>
  );
}
