import { useState } from "react";
import { Link } from "react-router";
import { consoleApi, useHostingOptions, useResourceMutations, useResources, useService, useServiceAction } from "@/api/console";
import { describeMutationError } from "@/api/errors";
import { confirmAction } from "@/components/Confirm";
import { DeployHistory } from "@/components/Deploy";
import { btn, btnPrimary, Field, input, Legend, Status } from "@/components/Form";
import { Mono, Panel, Skeleton } from "@/components/Page";
import { QueryError } from "@/components/QueryError";
import { ResourceEditor } from "@/components/ResourceEditor";
import { Back, ResourcePage, ResourceTable, type Resource } from "@/components/ResourceList";
import { formatDateTime } from "@/lib/format";
import { toggle } from "@/lib/hosting";
import { emptyPool, linesOf, type UserPoolSpec } from "@/lib/resources";

type User = { id: string; email: string; status: string; groups: string[] | null; createdMs: number; lastLoginMs: number };

const userStates = { confirmed: ["ok", "使える"], force_change: ["warn", "仮のパスワード"], disabled: ["off", "停止中"] } as const;

export function UserPoolsPage() {
  const [open, setOpen] = useState<string | null | undefined>(undefined);
  const pools = useResources("userpools", emptyPool);
  const status = useService<Record<string, number>>("userpools/status");
  const current = pools.data?.find((p) => p.name === open);
  const close = () => setOpen(undefined);
  return (
    <ResourcePage title="Cognito" description="アプリの利用者を登録させ、ログインさせます。ログインの画面は用意してあり、API Gateway がトークンを確かめます。" create="ユーザープールを作る" listing={open === undefined} onCreate={() => setOpen(null)}>
      {open === null ? (
        <Editor resource={null} onClose={close} />
      ) : current ? (
        <Detail key={current.name} resource={current} onClose={close} />
      ) : (
        <ResourceTable
          kind="userpools"
          title="ユーザープール"
          query={pools}
          onOpen={setOpen}
          empty={{ title: "まだユーザープールがありません", note: "アプリごとに 1 つ作ります。ログインのあとに戻る URL を決めると、すぐ使えます。" }}
          columns={[
            { label: "利用者", cell: ({ name }) => (status.data ? `${(status.data[name] ?? 0).toLocaleString()} 人` : "—") },
            { label: "登録", cell: ({ spec }) => (spec.selfSignUp ? "だれでもできる" : "ここで足した人だけ") },
            { label: "アプリ", cell: ({ spec }) => <Mono>{spec.clients.map((c) => c.id).join(", ") || "—"}</Mono> },
          ]}
        />
      )}
    </ResourcePage>
  );
}

function Detail({ resource, onClose }: { resource: Resource<UserPoolSpec>; onClose: () => void }) {
  const [editing, setEditing] = useState(resource.spec === null || !!resource.source?.problem);
  const hostSuffix = useHostingOptions().data?.hostSuffix ?? "";
  const { name, spec } = resource;
  if (editing || !spec) return <Editor resource={resource} onClose={() => (spec ? setEditing(false) : onClose())} onDeleted={onClose} />;
  const issuer = `https://auth${hostSuffix}/${name}`;
  return (
    <div className="space-y-4">
      <Panel title={name} aside={<Back onClick={onClose} />}>
        <div className="space-y-4 px-4 py-4">
          <dl className="grid gap-x-8 gap-y-3 sm:grid-cols-[auto_1fr]">
            <dt className="text-muted">発行者（issuer）</dt>
            <dd className="break-all">
              <Mono>{issuer}</Mono>
            </dd>
            <dt className="text-muted">登録</dt>
            <dd>{spec.selfSignUp ? "だれでもできる" : "ここで足した人だけ"}</dd>
            <dt className="text-muted">パスワード</dt>
            <dd>{spec.passwordMinLength} 文字以上</dd>
            <dt className="text-muted">ログインの長さ</dt>
            <dd>
              トークンは {spec.accessMinutes} 分。{spec.refreshDays} 日まで、ログインし直さずに新しくできる
            </dd>
            <dt className="text-muted">アプリ</dt>
            <dd className="space-y-2">
              {spec.clients.length === 0 && <span className="text-warn">まだありません。「設定を変える」で足すと、ログインできるようになります</span>}
              {spec.clients.map((c) => (
                <span key={c.id} className="block break-all">
                  <Mono>{c.id}</Mono>
                  <span className="block text-xs text-muted">{c.callbackUrls.join(" ・ ")}</span>
                </span>
              ))}
            </dd>
          </dl>
          <div className="flex flex-wrap gap-3">
            <button type="button" className={btn} onClick={() => setEditing(true)}>
              設定を変える
            </button>
            <Link to="/guide/cognito" className={btn}>
              アプリからの使い方
            </Link>
          </div>
        </div>
      </Panel>
      <Users pool={name} groups={spec.groups} />
      <DeployHistory kind="userpools" name={name} revision={resource.source?.revision} />
    </div>
  );
}

