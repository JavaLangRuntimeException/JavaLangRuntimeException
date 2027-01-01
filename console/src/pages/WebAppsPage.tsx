import { useState } from "react";
import { Link } from "react-router";
import { consoleApi, useApis, useHostingOptions, useSecrets, useWebAppBuildLog, useWebAppBuilds, useWebAppMutations, useWebApps } from "@/api/console";
import { confirmAction } from "@/components/Confirm";
import { describeMutationError } from "@/api/errors";
import type { GetHostingOptionsResponse, WebApp, WebAppBuild } from "@/api/gen/taramanji/cloud/v1/console_pb";
import { DeployBadge, DeployHistory } from "@/components/Deploy";
import { btn, btnPrimary, Field, InfoTip, input, Legend, Status } from "@/components/Form";
import { EmptyState, Mono, PageHeader, Panel, Skeleton } from "@/components/Page";
import { QueryError } from "@/components/QueryError";
import { VisibilityBadge } from "@/components/Visibility";
import { ResourceEditor } from "@/components/ResourceEditor";
import { formatCpu, num } from "@/lib/capacity";
import { ago } from "@/lib/deploy";
import { formatBytes } from "@/lib/format";
import {
  buildDuration,
  buildPhase,
  emptyWebAppForm,
  isLive,
  MAX_BRANCHES,
  plainLog,
  webAppFormErrors,
  webAppFormOf,
  webAppHosts,
  webAppSpecOf,
  type WebAppForm,
} from "@/lib/webapp";
import { dnsNote } from "@/pages/CdnPage";
import { ConnectionPicker, StoreDisabled } from "@/pages/FunctionsPage";

export function WebAppsPage() {
  const options = useHostingOptions();
  const opt = options.data;
  const enabled = opt?.webAppsEnabled === true;
  const apps = useWebApps(enabled);
  // undefined = 一覧、null = 新しく作る、文字列 = その名前のアプリ（一覧を読み直しても、開いたまま新しい様子になる）
  const [open, setOpen] = useState<string | null | undefined>(undefined);
  const current = apps.data?.webApps.find((a) => a.spec?.name === open);

  return (
    <>
      <PageHeader
        title="Web Apps"
        description="GitHub のブランチを、push のたびにビルドして配ります。ブランチごとに URL が付き、だれでも見られるか、自分だけかを選べます。"
        actions={
          enabled &&
          open === undefined && (
            <button type="button" className={btnPrimary} onClick={() => setOpen(null)}>
              Web アプリを作る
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
          この環境では Web アプリを使えません（ビルド用の namespace がありません）。
        </p>
      ) : open === null ? (
        <Editor app={null} opt={options.data} onClose={() => setOpen(undefined)} />
      ) : current ? (
        <Detail key={open} app={current} opt={options.data} onClose={() => setOpen(undefined)} />
      ) : (
        <Panel title="Web アプリ">
          {apps.isPending ? (
            <div className="p-4">
              <Skeleton className="h-24" />
            </div>
          ) : apps.isError ? (
            <div className="p-4">
              <QueryError error={apps.error} onRetry={() => void apps.refetch()} />
            </div>
          ) : apps.data.webApps.length === 0 ? (
            <EmptyState title="まだ Web アプリがありません">GitHub のリポジトリとブランチを選ぶと、ビルドして URL を付けます。静的に書き出すサイト（React・Vue・Astro・素の HTML など）も、サーバーで動かすもの（Next.js・Nuxt などの SSR）も置けます。</EmptyState>
          ) : (
            <AppTable apps={apps.data.webApps} onOpen={setOpen} />
          )}
        </Panel>
      )}
    </>
  );
}

