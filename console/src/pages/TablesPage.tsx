import { useState } from "react";
import { consoleApi, useHostingOptions, useTableItems, useTableMutations, useTables } from "@/api/console";
import { describeMutationError } from "@/api/errors";
import type { Table } from "@/api/gen/taramanji/cloud/v1/console_pb";
import { confirmAction } from "@/components/Confirm";
import { DeployBadge, DeployHistory } from "@/components/Deploy";
import { btn, btnDanger, btnPrimary, Field, input, Legend, Status } from "@/components/Form";
import { EmptyState, PageHeader, Panel, Skeleton } from "@/components/Page";
import { QueryError } from "@/components/QueryError";
import { ResourceEditor } from "@/components/ResourceEditor";
import { num } from "@/lib/capacity";
import { formatBytes } from "@/lib/format";
import { columnsOf, emptyIndex, emptyTableForm, keyOfItem, keyTypes, MAX_INDEXES, searchRequest, tableFormErrors, tableFormOf, tableSpecOf, valueText, type Item, type KeyForm, type TableForm } from "@/lib/table";
import { StoreDisabled } from "@/pages/FunctionsPage";

export function CoreDisabled() {
  return (
    <p role="status" className="rounded-md border border-line bg-surface px-4 py-3 text-warn">
      この環境ではロールとテーブルを使えません（cloud-core が動いていません）。
    </p>
  );
}

export function TablesPage() {
  const options = useHostingOptions();
  const enabled = options.data?.coreEnabled === true;
  const tables = useTables(enabled);
  // undefined = 一覧、null = 新しく作る、文字列 = その名前のテーブル
  const [open, setOpen] = useState<string | null | undefined>(undefined);
  const current = tables.data?.tables.find((t) => t.spec?.name === open);
  const close = () => setOpen(undefined);
  return (
    <>
      <PageHeader
        title="DynamoDB"
        description="キーで引くデータベースです。列を決めずに項目を置けます。関数にロールを付けると、AWS の SDK がそのまま使えます。"
        actions={
          enabled &&
          open === undefined && (
            <button type="button" className={btnPrimary} onClick={() => setOpen(null)}>
              テーブルを作る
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
        <Editor table={null} onClose={close} />
      ) : current ? (
        <Detail key={open} table={current} onClose={close} />
      ) : (
        <Panel title="テーブル">
          {tables.isPending ? (
            <div className="p-4">
              <Skeleton className="h-24" />
            </div>
          ) : tables.isError ? (
            <div className="p-4">
              <QueryError error={tables.error} onRetry={() => void tables.refetch()} />
            </div>
          ) : tables.data.tables.length === 0 ? (
            <EmptyState title="まだテーブルがありません">キー（例: id）を決めて作ります。ほかの属性は、項目ごとに自由に置けます。</EmptyState>
          ) : (
            <List tables={tables.data.tables} maxBytes={num(tables.data.maxBytes)} onOpen={setOpen} />
          )}
        </Panel>
      )}
    </>
  );
}

function keyText(t: Table): string {
  return [t.spec?.partitionKey, t.spec?.sortKey].flatMap((k) => (k ? [`${k.name}（${keyTypes.find((x) => x.id === k.type)?.label ?? k.type}）`] : [])).join(" + ");
}

function List({ tables, maxBytes, onOpen }: { tables: Table[]; maxBytes: number; onOpen: (name: string) => void }) {
  return (
    <div className="overflow-x-auto">
      <table className="w-full min-w-[640px] text-left">
        <thead className="border-b border-line bg-surface-2 text-[13px] text-ink-2">
          <tr>
            <th className="px-4 py-2 font-semibold">名前</th>
            <th className="px-4 py-2 font-semibold">キー</th>
            <th className="px-4 py-2 text-right font-semibold">項目</th>
            <th className="px-4 py-2 text-right font-semibold">大きさ</th>
            <th className="px-4 py-2 font-semibold">デプロイ</th>
          </tr>
        </thead>
        <tbody className="divide-y divide-line [&>tr:hover]:bg-surface-2">
          {tables.map((t) => (
            <tr key={t.spec?.name}>
              <td className="px-4 py-2.5">
                <button type="button" className="font-medium text-accent hover:underline" onClick={() => onOpen(t.spec?.name ?? "")}>
                  {t.spec?.name}
                </button>
              </td>
              <td className="px-4 py-2.5 text-ink-2">{t.source?.problem ? <Status level="bad" label="YAML に問題" /> : keyText(t)}</td>
              <td className="px-4 py-2.5 text-right tabular-nums">{t.statsReady ? num(t.items).toLocaleString() : "—"}</td>
              <td className="px-4 py-2.5 text-right tabular-nums">{t.statsReady ? formatBytes(num(t.bytes)) : "—"}</td>
              <td className="px-4 py-2.5">
                <DeployBadge kind="tables" name={t.spec?.name ?? ""} revision={t.source?.revision} />
              </td>
            </tr>
          ))}
        </tbody>
      </table>
      <p className="border-t border-line px-4 py-2 text-xs text-muted">1 つのテーブルに {formatBytes(maxBytes)} まで置けます。</p>
    </div>
  );
}