function Users({ pool, groups }: { pool: string; groups: string[] }) {
  const [text, setText] = useState("");
  const [search, setSearch] = useState("");
  const [email, setEmail] = useState<string | null>(null);
  // 仮のパスワードは、ここで 1 回だけ見せる（サーバーにはハッシュしか残らない）
  const [issued, setIssued] = useState<{ email: string; password: string } | null>(null);
  const users = useService<User[] | null>("userpools/users", { name: pool, text: search });
  const action = useServiceAction<{ temporaryPassword?: string }>();
  const act = (operation: string, u: User, extra: object = {}) =>
    action.mutate({ operation: `userpools/${operation}`, body: { name: pool, user: u.id, ...extra } }, { onSuccess: (r) => r?.temporaryPassword && setIssued({ email: u.email, password: r.temporaryPassword }) });
  const small = "rounded px-2 py-1 whitespace-nowrap hover:bg-surface-2 pointer-coarse:min-h-[44px] pointer-coarse:min-w-[44px]";
  return (
    <Panel
      title="利用者"
      aside={
        <button type="button" className="text-accent hover:underline pointer-coarse:min-h-[44px]" onClick={() => setEmail("")}>
          利用者を足す
        </button>
      }
    >
      {email !== null && (
        <form
          className="space-y-3 border-b border-line px-4 py-4"
          onSubmit={(e) => {
            e.preventDefault();
            const to = email.trim();
            action.mutate(
              { operation: "userpools/create-user", body: { name: pool, email: to } },
              {
                onSuccess: (r) => {
                  setEmail(null);
                  if (r.temporaryPassword) setIssued({ email: to, password: r.temporaryPassword });
                },
              },
            );
          }}
        >
          <Field label="メールアドレス" hint="仮のパスワードを作って、この画面に出します。最初のログインで変えてもらいます（メールは送りません）">
            <input className={`${input} max-w-sm`} type="email" required value={email} onChange={(e) => setEmail(e.target.value)} autoComplete="off" />
          </Field>
          <div className="flex gap-3">
            <button type="submit" className={btnPrimary} disabled={action.isPending}>
              足す
            </button>
            <button type="button" className={btn} onClick={() => setEmail(null)}>
              やめる
            </button>
          </div>
        </form>
      )}
      {issued && (
        <div role="status" className="flex flex-wrap items-center gap-3 border-b border-line bg-surface-2 px-4 py-3">
          <p className="min-w-0 break-all">
            {issued.email} の仮のパスワードは <Mono>{issued.password}</Mono> です。この画面を閉じると、もう見られません。
          </p>
          <button type="button" className={`${btn} ml-auto`} onClick={() => setIssued(null)}>
            閉じる
          </button>
        </div>
      )}
      {action.isError && (
        <p role="alert" className="border-b border-line px-4 py-2 text-bad">
          {describeMutationError(action.error)}
        </p>
      )}
      <form
        className="flex gap-3 border-b border-line px-4 py-3"
        onSubmit={(e) => {
          e.preventDefault();
          setSearch(text.trim());
        }}
      >
        <input className={`${input} max-w-sm`} aria-label="メールアドレスでさがす" placeholder="メールアドレスでさがす" value={text} onChange={(e) => setText(e.target.value)} autoComplete="off" />
        <button type="submit" className={btn}>
          さがす
        </button>
      </form>
      {users.isPending ? (
        <div className="p-4">
          <Skeleton className="h-16" />
        </div>
      ) : users.isError ? (
        <div className="p-4">
          <QueryError error={users.error} onRetry={() => void users.refetch()} />
        </div>
      ) : !users.data?.length ? (
        <p className="px-4 py-3 text-muted">{search ? "当てはまる人がいません。" : "まだいません。"}</p>
      ) : (
        <ul className="divide-y divide-line">
          {users.data.map((u) => {
            const [level, label] = userStates[u.status as keyof typeof userStates] ?? (["off", u.status] as const);
            const has = u.groups ?? [];
            return (
              <li key={u.id} className="space-y-1 px-4 py-2.5">
                <div className="flex flex-wrap items-center gap-x-5 gap-y-1">
                  <span className="min-w-0 flex-1 basis-56">
                    <span className="block font-medium break-all">{u.email}</span>
                    <span className="block text-xs text-muted">{u.lastLoginMs ? `最後のログイン ${formatDateTime(u.lastLoginMs)}` : "まだログインしていません"}</span>
                  </span>
                  <Status level={level} label={label} />
                  <span className="ml-auto flex flex-wrap gap-1">
                    <button type="button" className={`${small} text-accent`} disabled={action.isPending} onClick={async () => (await confirmAction(`${u.email} のパスワードを、新しい仮のパスワードに変えます。今のログインは切れます。`, { action: "変える" })) && act("reset-password", u)}>
                      仮のパスワード
                    </button>
                    <button type="button" className={`${small} text-accent`} disabled={action.isPending} onClick={() => act("set-disabled", u, { disabled: u.status !== "disabled" })}>
                      {u.status === "disabled" ? "使えるようにする" : "止める"}
                    </button>
                    <button type="button" className={`${small} text-bad`} disabled={action.isPending} aria-label={`${u.email} を消す`} onClick={async () => (await confirmAction(`利用者 ${u.email} を消します。元に戻せません。`)) && act("delete-user", u)}>
                      消す
                    </button>
                  </span>
                </div>
                {groups.length > 0 && (
                  <div className="flex flex-wrap gap-x-5" role="group" aria-label={`${u.email} のグループ`}>
                    {groups.map((g) => (
                      <label key={g} className="inline-flex cursor-pointer items-center gap-2 text-ink-2 pointer-coarse:min-h-[44px]">
                        <input type="checkbox" checked={has.includes(g)} disabled={action.isPending} onChange={() => act("set-groups", u, { groups: toggle(has, g) })} />
                        {g}
                      </label>
                    ))}
                  </div>
                )}
              </li>
            );
          })}
        </ul>
      )}
    </Panel>
  );
}