function AppTable({ apps, onOpen }: { apps: WebApp[]; onOpen: (name: string) => void }) {
  return (
    <div className="overflow-x-auto">
      <table className="w-full min-w-[720px] text-left">
        <thead className="border-b border-line bg-surface-2 text-[13px] text-ink-2">
          <tr>
            <th className="px-4 py-2 font-semibold">名前</th>
            <th className="px-4 py-2 font-semibold">ブランチと URL</th>
            <th className="px-4 py-2 font-semibold">リポジトリ</th>
            <th className="px-4 py-2 font-semibold">定義</th>
          </tr>
        </thead>
        <tbody className="divide-y divide-line [&>tr:hover]:bg-surface-2">
          {apps.map((a) => (
            <tr key={a.spec?.name} className="align-top">
              <td className="px-4 py-2.5">
                <button type="button" className="font-medium text-accent hover:underline" onClick={() => onOpen(a.spec?.name ?? "")}>
                  {a.spec?.name}
                </button>
              </td>
              <td className="px-4 py-2.5">
                {a.source?.problem ? <Status level="bad" label="YAML に問題" /> : <BranchList app={a} />}
                {a.problem && <p className="mt-1 text-xs text-warn">{a.problem}</p>}
              </td>
              <td className="px-4 py-2.5">
                <Mono>{a.spec?.repository}</Mono>
              </td>
              <td className="px-4 py-2.5">
                <DeployBadge kind="webapps" name={a.spec?.name ?? ""} revision={a.source?.revision} />
              </td>
            </tr>
          ))}
        </tbody>
      </table>
    </div>
  );
}

function BranchList({ app }: { app: WebApp }) {
  return (
    <ul className="space-y-1">
      {app.branches.map((b) => {
        const st = buildPhase(b.latestPhase);
        const isPublic = app.spec?.branches.find((x) => x.name === b.name)?.public === true;
        return (
          <li key={b.name} className="flex flex-wrap items-center gap-x-2 gap-y-0.5">
            <Mono>{b.name}</Mono>
            <VisibilityBadge isPublic={isPublic} />
            <Status level={st.level} label={st.label} />
            {b.active ? (
              <a href={`https://${b.host}`} target="_blank" rel="noreferrer" className="font-mono text-[13px] text-accent hover:underline">
                {b.host}
              </a>
            ) : (
              <span className="font-mono text-[13px] text-muted">{b.host}</span>
            )}
          </li>
        );
      })}
    </ul>
  );
}

function Detail({ app, opt, onClose }: { app: WebApp; opt: GetHostingOptionsResponse; onClose: () => void }) {
  const [editing, setEditing] = useState(app.source?.problem !== "");
  const name = app.spec?.name ?? "";
  if (editing) {
    return (
      <div className="space-y-4">
        <Editor app={app} opt={opt} onClose={() => (app.source?.problem ? onClose() : setEditing(false))} onDeleted={onClose} />
        <DeployHistory kind="webapps" name={name} revision={app.source?.revision} />
      </div>
    );
  }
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
          {app.problem && (
            <p role="alert" className="rounded border border-line bg-surface-2 px-3 py-2 text-warn">
              {app.problem}
            </p>
          )}
          <dl className="grid gap-x-8 gap-y-3 sm:grid-cols-[auto_1fr]">
            <dt className="text-muted">リポジトリ</dt>
            <dd>
              <a href={`https://github.com/${app.spec?.repository}`} target="_blank" rel="noreferrer" className="font-mono text-[13px] text-accent hover:underline">
                {app.spec?.repository}
              </a>
            </dd>
            <dt className="text-muted">動かし方</dt>
            <dd>
              {app.spec?.ssr ? (
                <>
                  サーバー（SSR）・<Mono>{app.spec.instanceType}</Mono>
                </>
              ) : (
                "静的なサイト"
              )}
            </dd>
            <dt className="text-muted">ブランチ</dt>
            <dd>
              <BranchList app={app} />
            </dd>
          </dl>
          <button type="button" className={btn} onClick={() => setEditing(true)}>
            設定を変える
          </button>
        </div>
      </Panel>
      <Builds app={app} />
      <DeployHistory kind="webapps" name={name} revision={app.source?.revision} />
    </div>
  );
}