function Detail({ table, onClose }: { table: Table; onClose: () => void }) {
  const [editing, setEditing] = useState(table.source?.problem !== "");
  const name = table.spec?.name ?? "";
  const { purge } = useTableMutations();
  if (editing) {
    return <Editor table={table} onClose={() => (table.source?.problem ? onClose() : setEditing(false))} onDeleted={onClose} />;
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
          <dl className="grid gap-x-8 gap-y-3 sm:grid-cols-[auto_1fr]">
            <dt className="text-muted">キー</dt>
            <dd>{keyText(table)}</dd>
            {(table.spec?.indexes.length ?? 0) > 0 && (
              <>
                <dt className="text-muted">索引</dt>
                <dd>{table.spec?.indexes.map((i) => `${i.name}（${[i.partitionKey?.name, i.sortKey?.name].filter(Boolean).join(" + ")}）`).join("・")}</dd>
              </>
            )}
            <dt className="text-muted">自動で消す</dt>
            <dd>{table.spec?.ttlAttribute ? `${table.spec.ttlAttribute} の時刻（UNIX 秒）を過ぎた項目を消します（1 分ほど遅れます）` : "しない"}</dd>
            <dt className="text-muted">今</dt>
            <dd>{table.statsReady ? `${num(table.items).toLocaleString()} 項目・${formatBytes(num(table.bytes))}` : "数を読めませんでした"}</dd>
          </dl>
          <div className="flex flex-wrap gap-3">
            <button type="button" className={btn} onClick={() => setEditing(true)}>
              設定を変える
            </button>
            <button
              type="button"
              className={btnDanger}
              disabled={purge.isPending || (table.statsReady && num(table.items) === 0)}
              onClick={async () => (await confirmAction(`テーブル ${name} の項目を全部消します。元に戻せません。`, { action: "全部消す" })) && purge.mutate({ name })}
            >
              項目を全部消す
            </button>
          </div>
          {purge.isError && (
            <p role="alert" className="text-bad">
              {describeMutationError(purge.error)}
            </p>
          )}
        </div>
      </Panel>
      <Items table={table} />
      <DeployHistory kind="tables" name={name} revision={table.source?.revision} />
    </div>
  );
}

