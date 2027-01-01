import { useState } from "react";
import { consoleApi, useBuckets, useDatabases, useHostingOptions, useQueues, useResources, useRoleMutations, useRoles, useService, useTables } from "@/api/console";
import type { Role } from "@/api/gen/taramanji/cloud/v1/console_pb";
import { confirmAction } from "@/components/Confirm";
import { DeployBadge, DeployHistory } from "@/components/Deploy";
import { btn, btnPrimary, Field, input, Legend, Status } from "@/components/Form";
import { EmptyState, Mono, PageHeader, Panel, Skeleton } from "@/components/Page";
import { QueryError } from "@/components/QueryError";
import { ResourceEditor } from "@/components/ResourceEditor";
import { toggle } from "@/lib/hosting";
import { emptyStream } from "@/lib/resources";
import { emptyRoleForm, emptyStatement, roleFormErrors, roleFormOf, roleService, roleServices, roleSpecOf, toggleActions, type RoleForm, type StatementForm } from "@/lib/table";
import { StoreDisabled } from "@/pages/FunctionsPage";
import { CoreDisabled } from "@/pages/TablesPage";

export function RolesPage() {
  const options = useHostingOptions();
  const enabled = options.data?.coreEnabled === true;
  const roles = useRoles(enabled);
  const [open, setOpen] = useState<string | null | undefined>(undefined);
  const current = roles.data?.roles.find((r) => r.spec?.name === open);
  const close = () => setOpen(undefined);
  return (
    <>
      <PageHeader
        title="IAM Roles"
        description="関数が何をしてよいかを決めます。関数に付けると、鍵を渡さなくても AWS の SDK がそのまま使えます。"
        actions={
          enabled &&
          open === undefined && (
            <button type="button" className={btnPrimary} onClick={() => setOpen(null)}>
              ロールを作る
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
        <CoreDisabled />
      ) : open === null ? (
        <Editor role={null} onClose={close} />
      ) : current ? (
        <div className="space-y-4">
          <Editor key={open} role={current} onClose={close} />
          <DeployHistory kind="roles" name={open ?? ""} revision={current.source?.revision} />
        </div>
      ) : (
        <Panel title="ロール">
          {roles.isPending ? (
            <div className="p-4">
              <Skeleton className="h-24" />
            </div>
          ) : roles.isError ? (
            <div className="p-4">
              <QueryError error={roles.error} onRetry={() => void roles.refetch()} />
            </div>
          ) : roles.data.roles.length === 0 ? (
            <EmptyState title="まだロールがありません">「orders テーブルを読む・書く」のような許可をまとめて名前を付け、関数の設定の「ロール」で選びます。</EmptyState>
          ) : (
            <div className="overflow-x-auto">
              <table className="w-full min-w-[560px] text-left">
                <thead className="border-b border-line bg-surface-2 text-[13px] text-ink-2">
                  <tr>
                    <th className="px-4 py-2 font-semibold">名前</th>
                    <th className="px-4 py-2 font-semibold">説明</th>
                    <th className="px-4 py-2 font-semibold">使っている関数</th>
                    <th className="px-4 py-2 font-semibold">デプロイ</th>
                  </tr>
                </thead>
                <tbody className="divide-y divide-line [&>tr:hover]:bg-surface-2">
                  {roles.data.roles.map((r) => (
                    <tr key={r.spec?.name}>
                      <td className="px-4 py-2.5">
                        <button type="button" className="font-medium text-accent hover:underline" onClick={() => setOpen(r.spec?.name)}>
                          {r.spec?.name}
                        </button>
                      </td>
                      <td className="px-4 py-2.5 text-ink-2">{r.source?.problem ? <Status level="bad" label="YAML に問題" /> : r.spec?.description || "—"}</td>
                      <td className="px-4 py-2.5">{r.functions.length > 0 ? <Mono>{r.functions.join(", ")}</Mono> : <span className="text-muted">なし</span>}</td>
                      <td className="px-4 py-2.5">
                        <DeployBadge kind="roles" name={r.spec?.name ?? ""} revision={r.source?.revision} />
                      </td>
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

function Editor({ role, onClose }: { role: Role | null; onClose: () => void }) {
  const isNew = role === null;
  const [form, setForm] = useState<RoleForm>(() => (role?.spec && !role.source?.problem ? roleFormOf(role.spec) : { ...emptyRoleForm(), name: role?.spec?.name ?? "" }));
  const [showErrors, setShowErrors] = useState(false);
  const { apply, remove } = useRoleMutations();
  const text = (v: readonly (string | undefined)[] | undefined) => (v ?? []).filter((x) => x !== undefined && x !== "") as string[];
  // サービスごとの、選べる対象の名前
  const names: Record<string, string[]> = {
    dynamodb: text(useTables(true).data?.tables.map((t) => t.spec?.name)),
    s3: text(useBuckets(true).data?.buckets.map((b) => b.name)),
    "rds-db": text(useDatabases(true).data?.databases.filter((d) => d.engine === "postgres").map((d) => d.name)),
    sqs: text(useQueues(true).data?.queues.map((q) => q.spec?.name)),
    logs: text(useService<{ name: string }[]>("logs/groups").data?.map((g) => g.name)),
    firehose: text(useResources("streams", emptyStream).data?.map((r) => r.name)),
  };
  const errors = roleFormErrors(form);
  const err = (k: keyof RoleForm) => (showErrors ? errors[k] : undefined);
  const set = (patch: Partial<RoleForm>) => setForm((f) => ({ ...f, ...patch }));
  const update = (i: number, patch: Partial<StatementForm>) => set({ statements: form.statements.map((s, j) => (j === i ? { ...s, ...patch } : s)) });
  return (
    <ResourceEditor
      title={isNew ? "ロールを作る" : (role.spec?.name ?? "")}
      source={role?.source ?? null}
      yamlLabel="Kubernetes の YAML（IAMRole）"
      yamlHint="操作を 1 つずつ選ぶ（dynamodb:GetItem だけ、など）ときは、ここで書きます。"
      formValid={() => {
        setShowErrors(true);
        return Object.keys(errors).length === 0;
      }}
      preview={async () => (await consoleApi.previewRole({ spec: roleSpecOf(form) })).yaml}
      onSave={(yaml) => apply.mutate({ spec: yaml === null ? roleSpecOf(form) : { name: form.name.trim() }, yaml: yaml ?? "", revision: role?.source?.revision ?? "" }, { onSuccess: onClose })}
      onDelete={async () => role?.spec && (await confirmAction(`ロール ${role.spec.name} を消します。`)) && remove.mutate({ name: role.spec.name, revision: role.source?.revision ?? "" }, { onSuccess: onClose })}
      onClose={onClose}
      saving={apply.isPending || remove.isPending}
      error={apply.error ?? remove.error}
    >
      <div className="grid gap-4 sm:grid-cols-2">
        <Field label="名前" error={err("name")} hint="英小文字・数字・ハイフンで 40 文字まで。あとから変えられません">
          <input className={input} value={form.name} disabled={!isNew} onChange={(e) => set({ name: e.target.value })} placeholder="orders-writer" autoComplete="off" spellCheck={false} />
        </Field>
        <Field label="説明（なくてもよい）" error={err("description")}>
          <input className={input} value={form.description} onChange={(e) => set({ description: e.target.value })} placeholder="注文を読み書きする" />
        </Field>
      </div>
      <fieldset>
        <Legend info={<>書いていないことは、できません。「断る」は「許す」より強く、どちらにも当たるときは断ります。変えると、動いている関数にもすぐ（10 秒ほどで）効きます。</>}>許可</Legend>
        <ul className="space-y-3">
          {form.statements.map((s, i) => (
            <li key={i} className="space-y-3 rounded border border-line px-3 py-3">
              <div className="flex items-center gap-2">
                <select className={`${input} max-w-32`} aria-label="許すか断るか" value={s.effect} onChange={(e) => update(i, { effect: e.target.value })}>
                  <option value="Allow">許す</option>
                  <option value="Deny">断る</option>
                </select>
                {!s.raw && (
                  <select className={`${input} max-w-52`} aria-label="サービス" value={s.service} onChange={(e) => update(i, { ...emptyStatement(e.target.value), effect: s.effect })}>
                    {roleServices.map((x) => (
                      <option key={x.id} value={x.id}>
                        {x.label}
                      </option>
                    ))}
                  </select>
                )}
                <button type="button" className={`${btn} ml-auto`} aria-label={`許可 ${i + 1} を外す`} onClick={() => set({ statements: form.statements.filter((_, j) => j !== i) })}>
                  外す
                </button>
              </div>
              {s.raw ? (
                <p className="break-all text-ink-2">
                  <Mono>{s.raw.actions.join(", ")}</Mono> を <Mono>{s.raw.resources.join(", ")}</Mono> に。細かい指定なので、YAML で直してください。
                </p>
              ) : (
                <>
                  <div className="flex flex-wrap gap-x-5 gap-y-2" role="group" aria-label="できること">
                    {roleService(s.service).actions.map((a) => (
                      <label key={a.id} className="inline-flex cursor-pointer items-center gap-2 pointer-coarse:min-h-[36px]">
                        <input type="checkbox" checked={a.actions.every((x) => s.actions.includes(x))} onChange={() => update(i, { actions: toggleActions(s.actions, a.actions) })} />
                        <span>
                          {a.label} <span className="text-xs text-muted">{a.note}</span>
                        </span>
                      </label>
                    ))}
                  </div>
                  <div className="flex flex-wrap gap-x-5 gap-y-2" role="group" aria-label={roleService(s.service).target}>
                    {[...new Set(["*", ...(names[s.service] ?? []), ...s.names])].map((n) => (
                      <label key={n} className="inline-flex cursor-pointer items-center gap-2 pointer-coarse:min-h-[36px]">
                        <input type="checkbox" checked={s.names.includes(n)} onChange={() => update(i, { names: toggle(s.names, n) })} />
                        <span className="break-all">{n === "*" ? `全部の${roleService(s.service).target}` : n}</span>
                      </label>
                    ))}
                  </div>
                </>
              )}
            </li>
          ))}
        </ul>
        <button type="button" className={`${btn} mt-2`} onClick={() => set({ statements: [...form.statements, emptyStatement()] })}>
          許可を足す
        </button>
        {err("statements") && <p className="mt-1 text-xs text-bad">{err("statements")}</p>}
      </fieldset>
      {role && (
        <p className="text-ink-2">
          ARN: <Mono>{role.arn}</Mono>
          {role.functions.length > 0 && <>・使っている関数: {role.functions.join("・")}</>}
        </p>
      )}
    </ResourceEditor>
  );
}