function Builds({ app }: { app: WebApp }) {
  const name = app.spec?.name ?? "";
  const builds = useWebAppBuilds(name);
  const { rebuild, pin } = useWebAppMutations();
  const [log, setLog] = useState<string | null>(null);
  const branches = app.spec?.branches ?? [];
  const pinned = branches.filter((b) => b.pin !== "");
  const busy = rebuild.isPending || pin.isPending;
  const error = rebuild.error ?? pin.error;
  const list = builds.data?.builds ?? [];
  const shown = list.find((b) => b.name === log);
  const ssr = app.spec?.ssr === true;

  return (
    <>
      <Panel title="ビルド" aside="新しい順。ブランチごとに 10 個まで残します">
        <div className="flex flex-wrap items-center gap-2 border-b border-line px-4 py-3">
          {branches.map((b) => (
            <button key={b.name} type="button" className={btn} disabled={busy} onClick={() => rebuild.mutate({ name, branch: b.name })}>
              {b.name} をもう一度ビルド
            </button>
          ))}
          {rebuild.isSuccess && <span className="text-xs text-muted">頼みました。15 秒ほどで始まります。</span>}
        </div>
        {pinned.map((b) => (
          <p key={b.name} role="status" className="flex flex-wrap items-center gap-3 border-b border-line bg-surface-2 px-4 py-2 text-warn">
            {b.name} は {b.pin} に固定しています。新しいビルドができても切り替わりません。
            <button type="button" className={btn} disabled={busy} onClick={() => pin.mutate({ name, branch: b.name, build: "" })}>
              固定をやめて最新にする
            </button>
          </p>
        ))}
        {error && (
          <p role="alert" className="border-b border-line px-4 py-2 text-bad">
            {describeMutationError(error)}
          </p>
        )}
        {builds.isPending ? (
          <div className="p-4">
            <Skeleton className="h-24" />
          </div>
        ) : builds.isError ? (
          <div className="p-4">
            <QueryError error={builds.error} onRetry={() => void builds.refetch()} />
          </div>
        ) : list.length === 0 ? (
          <EmptyState title="まだビルドがありません">定義がクラスターに入ると、最初のビルドが始まります。</EmptyState>
        ) : (
          <div className="overflow-x-auto">
            <table className="w-full min-w-[720px] text-left">
              <thead className="border-b border-line bg-surface-2 text-[13px] text-ink-2">
                <tr>
                  <th className="px-4 py-2 font-semibold">状態</th>
                  <th className="px-4 py-2 font-semibold">ブランチ</th>
                  <th className="px-4 py-2 font-semibold">コミット</th>
                  <th className="px-4 py-2 font-semibold">いつ</th>
                  <th className="px-4 py-2 font-semibold">時間</th>
                  <th className="px-4 py-2 font-semibold">操作</th>
                </tr>
              </thead>
              <tbody className="divide-y divide-line [&>tr:hover]:bg-surface-2">
                {list.map((b) => (
                  <BuildRow
                    key={b.name}
                    build={b}
                    repository={app.spec?.repository ?? ""}
                    open={log === b.name}
                    busy={busy}
                    onLog={() => setLog(log === b.name ? null : b.name)}
                    onServe={async () =>
                      (await confirmAction(`${b.branch} を ${b.commit.slice(0, 7)} のビルドに戻します。固定をやめるまで、新しいビルドには切り替わりません。`, { action: "戻す", danger: false })) &&
                      pin.mutate({ name, branch: b.branch, build: b.name })
                    }
                  />
                ))}
              </tbody>
            </table>
          </div>
        )}
      </Panel>
      {shown && <BuildLog key={shown.name} app={name} build={shown} />}
      {shown && ssr && shown.active && <BuildLog key={`server-${shown.name}`} app={name} build={shown} server />}
    </>
  );
}

function BuildRow({ build: b, repository, open, busy, onLog, onServe }: { build: WebAppBuild; repository: string; open: boolean; busy: boolean; onLog: () => void; onServe: () => void }) {
  const st = buildPhase(b.phase);
  return (
    <tr className="align-top">
      <td className="px-4 py-2.5">
        <Status level={st.level} label={st.label} />
        {b.active && <span className="ml-2 rounded bg-accent-soft px-1.5 py-0.5 text-xs text-accent">配信中</span>}
        {b.message && <p className="mt-1 max-w-[48ch] text-xs break-words whitespace-pre-wrap text-ink-2">{plainLog(b.message)}</p>}
      </td>
      <td className="px-4 py-2.5">
        <Mono>{b.branch}</Mono>
      </td>
      <td className="px-4 py-2.5">
        <a href={`https://github.com/${repository}/commit/${b.commit}`} target="_blank" rel="noreferrer" className="font-mono text-[13px] text-accent hover:underline">
          {b.commit.slice(0, 7)}
        </a>
      </td>
      <td className="px-4 py-2.5 whitespace-nowrap text-ink-2">{ago(b.createdMs)}</td>
      <td className="px-4 py-2.5 whitespace-nowrap text-ink-2">{buildDuration(b) || "—"}</td>
      <td className="px-4 py-2.5">
        <div className="flex flex-wrap gap-2">
          <button type="button" className={btn} aria-expanded={open} onClick={onLog}>
            {open ? "ログを閉じる" : "ログ"}
          </button>
          {b.phase === "Succeeded" && !b.active && (
            <button type="button" className={btn} disabled={busy} onClick={onServe}>
              これに戻す
            </button>
          )}
        </div>
      </td>
    </tr>
  );
}