function Items({ table }: { table: Table }) {
  const form = table.spec ? tableFormOf(table.spec) : emptyTableForm();
  const name = form.name;
  const [index, setIndex] = useState("");
  const [value, setValue] = useState("");
  const [sortFrom, setSortFrom] = useState("");
  const [search, setSearch] = useState({ index: "", value: "", sortFrom: "" });
  // 前のページに戻るための、読み始めの場所。最後が今のページ
  const [starts, setStarts] = useState<(Item | undefined)[]>([undefined]);
  const [editing, setEditing] = useState<Item | null | undefined>(undefined);
  const keysFor = (i: string) => {
    const at = form.indexes.find((x) => x.name === i);
    return at ? { partition: at.partition, sort: at.sort, index: i } : { partition: form.partition, sort: form.sort };
  };
  const keys = keysFor(index);
  const items = useTableItems(name, searchRequest(keysFor(search.index), search.value, search.sortFrom, starts.at(-1)));
  const { run } = useTableMutations();
  const primary = [form.partition.name, form.sort.name].filter((k) => k !== "");
  const list = items.data?.items ?? [];
  const columns = columnsOf(list, primary);
  return (
    <Panel
      title="項目"
      aside={
        <button type="button" className="text-accent hover:underline" onClick={() => setEditing(null)}>
          項目を足す
        </button>
      }
    >
      {editing !== undefined && <ItemEditor key={editing === null ? "new" : JSON.stringify(keyOfItem(editing, primary))} table={form} item={editing} onClose={() => setEditing(undefined)} />}
      <form
        className="flex flex-wrap items-end gap-3 border-b border-line px-4 py-3"
        onSubmit={(e) => {
          e.preventDefault();
          setStarts([undefined]);
          setSearch({ index, value: value.trim(), sortFrom: sortFrom.trim() });
        }}
      >
        {form.indexes.length > 0 && (
          <Field label="引き方">
            <select className={input} value={index} onChange={(e) => setIndex(e.target.value)}>
              <option value="">テーブルのキー</option>
              {form.indexes.map((i) => (
                <option key={i.name} value={i.name}>
                  索引 {i.name}
                </option>
              ))}
            </select>
          </Field>
        )}
        <Field label={`${keys.partition.name} の値`}>
          <input className={input} value={value} onChange={(e) => setValue(e.target.value)} placeholder="空なら全部" autoComplete="off" spellCheck={false} />
        </Field>
        {keys.sort.name !== "" && (
          <Field label={`${keys.sort.name} の${keys.sort.type === "N" ? "下限" : "始まり"}`}>
            <input className={input} value={sortFrom} onChange={(e) => setSortFrom(e.target.value)} placeholder="なくてもよい" autoComplete="off" spellCheck={false} />
          </Field>
        )}
        <button type="submit" className={btn}>
          調べる
        </button>
      </form>
      {run.isError && (
        <p role="alert" className="border-b border-line px-4 py-2 text-bad">
          {describeMutationError(run.error)}
        </p>
      )}
      {items.isPending ? (
        <div className="p-4">
          <Skeleton className="h-24" />
        </div>
      ) : items.isError ? (
        <div className="p-4">
          <QueryError error={items.error} onRetry={() => void items.refetch()} />
        </div>
      ) : list.length === 0 ? (
        <p className="px-4 py-3 text-muted">{starts.length > 1 || items.data.next ? "このページにはありません" : "ありません"}</p>
      ) : (
        <div className="overflow-x-auto">
          <table className="w-full text-left">
            <thead className="border-b border-line bg-surface-2 text-[13px] text-ink-2">
              <tr>
                {columns.map((c) => (
                  <th key={c} className="px-4 py-2 font-semibold whitespace-nowrap">
                    {c}
                  </th>
                ))}
                <th className="sticky right-0 bg-surface-2 px-2 py-2">
                  <span className="sr-only">操作</span>
                </th>
              </tr>
            </thead>
            <tbody className="divide-y divide-line">
              {list.map((item) => {
                const key = keyOfItem(item, primary);
                const label = primary.map((k) => valueText(item[k])).join(" / ");
                return (
                  <tr key={JSON.stringify(key)}>
                    {columns.map((c, i) => (
                      <td key={c} className="max-w-[16rem] truncate px-4 py-2 font-mono text-[13px]">
                        {i === 0 ? (
                          <button type="button" className="max-w-full truncate text-accent hover:underline pointer-coarse:min-h-[44px]" onClick={() => setEditing(item)}>
                            {valueText(item[c])}
                          </button>
                        ) : (
                          valueText(item[c])
                        )}
                      </td>
                    ))}
                    <td className="sticky right-0 bg-surface px-2 py-1 text-right">
                      <button
                        type="button"
                        className="rounded px-2 py-1 whitespace-nowrap text-bad hover:bg-surface-2 pointer-coarse:min-h-[44px] pointer-coarse:min-w-[44px]"
                        aria-label={`${label} を消す`}
                        disabled={run.isPending}
                        onClick={async () => (await confirmAction(`項目 ${label} を消します。元に戻せません。`)) && run.mutate({ name, operation: "DeleteItem", body: JSON.stringify({ Key: key }) })}
                      >
                        消す
                      </button>
                    </td>
                  </tr>
                );
              })}
            </tbody>
          </table>
        </div>
      )}
      {(starts.length > 1 || items.data?.next) && (
        <div className="flex gap-3 border-t border-line px-4 py-3">
          <button type="button" className={btn} disabled={starts.length === 1} onClick={() => setStarts(starts.slice(0, -1))}>
            前へ
          </button>
          <button type="button" className={btn} disabled={!items.data?.next} onClick={() => setStarts([...starts, items.data?.next])}>
            次へ
          </button>
        </div>
      )}
    </Panel>
  );
}

