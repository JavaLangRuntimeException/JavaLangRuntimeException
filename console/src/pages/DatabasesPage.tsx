import { useState } from "react";
import { useDatabaseMutations, useDatabases, useHostingOptions } from "@/api/console";
import { confirmAction } from "@/components/Confirm";
import { describeMutationError } from "@/api/errors";
import type { Database } from "@/api/gen/taramanji/cloud/v1/console_pb";
import { btn, btnDanger, btnPrimary, Field, input, Status } from "@/components/Form";
import { EmptyState, Mono, PageHeader, Panel, Skeleton } from "@/components/Page";
import { QueryError } from "@/components/QueryError";
import { databaseStatus, engineLabel } from "@/lib/hosting";
import { DeployHistory } from "@/components/Deploy";
import { Snapshots } from "@/pages/Snapshots";
import { StoreDisabled } from "@/pages/FunctionsPage";

type Engine = "postgres" | "redis";

const pages = {
  postgres: {
    title: "RDS",
    description: "PostgreSQL のデータベースです。共有の PostgreSQL から、専用のデータベースとユーザーを切り出します。サイズは選ばず、使った分だけ使います。",
    create: "データベースを作る",
    list: "データベース",
    empty: "まだデータベースがありません",
  },
  redis: {
    title: "ElastiCache",
    description: "Redis です。キャッシュや、消えてもよい値を置きます。共有の Redis の中で、自分の接頭辞（<名前>:）のキーだけを使えます。",
    create: "Redis を作る",
    list: "Redis",
    empty: "まだ Redis がありません",
  },
} as const;

/** エンジンごとに 1 画面。読めない YAML（エンジンが分からない）は、RDS の画面に出す */
export function DatabasesPage({ engine }: { engine: Engine }) {
  const page = pages[engine];
  const options = useHostingOptions();
  const enabled = options.data?.storeEnabled === true;
  const databases = useDatabases(enabled);
  const [creating, setCreating] = useState(false);
  const [open, setOpen] = useState<string | null>(null);
  const opt = options.data;
  const list = databases.data?.databases.filter((d) => (d.engine === "redis" ? "redis" : "postgres") === engine) ?? [];
  const current = list.find((d) => d.name === open);

  return (
    <>
      <PageHeader
        title={page.title}
        description={page.description}
        actions={
          enabled &&
          !creating &&
          !current && (
            <button type="button" className={btnPrimary} onClick={() => setCreating(true)}>
              {page.create}
            </button>
          )
        }
      />
      {options.isPending ? (
        <Skeleton className="h-40" />
      ) : options.isError ? (
        <QueryError error={options.error} onRetry={() => void options.refetch()} />
      ) : !opt?.storeEnabled ? (
        <StoreDisabled repository={opt?.repository ?? ""} />
      ) : current ? (
        <Detail db={current} onClose={() => setOpen(null)} />
      ) : (
        <div className="space-y-4">
          {!opt.databasesEnabled && (
            <p role="status" className="rounded-md border border-line bg-surface px-4 py-3 text-warn">
              この環境では、共有の {engineLabel(engine)} が動いていません。定義（YAML）は作れますが、使えるようにはなりません。
            </p>
          )}
          {creating && <Create engine={engine} onClose={() => setCreating(false)} />}
          <Panel title={page.list}>
            {databases.isPending ? (
              <div className="p-4">
                <Skeleton className="h-24" />
              </div>
            ) : databases.isError ? (
              <div className="p-4">
                <QueryError error={databases.error} onRetry={() => void databases.refetch()} />
              </div>
            ) : list.length === 0 ? (
              <EmptyState title={page.empty}>作ったあと、関数の「つなぐ」で選ぶと、接続先が環境変数として関数に入ります。</EmptyState>
            ) : (
              <div className="overflow-x-auto">
                <table className="w-full min-w-[460px] text-left">
                  <thead className="border-b border-line bg-surface-2 text-[13px] text-ink-2">
                    <tr>
                      <th className="px-4 py-2 font-semibold">名前</th>
                      <th className="px-4 py-2 font-semibold">状態</th>
                      <th className="px-4 py-2 font-semibold">つないでいる関数</th>
                    </tr>
                  </thead>
                  <tbody className="divide-y divide-line [&>tr:hover]:bg-surface-2">
                    {list.map((d) => {
                      const st = databaseStatus({ ...d, problem: d.source?.problem ?? "" });
                      return (
                        <tr key={d.name}>
                          <td className="px-4 py-2.5">
                            <button type="button" className="font-medium text-accent hover:underline" onClick={() => setOpen(d.name)}>
                              {d.name}
                            </button>
                          </td>
                          <td className="px-4 py-2.5">
                            <Status level={st.level} label={st.label} />
                          </td>
                          <td className="px-4 py-2.5">{d.functions.length > 0 ? <Mono>{d.functions.join(", ")}</Mono> : <span className="text-muted">なし</span>}</td>
                        </tr>
                      );
                    })}
                  </tbody>
                </table>
              </div>
            )}
          </Panel>
        </div>
      )}
    </>
  );
}

