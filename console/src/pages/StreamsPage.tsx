import { useState } from "react";
import { consoleApi, useBuckets, useResourceMutations, useResources, useService, useServiceAction } from "@/api/console";
import { describeMutationError } from "@/api/errors";
import { confirmAction } from "@/components/Confirm";
import { DeployHistory } from "@/components/Deploy";
import { btn, Field, input, Status } from "@/components/Form";
import { Mono, Panel } from "@/components/Page";
import { ResourceEditor } from "@/components/ResourceEditor";
import { Back, ResourcePage, ResourceTable, type Resource } from "@/components/ResourceList";
import { formatBytes, formatDateTime } from "@/lib/format";
import { emptyStream, type StreamSpec } from "@/lib/resources";

type StreamStatus = { pending: number; pendingBytes: number; delivered: number; lastKey: string; lastMs: number; lastError: string };

export function StreamsPage() {
  const [open, setOpen] = useState<string | null | undefined>(undefined);
  const streams = useResources("streams", emptyStream);
  const status = useService<Record<string, StreamStatus>>("streams/status", {}, { interval: 5_000 });
  const current = streams.data?.find((s) => s.name === open);
  const close = () => setOpen(undefined);
  return (
    <ResourcePage title="Data Firehose" description="関数が送った記録やログをためて、まとめて 1 つのファイルとしてバケットに置きます。1 件ずつファイルを作らずに済みます。" create="ストリームを作る" listing={open === undefined} onCreate={() => setOpen(null)}>
      {open === null ? (
        <Editor resource={null} onClose={close} />
      ) : current ? (
        <Detail key={current.name} resource={current} status={status.data?.[current.name]} onClose={close} />
      ) : (
        <ResourceTable
          kind="streams"
          title="配信ストリーム"
          query={streams}
          onOpen={setOpen}
          empty={{ title: "まだストリームがありません", note: "置き先のバケットと、どれだけためたら書き出すかを決めて作ります。" }}
          columns={[
            { label: "置き先", cell: ({ spec }) => <Mono>{`${spec.bucket}/${spec.prefix}`}</Mono> },
            { label: "たまっている", cell: ({ name }) => (status.data?.[name] ? `${status.data[name].pending.toLocaleString()} 件` : "—") },
            { label: "配信", cell: ({ name }) => <Delivery s={status.data?.[name]} /> },
          ]}
        />
      )}
    </ResourcePage>
  );
}

function Delivery({ s }: { s?: StreamStatus }) {
  if (s?.lastError) return <Status level="bad" label="失敗して、やり直しています" />;
  return s?.lastMs ? <Status level="ok" label={formatDateTime(s.lastMs)} /> : <Status level="off" label="まだ" />;
}

function Detail({ resource, status, onClose }: { resource: Resource<StreamSpec>; status?: StreamStatus; onClose: () => void }) {
  const [editing, setEditing] = useState(resource.spec === null || !!resource.source?.problem);
  const flush = useServiceAction();
  const { name, spec } = resource;
  if (editing || !spec) return <Editor resource={resource} onClose={() => (spec ? setEditing(false) : onClose())} onDeleted={onClose} />;
  return (
    <div className="space-y-4">
      <Panel title={name} aside={<Back onClick={onClose} />}>
        <div className="space-y-4 px-4 py-4">
          <dl className="grid gap-x-8 gap-y-3 sm:grid-cols-[auto_1fr]">
            <dt className="text-muted">置き先</dt>
            <dd className="break-all">
              <Mono>{`${spec.bucket}/${spec.prefix}`}</Mono>
            </dd>
            <dt className="text-muted">書き出すとき</dt>
            <dd>
              {spec.bufferSeconds} 秒たつか、{spec.bufferMiB} MiB たまったとき{spec.gzip && "（gzip で縮める）"}
            </dd>
            {spec.logGroup && (
              <>
                <dt className="text-muted">流し込むログ</dt>
                <dd>
                  <Mono>{spec.logGroup}</Mono>
                </dd>
              </>
            )}
            <dt className="text-muted">たまっている</dt>
            <dd>{status ? `${status.pending.toLocaleString()} 件・${formatBytes(status.pendingBytes)}` : "—"}</dd>
            <dt className="text-muted">置いた数</dt>
            <dd>{status ? `${status.delivered.toLocaleString()} 件` : "—"}</dd>
            <dt className="text-muted">最後の配信</dt>
            <dd className="break-all">
              <Delivery s={status} />
              {status?.lastKey && <span className="block font-mono text-xs text-muted">{status.lastKey}</span>}
              {status?.lastError && <span className="block text-bad">{status.lastError}</span>}
            </dd>
          </dl>
          <div className="flex flex-wrap gap-3">
            <button type="button" className={btn} onClick={() => setEditing(true)}>
              設定を変える
            </button>
            <button type="button" className={btn} disabled={flush.isPending || !status?.pending} onClick={() => flush.mutate({ operation: "streams/flush", body: { name } })}>
              今すぐ書き出す
            </button>
          </div>
          {flush.isError && (
            <p role="alert" className="text-bad">
              {describeMutationError(flush.error)}
            </p>
          )}
        </div>
      </Panel>
      <DeployHistory kind="streams" name={name} revision={resource.source?.revision} />
    </div>
  );
}