function ItemEditor({ table, item, onClose }: { table: TableForm; item: Item | null; onClose: () => void }) {
  const sample: Item = { [table.partition.name]: { [table.partition.type]: "" }, ...(table.sort.name ? { [table.sort.name]: { [table.sort.type]: "" } } : {}) };
  const [text, setText] = useState(JSON.stringify(item ?? sample, null, 2));
  const [problem, setProblem] = useState("");
  const { run } = useTableMutations();
  const save = () => {
    let next: Item;
    try {
      next = JSON.parse(text) as Item;
    } catch {
      setProblem("JSON として読めません");
      return;
    }
    setProblem("");
    const p = table.partition.name;
    run.mutate(
      {
        name: table.name,
        operation: "PutItem",
        // 新しく足すときは、同じキーの項目を黙って上書きしない
        body: JSON.stringify({ Item: next, ...(item === null ? { ConditionExpression: "attribute_not_exists(#p)", ExpressionAttributeNames: { "#p": p } } : {}) }),
      },
      { onSuccess: onClose },
    );
  };
  return (
    <div className="space-y-3 border-b border-line px-4 py-4">
      <Field
        label={item ? "項目（DynamoDB の JSON）" : "足す項目（DynamoDB の JSON）"}
        hint="キーを変えて保存すると、別の項目になります（前の項目は残ります）"
        info={
          <>
            値には型を付けます。文字列は <code>{'{"S":"a"}'}</code>、数は <code>{'{"N":"1"}'}</code>、真偽は <code>{'{"BOOL":true}'}</code>、入れ子は <code>{'{"M":{…}}'}</code>・<code>{'{"L":[…]}'}</code> です。
          </>
        }
      >
        <textarea className={`${input} h-56 font-mono text-[13px] leading-5`} value={text} spellCheck={false} onChange={(e) => setText(e.target.value)} />
      </Field>
      {(problem !== "" || run.isError) && (
        <p role="alert" className="text-bad">
          {problem || describeMutationError(run.error)}
        </p>
      )}
      <div className="flex gap-3">
        <button type="button" className={btnPrimary} disabled={run.isPending} onClick={save}>
          {run.isPending ? "保存中…" : "保存する"}
        </button>
        <button type="button" className={btn} onClick={onClose}>
          やめる
        </button>
      </div>
    </div>
  );
}

function KeyInput({ label, value, onChange, disabled, placeholder }: { label: string; value: KeyForm; onChange: (k: KeyForm) => void; disabled?: boolean; placeholder?: string }) {
  return (
    <span className="flex min-w-0 gap-2">
      <input className={`${input} min-w-0`} aria-label={`${label}の名前`} value={value.name} disabled={disabled} placeholder={placeholder} onChange={(e) => onChange({ ...value, name: e.target.value })} autoComplete="off" spellCheck={false} />
      <select className={`${input} max-w-28 shrink-0`} aria-label={`${label}の型`} value={value.type} disabled={disabled} onChange={(e) => onChange({ ...value, type: e.target.value })}>
        {keyTypes.map((t) => (
          <option key={t.id} value={t.id}>
            {t.label}
          </option>
        ))}
      </select>
    </span>
  );
}