function Create({ engine, onClose }: { engine: Engine; onClose: () => void }) {
  const [name, setName] = useState("");
  const { create } = useDatabaseMutations();
  return (
    <Panel title={pages[engine].create}>
      <form
        className="space-y-4 px-4 py-4"
        onSubmit={(e) => {
          e.preventDefault();
          create.mutate({ name: name.trim(), engine }, { onSuccess: onClose });
        }}
      >
        <div className="max-w-sm">
          <Field label="名前" hint="英小文字で始め、英小文字・数字・ハイフンで 40 文字まで。あとから変えられません" info={<>データベースの名前です。関数につなぐと、環境変数 <code>DB_&lt;名前&gt;_URL</code> などになります（ハイフンは <code>_</code>、英字は大文字）。PostgreSQL のデータベース名とユーザー名は、ハイフンを <code>_</code> にしたものです。</>}>
            <input className={input} value={name} onChange={(e) => setName(e.target.value)} placeholder="main" autoComplete="off" spellCheck={false} />
          </Field>
        </div>
        {create.isError && (
          <p role="alert" className="text-bad">
            {describeMutationError(create.error)}
          </p>
        )}
        <div className="flex gap-3">
          <button type="submit" className={btnPrimary} disabled={create.isPending || name.trim() === ""}>
            {create.isPending ? "作成中…" : "作る"}
          </button>
          <button type="button" className={btn} onClick={onClose}>
            やめる
          </button>
        </div>
      </form>
    </Panel>
  );
}

function Detail({ db, onClose }: { db: Database; onClose: () => void }) {
  const { remove } = useDatabaseMutations();
  const st = databaseStatus({ ...db, problem: db.source?.problem ?? "" });
  return (
    <div className="space-y-4">
      <Panel
        title={db.name}
        aside={
          <button type="button" className="text-accent hover:underline" onClick={onClose}>
            一覧に戻る
          </button>
        }
      >
        <dl className="grid gap-x-8 gap-y-3 px-4 py-4 sm:grid-cols-[auto_1fr]">
          <dt className="text-muted">エンジン</dt>
          <dd>{db.engine ? engineLabel(db.engine) : "—"}</dd>
          <dt className="text-muted">状態</dt>
          <dd>
            <Status level={st.level} label={st.label} />
            {st.detail && <p className="mt-1 break-all text-bad">{st.detail}</p>}
          </dd>
          <dt className="text-muted">つないでいる関数</dt>
          <dd>{db.functions.length > 0 ? <Mono>{db.functions.join(", ")}</Mono> : "なし"}</dd>
          <dt className="text-muted">YAML</dt>
          <dd>
            <a href={db.source?.url} target="_blank" rel="noreferrer" className="text-accent hover:underline">
              GitHub で見る
            </a>
          </dd>
        </dl>
      </Panel>

      <Panel title="つなぎ方">
        <div className="space-y-2 px-4 py-3 text-ink-2">
          <p>関数の編集画面の「つなぐ」でこのデータベースを選ぶと、次の環境変数が関数に入ります。値（パスワードを含む）は、画面にも git にも出ません。</p>
          <ul className="grid gap-1 font-mono text-[13px] text-ink sm:grid-cols-2">
            {db.envNames.map((n) => (
              <li key={n}>{n}</li>
            ))}
          </ul>
          {db.engine === "redis" && <p>Redis は共有なので、キーは必ず PREFIX（{db.name}:）で始めてください。ほかの接頭辞のキーは読み書きできません。</p>}
        </div>
      </Panel>

      {db.engine === "postgres" && <Snapshots database={db.name} />}

      <DeployHistory kind="databases" name={db.name} revision={db.source?.revision} />

      <Panel title="データベースを消す">
        <div className="flex flex-wrap items-center gap-3 px-4 py-3">
          <p className="text-ink-2">どの関数にもつながれていないときだけ消せます。ログインを止めるだけで、中身は残ります（同じ名前で作り直すと、また使えます）。</p>
          <button
            type="button"
            className={`${btnDanger} ml-auto`}
            disabled={remove.isPending}
            onClick={async () => (await confirmAction(`データベース ${db.name} を消します。`)) && remove.mutate({ name: db.name, revision: db.source?.revision ?? "" }, { onSuccess: onClose })}
          >
            消す
          </button>
          {remove.isError && (
            <p role="alert" className="w-full text-bad">
              {describeMutationError(remove.error)}
            </p>
          )}
        </div>
      </Panel>
    </div>
  );
}