function BuildLog({ app, build, server = false }: { app: string; build: WebAppBuild; server?: boolean }) {
  // サーバーのログは、動いているあいだずっと増える
  const live = server || isLive(build.phase);
  const log = useWebAppBuildLog(app, build.name, live, server);
  return (
    <Panel title={server ? "サーバーのログ" : "ビルドのログ"} aside={<Mono>{build.name}</Mono>}>
      {log.isPending ? (
        <div className="p-4">
          <Skeleton className="h-24" />
        </div>
      ) : log.isError ? (
        <div className="p-4">
          <QueryError error={log.error} onRetry={() => void log.refetch()} />
        </div>
      ) : (
        <pre className="max-h-[32rem] overflow-auto px-4 py-3 font-mono text-[12px] leading-5 whitespace-pre-wrap text-ink">{plainLog(log.data.log) || (server ? "動いているサーバーがないか、まだ何も出していません（リクエストがないと 0 台になり、ログは残りません）" : live ? "まだログがありません" : "ログは残っていません")}</pre>
      )}
    </Panel>
  );
}

function Editor({ app, opt, onClose, onDeleted = onClose }: { app: WebApp | null; opt: GetHostingOptionsResponse; onClose: () => void; onDeleted?: () => void }) {
  const isNew = app === null;
  const [form, setForm] = useState<WebAppForm>(() => (app?.spec && !app.source?.problem ? webAppFormOf(app.spec, opt.defaultServerType) : { ...emptyWebAppForm(opt.nodeVersions, opt.defaultServerType), name: app?.spec?.name ?? "" }));
  const [showErrors, setShowErrors] = useState(false);
  const { apply, remove } = useWebAppMutations();
  const secrets = useSecrets(true).data?.secrets.map((s) => s.name) ?? [];
  const apis = useApis(true).data?.apis.map((a) => a.spec?.name ?? "").filter((n) => n !== "") ?? [];
  const errors = webAppFormErrors(form);
  const err = (k: keyof WebAppForm) => (showErrors ? errors[k] : undefined);
  const set = (patch: Partial<WebAppForm>) => setForm((f) => ({ ...f, ...patch }));
  const suffix = { private: opt.cdnHostSuffix, public: opt.webHostSuffix };
  const hosts = webAppSpecOf(form).branches.flatMap((b) => webAppHosts(form.name, b, suffix));
  const problemOf = (d: { dnsProblem: string; cacheProblem: string } | undefined) => (d ? [dnsNote(opt.dnsEnabled, d.dnsProblem, hosts.join(" ")), d.cacheProblem].filter(Boolean).join(" ") || undefined : undefined);

  return (
    <ResourceEditor
      title={isNew ? "Web アプリを作る" : (app.spec?.name ?? "")}
      source={app?.source ?? null}
      yamlLabel="Kubernetes の YAML（WebApp）"
      yamlHint="taramanji cloud の WebApp（CRD）です。決められた項目のほかは書けません。"
      formValid={() => {
        setShowErrors(true);
        return Object.keys(errors).length === 0;
      }}
      preview={async () => (await consoleApi.previewWebApp({ spec: webAppSpecOf(form) })).yaml}
      onSave={(yaml) =>
        apply.mutate(
          { spec: yaml === null ? webAppSpecOf(form) : { name: form.name.trim() }, yaml: yaml ?? "", revision: app?.source?.revision ?? "" },
          { onSuccess: (res) => !problemOf(res) && onClose() },
        )
      }
      onDelete={async () => {
        if (!app?.spec || !(await confirmAction(`${app.spec.name} を消します。URL は使えなくなり、ビルドしたファイルも消えます（GitHub のリポジトリは残ります）。`))) return;
        remove.mutate({ name: app.spec.name, revision: app.source?.revision ?? "" }, { onSuccess: (res) => !(res.dnsProblem || res.cacheProblem) && onDeleted() });
      }}
      onClose={onClose}
      saving={apply.isPending || remove.isPending}
      error={apply.error ?? remove.error}
      warning={problemOf(apply.data ?? remove.data)}
    >
      <Field
        label="名前"
        info={<>ホスト名の一部になります。ブランチごとに <code>&lt;ブランチ&gt;--&lt;名前&gt;{opt.cdnHostSuffix}</code>（公開するなら <code>{opt.webHostSuffix}</code> も）が付き、DNS は自動で登録されます。</>}
        hint="英小文字・数字・ハイフンで 28 文字まで。あとから変えられません"
        error={err("name")}
      >
        <input className={`${input} max-w-sm`} value={form.name} disabled={!isNew} onChange={(e) => set({ name: e.target.value })} placeholder="shop" autoComplete="off" spellCheck={false} />
      </Field>

      <div className="grid gap-4 sm:grid-cols-2">
        <Field label="GitHub のリポジトリ" error={err("repository")} hint="owner/name か、リポジトリの URL" info={<>30 秒ごとに見に行き、選んだブランチに新しいコミットがあればビルドします。GitHub 側の設定（Webhook など）は要りません。</>}>
          <input className={input} value={form.repository} onChange={(e) => set({ repository: e.target.value })} placeholder="owner/name" autoComplete="off" spellCheck={false} />
        </Field>
        <Field
          label="リポジトリのトークン"
          error={err("tokenSecret")}
          hint="公開のリポジトリなら要りません"
          info={<>非公開のリポジトリを読むトークンです。GitHub の fine-grained personal access token を、そのリポジトリの Contents の読み取りだけで作り、Secrets Manager に置いてから選んでください。取得の段だけで使い、ビルドのコマンドには渡りません。</>}
        >
          <select className={input} value={form.tokenSecret} onChange={(e) => set({ tokenSecret: e.target.value })}>
            <option value="">使わない（公開のリポジトリ）</option>
            <Options names={secrets} selected={form.tokenSecret} />
          </select>
        </Field>
      </div>

      <BranchEditor form={form} error={err("branches")} suffix={suffix} onChange={set} />

      <ModeEditor form={form} opt={opt} onChange={set} />

      <fieldset>
        <Legend info={<>空の欄は自動で決めます。ロックファイルから npm・pnpm・yarn を選んで依存を入れ、<code>package.json</code> の <code>build</code> を動かします。<code>package.json</code> がなければ、そのまま配ります。</>}>ビルド</Legend>
        <div className="grid gap-4 sm:grid-cols-2">
          <Field label="アプリの場所" error={err("appRoot")} hint="空なら、リポジトリの一番上" info={<>1 つのリポジトリにいくつかのアプリがあるときの、ビルドするディレクトリです。ロックファイルもここに要ります。</>}>
            <input className={`${input} font-mono text-[13px]`} value={form.appRoot} onChange={(e) => set({ appRoot: e.target.value })} placeholder="frontend" autoComplete="off" spellCheck={false} />
          </Field>
          <Field label="Node.js" info={<>ビルドに使う Node.js の版です。SSR なら、サーバーも同じ版で動きます。</>}>
            <select className={input} value={form.nodeVersion} onChange={(e) => set({ nodeVersion: e.target.value })}>
              {opt.nodeVersions.map((v) => (
                <option key={v} value={v}>
                  {v}
                </option>
              ))}
            </select>
          </Field>
          <Field label="依存を入れるコマンド" hint="空なら自動" info={<>決まった入れ方があるときだけ入れてください。シェルで動きます。</>}>
            <input className={`${input} font-mono text-[13px]`} value={form.installCommand} onChange={(e) => set({ installCommand: e.target.value })} placeholder="npm ci" autoComplete="off" spellCheck={false} />
          </Field>
          <Field label="ビルドのコマンド" hint="空なら npm run build" info={<>1 回のビルドは、メモリ 1.5 GiB・20 分までです。同時に動くのは 1 つで、ほかは順番を待ちます。</>}>
            <input className={`${input} font-mono text-[13px]`} value={form.buildCommand} onChange={(e) => set({ buildCommand: e.target.value })} placeholder="npm run build" autoComplete="off" spellCheck={false} />
          </Field>
          {!form.ssr && <Field label="出力先" error={err("outputDir")} hint="空なら dist・build・out・_site などから探します" info={<>ビルドが書き出すディレクトリです（アプリの場所から見た相対パス）。この中のファイルだけを配ります。<code>.env</code> などの隠しファイルは配りません。</>}>
            <input className={`${input} font-mono text-[13px]`} value={form.outputDir} onChange={(e) => set({ outputDir: e.target.value })} placeholder="dist" autoComplete="off" spellCheck={false} />
          </Field>}
        </div>
        {!form.ssr && <label className="mt-4 flex cursor-pointer items-start gap-2">
          <input type="checkbox" className="mt-1" checked={form.spa} onChange={(e) => set({ spa: e.target.checked })} />
          <span>
            <span className="flex items-center gap-1.5 text-ink">
              ファイルがないパスに index.html を返す（SPA）
              <InfoTip label="SPA">
                React Router などで画面側がルーティングするサイト向けです。拡張子のあるパス（<code>/assets/x.js</code> など）には返さず、404 にします。付けないときは、<code>404.html</code> があればそれを返します。
              </InfoTip>
            </span>
            <span className="block text-xs text-muted">Astro や Next.js の静的書き出しのように、ページごとに HTML があるサイトでは外してください。</span>
          </span>
        </label>}
      </fieldset>

      <VariableEditor form={form} secrets={secrets} envError={err("env")} secretsError={err("secrets")} onChange={set} />
      {form.ssr && <ConnectionPicker value={form} queuesEnabled={opt.queuesEnabled} onChange={set} />}
      <ApiEditor form={form} apis={apis} error={err("apis")} onChange={set} />
    </ResourceEditor>
  );
}