function Editor({ table, onClose, onDeleted = onClose }: { table: Table | null; onClose: () => void; onDeleted?: () => void }) {
  const isNew = table === null;
  const [form, setForm] = useState<TableForm>(() => (table?.spec && !table.source?.problem ? tableFormOf(table.spec) : { ...emptyTableForm(), name: table?.spec?.name ?? "" }));
  const [showErrors, setShowErrors] = useState(false);
  const { apply, remove } = useTableMutations();
  const errors = tableFormErrors(form);
  const err = (k: keyof TableForm) => (showErrors ? errors[k] : undefined);
  const set = (patch: Partial<TableForm>) => setForm((f) => ({ ...f, ...patch }));
  const setIndex = (i: number, patch: Partial<TableForm["indexes"][number]>) => set({ indexes: form.indexes.map((x, j) => (j === i ? { ...x, ...patch } : x)) });
  // 項目があるテーブルのキーは変えられない（数を読めないときは、API が確かめる）
  const keyLocked = !isNew && num(table.items) > 0;
  return (
    <ResourceEditor
      title={isNew ? "テーブルを作る" : (table.spec?.name ?? "")}
      source={table?.source ?? null}
      yamlLabel="Kubernetes の YAML（Table）"
      yamlHint="taramanji cloud の Table（CRD）です。決められた項目のほかは書けません。"
      formValid={() => {
        setShowErrors(true);
        return Object.keys(errors).length === 0;
      }}
      preview={async () => (await consoleApi.previewTable({ spec: tableSpecOf(form) })).yaml}
      onSave={(yaml) => apply.mutate({ spec: yaml === null ? tableSpecOf(form) : { name: form.name.trim() }, yaml: yaml ?? "", revision: table?.source?.revision ?? "" }, { onSuccess: onClose })}
      onDelete={async () => table?.spec && (await confirmAction(`テーブル ${table.spec.name} を消します。`)) && remove.mutate({ name: table.spec.name, revision: table.source?.revision ?? "" }, { onSuccess: onDeleted })}
      onClose={onClose}
      saving={apply.isPending || remove.isPending}
      error={apply.error ?? remove.error}
    >
      <Field label="名前" error={err("name")} hint="英小文字・数字・ハイフンで 3〜40 文字。あとから変えられません">
        <input className={`${input} max-w-sm`} value={form.name} disabled={!isNew} onChange={(e) => set({ name: e.target.value })} placeholder="orders" autoComplete="off" spellCheck={false} />
      </Field>
      <fieldset>
        <Legend info={<>項目を見分けるための属性です。パーティションキーだけなら、その値ごとに 1 項目。ソートキーも決めると、同じパーティションキーの中に何項目でも置けて、ソートキーの順に並びます（例: ユーザー ID + 注文の番号）。</>}>キー</Legend>
        <div className="grid gap-4 sm:grid-cols-2">
          <Field label="パーティションキー" error={err("partition")}>
            <KeyInput label="パーティションキー" value={form.partition} disabled={keyLocked} onChange={(partition) => set({ partition })} />
          </Field>
          <Field label="ソートキー（なくてもよい）" error={err("sort")}>
            <KeyInput label="ソートキー" value={form.sort} disabled={keyLocked} placeholder="なし" onChange={(sort) => set({ sort })} />
          </Field>
        </div>
        {keyLocked && <p className="mt-1 text-xs text-muted">項目があるので、キーは変えられません。</p>}
      </fieldset>
      <Field label="自動で消す時刻の属性（なくてもよい）" error={err("ttl")} hint="この属性に入れた時刻（UNIX 秒の数）を過ぎた項目を、自動で消します">
        <input className={`${input} max-w-sm`} value={form.ttl} onChange={(e) => set({ ttl: e.target.value })} placeholder="expires_at" autoComplete="off" spellCheck={false} />
      </Field>
      <fieldset>
        <Legend info={<>キーのほかの属性で引きたいときに足します（グローバルセカンダリインデックス）。その属性がない項目は、索引には出てきません。あとから足しても、今ある項目から作ります。</>}>索引</Legend>
        <ul className="space-y-2">
          {form.indexes.map((x, i) => (
            <li key={i} className="grid gap-2 rounded border border-line px-3 py-2 sm:grid-cols-[1fr_1fr_1fr_auto]">
              <input className={input} aria-label="索引の名前" placeholder="名前: by-status" value={x.name} onChange={(e) => setIndex(i, { name: e.target.value })} spellCheck={false} />
              <KeyInput label="索引のパーティションキー" placeholder="属性" value={x.partition} onChange={(partition) => setIndex(i, { partition })} />
              <KeyInput label="索引のソートキー" placeholder="並び順（なし）" value={x.sort} onChange={(sort) => setIndex(i, { sort })} />
              <button type="button" className={btn} aria-label={`索引 ${x.name || i + 1} を外す`} onClick={() => set({ indexes: form.indexes.filter((_, j) => j !== i) })}>
                外す
              </button>
            </li>
          ))}
        </ul>
        <button type="button" className={`${btn} mt-2`} disabled={form.indexes.length >= MAX_INDEXES} onClick={() => set({ indexes: [...form.indexes, emptyIndex()] })}>
          索引を足す
        </button>
        {err("indexes") && <p className="mt-1 text-xs text-bad">{err("indexes")}</p>}
      </fieldset>
    </ResourceEditor>
  );
}