function Editor({ resource, onClose, onDeleted = onClose }: { resource: Resource<StreamSpec> | null; onClose: () => void; onDeleted?: () => void }) {
  const [name, setName] = useState(resource?.name ?? "");
  const [spec, setSpec] = useState<StreamSpec>(resource?.spec ?? emptyStream);
  const [showErrors, setShowErrors] = useState(false);
  const { apply, remove } = useResourceMutations("streams");
  const buckets = useBuckets(true).data?.buckets.map((b) => b.name) ?? [];
  const groups = useService<{ name: string }[] | null>("logs/groups").data ?? [];
  const set = (patch: Partial<StreamSpec>) => setSpec((s) => ({ ...s, ...patch }));
  const specJson = JSON.stringify(spec);
  return (
    <ResourceEditor
      title={resource ? resource.name : "ストリームを作る"}
      source={resource?.source ?? null}
      yamlLabel="Kubernetes の YAML（DeliveryStream）"
      yamlHint="taramanji cloud の DeliveryStream（CRD）です。"
      formValid={() => {
        setShowErrors(true);
        return name.trim() !== "" && spec.bucket !== "";
      }}
      preview={async () => (await consoleApi.previewResource({ kind: "streams", name: name.trim(), specJson })).yaml}
      onSave={(yaml) => apply.mutate({ name: name.trim(), specJson: yaml === null ? specJson : "", yaml: yaml ?? "", revision: resource?.source?.revision ?? "" }, { onSuccess: onClose })}
      onDelete={async () => resource && (await confirmAction(`ストリーム ${resource.name} を消します。まだ書き出していない記録は失われます。`)) && remove.mutate({ name: resource.name, revision: resource.source?.revision ?? "" }, { onSuccess: onDeleted })}
      onClose={onClose}
      saving={apply.isPending || remove.isPending}
      error={apply.error ?? remove.error}
    >
      <Field label="名前" error={showErrors && name.trim() === "" ? "名前を入れてください" : undefined} hint="英小文字・数字・ハイフンで 40 文字まで。あとから変えられません">
        <input className={`${input} max-w-sm`} value={name} disabled={resource !== null} onChange={(e) => setName(e.target.value)} placeholder="access-log" autoComplete="off" spellCheck={false} />
      </Field>
      <div className="grid gap-4 sm:grid-cols-2">
        <Field label="置き先のバケット" error={showErrors && spec.bucket === "" ? "バケットを選んでください" : undefined}>
          <select className={input} value={spec.bucket} onChange={(e) => set({ bucket: e.target.value })}>
            <option value="">選んでください</option>
            {[...new Set([...buckets, spec.bucket])].filter(Boolean).map((b) => (
              <option key={b}>{b}</option>
            ))}
          </select>
        </Field>
        <Field label="名前の始まり（なくてもよい）" hint="このあとに、日付（2027/01/31/09/）とファイル名が付きます">
          <input className={input} value={spec.prefix} onChange={(e) => set({ prefix: e.target.value })} placeholder="logs/" autoComplete="off" spellCheck={false} />
        </Field>
        <Field label="ためる時間（60〜900 秒）">
          <input className={input} type="number" min={60} max={900} value={spec.bufferSeconds} onChange={(e) => set({ bufferSeconds: Number(e.target.value) })} />
        </Field>
        <Field label="ためる大きさ（1〜16 MiB）" hint="時間か大きさの、早いほうで書き出します">
          <input className={input} type="number" min={1} max={16} value={spec.bufferMiB} onChange={(e) => set({ bufferMiB: Number(e.target.value) })} />
        </Field>
      </div>
      <Field label="流し込むログ（なくてもよい）" hint="選ぶと、そのロググループに入った行が、関数から送らなくても流れてきます">
        <select className={`${input} max-w-sm`} value={spec.logGroup} onChange={(e) => set({ logGroup: e.target.value })}>
          <option value="">なし（関数から送る）</option>
          {[...new Set([...groups.map((g) => g.name), spec.logGroup])].filter(Boolean).map((g) => (
            <option key={g}>{g}</option>
          ))}
        </select>
      </Field>
      <label className="inline-flex cursor-pointer items-center gap-2 pointer-coarse:min-h-[44px]">
        <input type="checkbox" checked={spec.gzip} onChange={(e) => set({ gzip: e.target.checked })} />
        gzip で縮めて置く
      </label>
    </ResourceEditor>
  );
}