/** 静的なサイトか、サーバー（SSR）か */
function ModeEditor({ form, opt, onChange }: { form: WebAppForm; opt: GetHostingOptionsResponse; onChange: (p: Partial<WebAppForm>) => void }) {
  const modes = [
    { ssr: false, label: "静的なサイト", note: "ビルドしたファイルをそのまま配る。React・Vue・Astro など" },
    { ssr: true, label: "サーバー（SSR）", note: "ビルドしたものを Node.js で動かす。Next.js・Nuxt・SvelteKit など" },
  ];
  return (
    <fieldset>
      <Legend info={<>リクエストごとに HTML を作る、サーバーの側で API を持つ、といったサイトは「サーバー」にしてください。リクエストがしばらくないと 0 台になり、次のリクエストで起きます（数秒待ちます）。1 台で動くので、ファイルやメモリに残したものは、止まると消えます。</>}>動かし方</Legend>
      <div className="flex flex-wrap gap-2">
        {modes.map((m) => (
          <label key={m.label} className={`cursor-pointer rounded border px-3 py-2 has-focus-visible:outline-2 ${form.ssr === m.ssr ? "border-accent bg-accent-soft" : "border-line-strong hover:bg-surface-2"}`}>
            <input type="radio" name="webapp-mode" className="sr-only" checked={form.ssr === m.ssr} onChange={() => onChange({ ssr: m.ssr })} />
            <span className="block font-medium text-ink">{m.label}</span>
            <span className="block text-xs text-muted">{m.note}</span>
          </label>
        ))}
      </div>
      {form.ssr && (
        <div className="mt-4 grid gap-4 sm:grid-cols-2">
          <Field label="大きさ" hint="1 つのブランチにつき 1 台。動いているあいだだけ、この環境の枠を使います">
            <select className={input} value={form.instanceType} onChange={(e) => onChange({ instanceType: e.target.value })}>
              {opt.instanceTypes
                .filter((t) => opt.serverTypes.includes(t.name) || t.name === form.instanceType)
                .map((t) => (
                  <option key={t.name} value={t.name}>
                    {t.name}（{formatCpu(num(t.cpuMillis))} / {formatBytes(num(t.memory))}）
                  </option>
                ))}
            </select>
          </Field>
          <Field label="起動のコマンド" hint="空なら自動" info={<>Next.js の standalone、Nuxt などの <code>.output</code>、<code>package.json</code> の <code>start</code> から決めます。自分のサーバーなら、環境変数 <code>PORT</code> のポートで HTTP を待ち受けてください。</>}>
            <input className={`${input} font-mono text-[13px]`} value={form.startCommand} onChange={(e) => onChange({ startCommand: e.target.value })} placeholder="node server.js" autoComplete="off" spellCheck={false} />
          </Field>
        </div>
      )}
    </fieldset>
  );
}