type ClientForm = { id: string; callback: string; logout: string };

function Editor({ resource, onClose, onDeleted = onClose }: { resource: Resource<UserPoolSpec> | null; onClose: () => void; onDeleted?: () => void }) {
  const [name, setName] = useState(resource?.name ?? "");
  const [spec, setSpec] = useState<UserPoolSpec>(resource?.spec ?? emptyPool);
  const [groups, setGroups] = useState(spec.groups.join("\n"));
  const [clients, setClients] = useState<ClientForm[]>(() => (resource ? spec.clients.map((c) => ({ id: c.id, callback: (c.callbackUrls ?? []).join("\n"), logout: (c.logoutUrls ?? []).join("\n") })) : [{ id: "web", callback: "", logout: "" }]));
  const [showErrors, setShowErrors] = useState(false);
  const { apply, remove } = useResourceMutations("userpools");
  const set = (patch: Partial<UserPoolSpec>) => setSpec((s) => ({ ...s, ...patch }));
  const setClient = (i: number, patch: Partial<ClientForm>) => setClients(clients.map((c, j) => (j === i ? { ...c, ...patch } : c)));
  const specJson = JSON.stringify({ ...spec, groups: linesOf(groups), clients: clients.map((c) => ({ id: c.id.trim(), callbackUrls: linesOf(c.callback), logoutUrls: linesOf(c.logout) })) });
  const missing = clients.some((c) => c.id.trim() === "" || linesOf(c.callback).length === 0);
  return (
    <ResourceEditor
      title={resource ? resource.name : "ユーザープールを作る"}
      source={resource?.source ?? null}
      yamlLabel="Kubernetes の YAML（UserPool）"
      yamlHint="taramanji cloud の UserPool（CRD）です。利用者やパスワードは、ここには入りません。"
      formValid={() => {
        setShowErrors(true);
        return name.trim() !== "" && !missing;
      }}
      preview={async () => (await consoleApi.previewResource({ kind: "userpools", name: name.trim(), specJson })).yaml}
      onSave={(yaml) => apply.mutate({ name: name.trim(), specJson: yaml === null ? specJson : "", yaml: yaml ?? "", revision: resource?.source?.revision ?? "" }, { onSuccess: (r) => !r.dnsProblem && onClose() })}
      onDelete={async () => resource && (await confirmAction(`ユーザープール ${resource.name} を消します。利用者はログインできなくなります。`)) && remove.mutate({ name: resource.name, revision: resource.source?.revision ?? "" }, { onSuccess: onDeleted })}
      onClose={onClose}
      saving={apply.isPending || remove.isPending}
      error={apply.error ?? remove.error}
      warning={apply.data?.dnsProblem ? `保存しましたが、ログインのホスト名を DNS に入れられませんでした: ${apply.data.dnsProblem}` : undefined}
    >
      <Field label="名前" error={showErrors && name.trim() === "" ? "名前を入れてください" : undefined} hint="英小文字・数字・ハイフンで 40 文字まで。あとから変えられません">
        <input className={`${input} max-w-sm`} value={name} disabled={resource !== null} onChange={(e) => setName(e.target.value)} placeholder="members" autoComplete="off" spellCheck={false} />
      </Field>
      <label className="inline-flex cursor-pointer items-center gap-2 pointer-coarse:min-h-[44px]">
        <input type="checkbox" checked={spec.selfSignUp} onChange={(e) => set({ selfSignUp: e.target.checked })} />
        だれでも自分で登録できる
      </label>
      <p className="text-xs text-muted">メールは送らないので、アドレスが本人のものかは確かめられません。知っている人だけに使わせるときは、外してください。</p>
      <fieldset>
        <Legend info={<>ログインのあと、決めた URL（コールバック）にだけ戻します。ここにない URL には戻せません。ブラウザのアプリなので、秘密の鍵は使わず PKCE で守ります。</>}>アプリ</Legend>
        <ul className="space-y-3">
          {clients.map((c, i) => (
            <li key={i} className="space-y-3 rounded border border-line px-3 py-3">
              <div className="flex items-end gap-3">
                <Field label="アプリの ID（client_id）">
                  <input className={input} value={c.id} onChange={(e) => setClient(i, { id: e.target.value })} autoComplete="off" spellCheck={false} />
                </Field>
                <button type="button" className={`${btn} ml-auto`} aria-label={`アプリ ${c.id || i + 1} を外す`} onClick={() => setClients(clients.filter((_, j) => j !== i))}>
                  外す
                </button>
              </div>
              <Field label="ログインのあとに戻る URL（1 行に 1 つ）">
                <textarea className={`${input} h-16 font-mono text-[13px]`} value={c.callback} onChange={(e) => setClient(i, { callback: e.target.value })} placeholder="https://shop-cloud.taramanji.com/callback" spellCheck={false} />
              </Field>
              <Field label="ログアウトのあとに戻る URL（なくてもよい）">
                <textarea className={`${input} h-16 font-mono text-[13px]`} value={c.logout} onChange={(e) => setClient(i, { logout: e.target.value })} spellCheck={false} />
              </Field>
            </li>
          ))}
        </ul>
        <button type="button" className={`${btn} mt-2`} onClick={() => setClients([...clients, { id: "", callback: "", logout: "" }])}>
          アプリを足す
        </button>
        {showErrors && missing && <p className="mt-1 text-xs text-bad">アプリの ID と、戻る URL を入れてください</p>}
      </fieldset>
      <div className="grid gap-4 sm:grid-cols-3">
        <Field label="パスワードの長さ（8〜64）">
          <input className={input} type="number" min={8} max={64} value={spec.passwordMinLength} onChange={(e) => set({ passwordMinLength: Number(e.target.value) })} />
        </Field>
        <Field label="トークンの長さ（5〜1440 分）">
          <input className={input} type="number" min={5} max={1440} value={spec.accessMinutes} onChange={(e) => set({ accessMinutes: Number(e.target.value) })} />
        </Field>
        <Field label="ログインし直すまで（1〜365 日）">
          <input className={input} type="number" min={1} max={365} value={spec.refreshDays} onChange={(e) => set({ refreshDays: Number(e.target.value) })} />
        </Field>
      </div>
      <Field label="グループ（1 行に 1 つ・なくてもよい）" hint="利用者に付けると、X-User-Groups で関数に届きます">
        <textarea className={`${input} h-16 max-w-sm font-mono text-[13px]`} value={groups} onChange={(e) => setGroups(e.target.value)} placeholder="admin" spellCheck={false} />
      </Field>
    </ResourceEditor>
  );
}
