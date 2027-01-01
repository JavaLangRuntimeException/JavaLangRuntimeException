import { useState } from "react";
import { useApis, useBuckets, useDistributions, useDomainMutations, useDomains, useHostingOptions, useWebApps } from "@/api/console";
import { confirmAction } from "@/components/Confirm";
import { describeMutationError } from "@/api/errors";
import type { Domain, GetHostingOptionsResponse } from "@/api/gen/taramanji/cloud/v1/console_pb";
import { DeployBadge, DeployHistory } from "@/components/Deploy";
import { btn, btnDanger, btnPrimary, Field, input, Legend, Status } from "@/components/Form";
import { EmptyState, Mono, PageHeader, Panel, Skeleton } from "@/components/Page";
import { QueryError } from "@/components/QueryError";
import { VisibilityBadge, VisibilityField } from "@/components/Visibility";
import { domainFormErrors, findTarget, targetLabels, targetsOf, targetTypeOf, type DomainForm, type Target, type TargetType } from "@/lib/domain";
import { StoreDisabled } from "@/pages/FunctionsPage";

export function DomainsPage() {
  const options = useHostingOptions();
  const zone = options.data?.domainZone ?? "";
  const enabled = options.data?.storeEnabled === true && zone !== "";
  const domains = useDomains(enabled);
  // undefined = 一覧、null = 新しく作る
  const [editing, setEditing] = useState<Domain | null | undefined>(undefined);

  return (
    <>
      <PageHeader
        title="Domains"
        description={`${zone || "taramanji.com"} のサブドメインを、CDN・API・Web アプリ・公開バケットに向けます。DNS は自動で登録されます。`}
        actions={
          enabled &&
          editing === undefined && (
            <button type="button" className={btnPrimary} onClick={() => setEditing(null)}>
              サブドメインを作る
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
          この環境ではサブドメインを使えません（DNS のトークンがありません）。
        </p>
      ) : editing !== undefined ? (
        <div className="space-y-4">
          <Editor key={editing?.spec?.name ?? ""} domain={editing} opt={options.data} onClose={() => setEditing(undefined)} />
          {editing?.spec && <DeployHistory kind="domains" name={editing.spec.name} revision={editing.source?.revision} />}
        </div>
      ) : (
        <Panel title="サブドメイン">
          {domains.isPending ? (
            <div className="p-4">
              <Skeleton className="h-24" />
            </div>
          ) : domains.isError ? (
            <div className="p-4">
              <QueryError error={domains.error} onRetry={() => void domains.refetch()} />
            </div>
          ) : domains.data.domains.length === 0 ? (
            <EmptyState title="まだサブドメインがありません">CDN や Web アプリに、shop.{zone} のような覚えやすい名前を付けられます。向ける先は、あとから変えられます。</EmptyState>
          ) : (
            <DomainTable domains={domains.data.domains} onOpen={setEditing} />
          )}
        </Panel>
      )}
    </>
  );
}

function DomainTable({ domains, onOpen }: { domains: Domain[]; onOpen: (d: Domain) => void }) {
  return (
    <div className="overflow-x-auto">
      <table className="w-full min-w-[640px] text-left">
        <thead className="border-b border-line bg-surface-2 text-[13px] text-ink-2">
          <tr>
            <th className="px-4 py-2 font-semibold">名前</th>
            <th className="px-4 py-2 font-semibold">向ける先</th>
            <th className="px-4 py-2 font-semibold">見られる人</th>
            <th className="px-4 py-2 font-semibold">デプロイ</th>
            <th className="px-4 py-2 font-semibold">開く</th>
          </tr>
        </thead>
        <tbody className="divide-y divide-line [&>tr:hover]:bg-surface-2">
          {domains.map((d) => (
            <tr key={d.host}>
              <td className="px-4 py-2.5">
                <button type="button" className="font-medium text-accent hover:underline" onClick={() => onOpen(d)}>
                  {d.host}
                </button>
              </td>
              <td className="px-4 py-2.5 text-ink-2">
                {d.source?.problem ? (
                  <Status level="bad" label="YAML に問題" />
                ) : (
                  <>
                    {targetLabels[targetTypeOf(d.spec?.targetType ?? "")].label} <Mono>{[d.spec?.target, d.spec?.branch].filter(Boolean).join(" / ")}</Mono>
                  </>
                )}
              </td>
              <td className="px-4 py-2.5">{d.source?.problem ? "—" : <VisibilityBadge isPublic={d.spec?.public === true} />}</td>
              <td className="px-4 py-2.5">
                <DeployBadge kind="domains" name={d.spec?.name ?? ""} revision={d.source?.revision} />
              </td>
              <td className="px-4 py-2.5">
                <a href={`https://${d.host}`} target="_blank" rel="noreferrer" aria-label={`${d.host} を開く`} className="text-accent hover:underline">
                  開く
                </a>
              </td>
            </tr>
          ))}
        </tbody>
      </table>
    </div>
  );
}