/** 選択肢。一覧にないもの（消された）も、選んだまま見えるように残す */
function Options({ names, selected }: { names: string[]; selected: string }) {
  return (
    <>
      {names.map((n) => (
        <option key={n} value={n}>
          {n}
        </option>
      ))}
      {selected !== "" && !names.includes(selected) && <option value={selected}>{selected}（見つかりません）</option>}
    </>
  );
}

type Part = { form: WebAppForm; error?: string; onChange: (p: Partial<WebAppForm>) => void };

const replaceAt = <T,>(list: T[], i: number, patch: Partial<T>) => list.map((x, j) => (j === i ? { ...x, ...patch } : x));
const removeAt = <T,>(list: T[], i: number) => list.filter((_, j) => j !== i);

function BranchEditor({ form, error, suffix, onChange }: Part & { suffix: { private: string; public: string } }) {
  return (
    <fieldset>
      <Legend
        info={
          <>
            ブランチごとに別の URL で配ります。「自分だけ」は Cloudflare Access のログインが要ります。「公開」にすると、ログインなしの URL がもう 1 つ増え、だれでも見られます。公開をやめると、その URL は使えなくなります。
          </>
        }
      >
        ブランチと公開
      </Legend>
      <ul className="space-y-2">
        {form.branches.map((b, i) => {
          const update = (patch: Partial<WebAppForm["branches"][number]>) => onChange({ branches: replaceAt(form.branches, i, patch) });
          return (
            <li key={i} className="space-y-2 rounded border border-line px-3 py-3">
              <div className="flex flex-wrap items-center gap-3">
                <input className={`${input} max-w-[16rem] font-mono text-[13px]`} aria-label="ブランチの名前" placeholder="main" value={b.name} onChange={(e) => update({ name: e.target.value })} spellCheck={false} />
                <div role="radiogroup" aria-label={`${b.name || "このブランチ"} を見られる人`} className="flex gap-2">
                  {[false, true].map((p) => (
                    <label key={String(p)} className={`cursor-pointer rounded border px-3 py-1 has-focus-visible:outline-2 ${b.public === p ? "border-accent bg-accent-soft font-medium text-ink" : "border-line-strong text-ink-2 hover:bg-surface-2"}`}>
                      <input type="radio" name={`visibility-${i}`} className="sr-only" checked={b.public === p} onChange={() => update({ public: p })} />
                      {p ? "公開（だれでも）" : "自分だけ"}
                    </label>
                  ))}
                </div>
                <label className="inline-flex cursor-pointer items-center gap-2 text-ink">
                  <input type="checkbox" checked={b.autoBuild} onChange={(e) => update({ autoBuild: e.target.checked })} />
                  push のたびにビルド
                </label>
                {form.branches.length > 1 && (
                  <button type="button" className={`${btn} ml-auto`} aria-label={`${b.name || "この行"} を外す`} onClick={() => onChange({ branches: removeAt(form.branches, i) })}>
                    外す
                  </button>
                )}
              </div>
              <p className="text-xs break-all text-muted">
                <Mono>https://{webAppHosts(form.name, b, suffix).at(-1)}</Mono>
                {b.public ? "（ログインなしで、だれでも見られます）" : "（ログインが要ります）"}
              </p>
            </li>
          );
        })}
      </ul>
      {form.branches.length < MAX_BRANCHES && (
        <button type="button" className={`${btn} mt-2`} onClick={() => onChange({ branches: [...form.branches, { name: "", public: false, autoBuild: true }] })}>
          ブランチを足す
        </button>
      )}
      {error && <p className="mt-1 text-xs text-bad">{error}</p>}
    </fieldset>
  );
}

function VariableEditor({ form, secrets, envError, secretsError, onChange }: Omit<Part, "error"> & { secrets: string[]; envError?: string; secretsError?: string }) {
  return (
    <fieldset>
      <Legend info={<>ビルドのコマンドに渡す値です。SSR なら、動いているサーバーにも同じ値が渡ります。静的なサイトでは、画面が動くときには渡りません。Vite なら <code>VITE_</code>、Next.js なら <code>NEXT_PUBLIC_</code> で始まる名前が、ファイルに埋め込まれます。</>}>環境変数</Legend>
      <div className="space-y-2">
        {form.env.map((e, i) => (
          <div key={`env-${i}`} className="flex gap-2">
            <input className={`${input} font-mono text-[13px]`} aria-label="名前" placeholder="VITE_TITLE" value={e.name} onChange={(ev) => onChange({ env: replaceAt(form.env, i, { name: ev.target.value }) })} spellCheck={false} />
            <input className={`${input} font-mono text-[13px]`} aria-label="値" placeholder="値" value={e.value} onChange={(ev) => onChange({ env: replaceAt(form.env, i, { value: ev.target.value }) })} spellCheck={false} />
            <button type="button" className={`${btn} shrink-0`} aria-label={`${e.name || "この行"} を消す`} onClick={() => onChange({ env: removeAt(form.env, i) })}>
              消す
            </button>
          </div>
        ))}
        {form.secrets.map((s, i) => (
          <div key={`secret-${i}`} className="flex gap-2">
            <input className={`${input} font-mono text-[13px]`} aria-label="環境変数の名前" placeholder="CMS_TOKEN" value={s.name} onChange={(ev) => onChange({ secrets: replaceAt(form.secrets, i, { name: ev.target.value }) })} spellCheck={false} />
            <select className={input} aria-label="シークレット" value={s.secret} onChange={(ev) => onChange({ secrets: replaceAt(form.secrets, i, { secret: ev.target.value }) })}>
              <option value="">シークレットを選ぶ</option>
              <Options names={secrets} selected={s.secret} />
            </select>
            <button type="button" className={`${btn} shrink-0`} aria-label={`${s.name || "この行"} を外す`} onClick={() => onChange({ secrets: removeAt(form.secrets, i) })}>
              外す
            </button>
          </div>
        ))}
      </div>
      <div className="mt-2 flex flex-wrap gap-2">
        <button type="button" className={btn} onClick={() => onChange({ env: [...form.env, { name: "", value: "" }] })}>
          環境変数を足す
        </button>
        <button type="button" className={btn} onClick={() => onChange({ secrets: [...form.secrets, { name: "", secret: "" }] })}>
          シークレットを足す
        </button>
      </div>
      {(envError ?? secretsError) && <p className="mt-1 text-xs text-bad">{envError ?? secretsError}</p>}
      {form.secrets.length > 0 && (
        <p role="status" className="mt-2 rounded border border-line bg-surface-2 px-3 py-2 text-warn">
          シークレットの値も、ビルドがファイルに埋め込むと、サイトを見られる人が読めます。ビルドの途中だけで使う値（記事を取ってくるトークンなど）に限ってください。ログにも出さないでください。
        </p>
      )}
    </fieldset>
  );
}