function Editor({ domain, opt, onClose }: { domain: Domain | null; opt: GetHostingOptionsResponse; onClose: () => void }) {
  const isNew = domain === null;
  const cdn = useDistributions(true);
  const apis = useApis(true);
  const webApps = useWebApps(opt.webAppsEnabled);
  const buckets = useBuckets(true);
  const targets = targetsOf({ cdn: cdn.data?.distributions ?? [], apis: apis.data?.apis ?? [], webApps: webApps.data?.webApps ?? [], buckets: buckets.data?.buckets ?? [] });
  const loading = cdn.isPending || apis.isPending || buckets.isPending || (opt.webAppsEnabled && webApps.isPending);
  const [form, setForm] = useState<DomainForm>(() => ({
    name: domain?.spec?.name ?? "",
    targetType: targetTypeOf(domain?.spec?.targetType ?? ""),
    target: domain?.spec?.target ?? "",
    branch: domain?.spec?.branch ?? "",
    public: domain?.spec?.public ?? !opt.domainLoginEnabled,
  }));
  const [showErrors, setShowErrors] = useState(false);
  const { apply, remove } = useDomainMutations();
  const errors = domainFormErrors(form, targets, opt.domainLoginEnabled);
  const set = (patch: Partial<DomainForm>) => setForm((f) => ({ ...f, ...patch }));
  const host = `${form.name.trim() || "<名前>"}.${opt.domainZone}`;
  const saving = apply.isPending || remove.isPending;
  const done = apply.data ?? remove.data;
  const warning = [done?.dnsProblem && `保存しましたが、DNS かログインの設定を変えられませんでした: ${done.dnsProblem}`, done?.cacheProblem].filter(Boolean).join(" ");
  const error = apply.error ?? remove.error;

  return (
    <Panel
      title={isNew ? "サブドメインを作る" : domain.host}
      aside={
        <button type="button" className="text-accent hover:underline" onClick={onClose}>
          一覧に戻る
        </button>
      }
    >
      <form
        className="space-y-6 px-4 py-4"
        onSubmit={(e) => {
          e.preventDefault();
          setShowErrors(true);
          if (Object.keys(errors).length > 0) return;
          apply.mutate({ spec: { ...form, name: form.name.trim() }, revision: domain?.source?.revision ?? "" }, { onSuccess: (res) => !(res.dnsProblem || res.cacheProblem) && onClose() });
        }}
      >
        {domain?.source?.problem && (
          <p role="alert" className="rounded border border-line bg-surface-2 px-3 py-2 text-bad">
            この YAML は読めません: {domain.source.problem}（ここで保存すると、作り直します）
          </p>
        )}
        <Field
          label="名前"
          error={showErrors ? errors.name : undefined}
          hint={<Mono>https://{host}</Mono>}
          info={<>taramanji.com がもう使っている名前（www・gws・stg など）と、ほかの DNS レコードがある名前は使えません。1 階層だけです（<code>a.b.{opt.domainZone}</code> は作れません）。あとから変えられません。</>}
        >
          <input className={`${input} max-w-sm`} value={form.name} disabled={!isNew} onChange={(e) => set({ name: e.target.value })} placeholder="shop" autoComplete="off" spellCheck={false} />
        </Field>

        <TargetPicker form={form} targets={targets} loading={loading} error={showErrors ? errors.target : undefined} onChange={set} />

        <div>
          <VisibilityField value={form.public} onChange={(v) => set({ public: v })} name="domain-visibility" publicHost={host} info="「自分だけ」は Cloudflare Access のログインが要ります。「公開」は、公開しているものに向けるときだけ選べます。切り替えても URL は変わりません。" />
          {showErrors && errors.public && <p className="mt-1 text-xs text-bad">{errors.public}</p>}
        </div>

        {error && (
          <p role="alert" className="text-bad">
            {describeMutationError(error)}
          </p>
        )}
        {warning && (
          <p role="alert" className="text-warn">
            {warning}
          </p>
        )}
        <div className="flex flex-wrap items-center gap-3 border-t border-line pt-4">
          <button type="submit" className={btnPrimary} disabled={saving || loading}>
            {saving ? "保存中…" : isNew ? "作る" : "保存する"}
          </button>
          <button type="button" className={btn} disabled={saving} onClick={onClose}>
            {warning ? "閉じる" : "やめる"}
          </button>
          {!isNew && (
            <>
              <a href={domain.source?.url} target="_blank" rel="noreferrer" className="text-accent hover:underline">
                GitHub で YAML を見る
              </a>
              <button
                type="button"
                className={`${btnDanger} ml-auto`}
                disabled={saving}
                onClick={async () =>
                  (await confirmAction(`${domain.host} を消します。この URL は使えなくなります（向けている先は残ります）。`)) &&
                  remove.mutate({ name: domain.spec?.name ?? "", revision: domain.source?.revision ?? "" }, { onSuccess: (res) => !(res.dnsProblem || res.cacheProblem) && onClose() })
                }
              >
                消す
              </button>
            </>
          )}
        </div>
      </form>
    </Panel>
  );
}

const keyOf = (t: { name: string; branch: string }) => JSON.stringify([t.name, t.branch]);

function TargetPicker({ form, targets, loading, error, onChange }: { form: DomainForm; targets: Target[]; loading: boolean; error?: string; onChange: (p: Partial<DomainForm>) => void }) {
  const list = targets.filter((t) => t.type === form.targetType);
  const current = { name: form.target, branch: form.branch };
  return (
    <fieldset>
      <Legend info={<>向ける先のキャッシュ・認証・ルートの設定が、そのまま効きます。向ける先を変えると、15 秒ほどで切り替わります。</>}>向ける先</Legend>
      <div className="flex flex-wrap gap-2">
        {(Object.keys(targetLabels) as TargetType[]).map((t) => (
          <label key={t} className={`cursor-pointer rounded border px-3 py-2 has-focus-visible:outline-2 ${form.targetType === t ? "border-accent bg-accent-soft" : "border-line-strong hover:bg-surface-2"}`}>
            <input type="radio" name="target-type" className="sr-only" checked={form.targetType === t} onChange={() => onChange({ targetType: t, target: "", branch: "" })} />
            <span className="block font-medium text-ink">{targetLabels[t].label}</span>
            <span className="block text-xs text-muted">{targetLabels[t].note}</span>
          </label>
        ))}
      </div>
      <div className="mt-3 max-w-sm">
        <Field label={targetLabels[form.targetType].label} error={error} hint={!loading && list.length === 0 ? "向けられるものがありません。先に作ってください" : undefined}>
          <select
            className={input}
            value={form.target ? keyOf(current) : ""}
            onChange={(e) => {
              const t = list.find((x) => keyOf(x) === e.target.value);
              onChange({ target: t?.name ?? "", branch: t?.branch ?? "" });
            }}
          >
            <option value="">選ぶ</option>
            {list.map((t) => (
              <option key={keyOf(t)} value={keyOf(t)}>
                {t.branch ? `${t.name} / ${t.branch}` : t.name}（{t.isPublic ? "公開" : "自分だけ"}）
              </option>
            ))}
            {form.target && !loading && !findTarget(targets, form) && <option value={keyOf(current)}>{form.target}（見つかりません）</option>}
          </select>
        </Field>
      </div>
    </fieldset>
  );
}