function ApiEditor({ form, apis, error, onChange }: Part & { apis: string[] }) {
  return (
    <fieldset>
      <Legend
        info={
          <>
            同じホスト名のパスを、API Gateway の API に渡します。画面から <code>/api/…</code> で呼べ、CORS の設定は要りません。パスはそのまま API に届きます。公開したブランチからは、API Gateway の認証（API キー）がそのまま効きます。
          </>
        }
      >
        API に渡すパス
      </Legend>
      <div className="space-y-2">
        {form.apis.map((a, i) => (
          <div key={i} className="flex gap-2">
            <input className={`${input} font-mono text-[13px]`} aria-label="パス" placeholder="/api" value={a.path} onChange={(e) => onChange({ apis: replaceAt(form.apis, i, { path: e.target.value }) })} spellCheck={false} />
            <select className={input} aria-label="渡し先の API" value={a.api} onChange={(e) => onChange({ apis: replaceAt(form.apis, i, { api: e.target.value }) })}>
              <option value="">API を選ぶ</option>
              <Options names={apis} selected={a.api} />
            </select>
            <button type="button" className={`${btn} shrink-0`} aria-label={`${a.path || "この行"} を外す`} onClick={() => onChange({ apis: removeAt(form.apis, i) })}>
              外す
            </button>
          </div>
        ))}
      </div>
      <button type="button" className={`${btn} mt-2`} onClick={() => onChange({ apis: [...form.apis, { path: "/api", api: apis[0] ?? "" }] })}>
        API を足す
      </button>
      {error ? (
        <p className="mt-1 text-xs text-bad">{error}</p>
      ) : (
        apis.length === 0 && (
          <p className="mt-1 text-xs text-muted">
            まだ API がありません。サーバーの処理が要るなら、<Link to="/functions" className="text-accent hover:underline">関数</Link>と <Link to="/apis" className="text-accent hover:underline">API</Link> を先に作ってください。
          </p>
        )
      )}
    </fieldset>
  );
}
