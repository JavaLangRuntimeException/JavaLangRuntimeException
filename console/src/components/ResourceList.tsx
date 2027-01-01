import type { ReactNode } from "react";
import { useHostingOptions } from "@/api/console";
import { DeployBadge } from "@/components/Deploy";
import { btnPrimary, Status } from "@/components/Form";
import { EmptyState, PageHeader, Panel, Skeleton } from "@/components/Page";
import { QueryError } from "@/components/QueryError";
import type { ResourceKind } from "@/lib/resources";
import { StoreDisabled } from "@/pages/FunctionsPage";
import { CoreDisabled } from "@/pages/TablesPage";

export type Source = { yaml: string; revision: string; formEditable: boolean; url: string; problem: string };
export type Resource<T> = { name: string; source?: Source; spec: T | null };

/** 定義が CRD 1 つのリソースの画面の外側。使えない環境の案内と、作るボタンを持つ */
export function ResourcePage({ title, description, create, listing, onCreate, children }: { title: string; description: string; create: string; listing: boolean; onCreate: () => void; children: ReactNode }) {
  const options = useHostingOptions();
  const enabled = options.data?.coreEnabled === true;
  return (
    <>
      <PageHeader
        title={title}
        description={description}
        actions={
          enabled &&
          options.data?.storeEnabled &&
          listing && (
            <button type="button" className={btnPrimary} onClick={onCreate}>
              {create}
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
      ) : (
        children
      )}
    </>
  );
}

type Query<T> = { data?: Resource<T>[]; isPending: boolean; isError: boolean; error: unknown; refetch: () => unknown };

/** 一覧の表。columns は、名前とデプロイのあいだに出す列 */
export function ResourceTable<T>({ kind, title, query, columns, empty, onOpen }: { kind: ResourceKind; title: string; query: Query<T>; columns: { label: string; cell: (r: { name: string; spec: T }) => ReactNode }[]; empty: { title: string; note: string }; onOpen: (name: string) => void }) {
  return (
    <Panel title={title}>
      {query.isPending ? (
        <div className="p-4">
          <Skeleton className="h-24" />
        </div>
      ) : query.isError ? (
        <div className="p-4">
          <QueryError error={query.error} onRetry={() => void query.refetch()} />
        </div>
      ) : !query.data?.length ? (
        <EmptyState title={empty.title}>{empty.note}</EmptyState>
      ) : (
        <div className="overflow-x-auto">
          <table className="w-full min-w-[640px] text-left">
            <thead className="border-b border-line bg-surface-2 text-[13px] text-ink-2">
              <tr>
                {["名前", ...columns.map((c) => c.label), "デプロイ"].map((h) => (
                  <th key={h} className="px-4 py-2 font-semibold whitespace-nowrap">
                    {h}
                  </th>
                ))}
              </tr>
            </thead>
            <tbody className="divide-y divide-line [&>tr:hover]:bg-surface-2">
              {query.data.map((r) => {
                const spec = r.spec;
                return (
                  <tr key={r.name}>
                    <td className="px-4 py-2.5">
                      <button type="button" className="font-medium text-accent hover:underline pointer-coarse:min-h-[44px]" onClick={() => onOpen(r.name)}>
                        {r.name}
                      </button>
                    </td>
                    {spec && !r.source?.problem ? (
                      columns.map((c) => (
                        <td key={c.label} className="px-4 py-2.5">
                          {c.cell({ name: r.name, spec })}
                        </td>
                      ))
                    ) : (
                      <td colSpan={columns.length} className="px-4 py-2.5">
                        <Status level="bad" label="YAML に問題" />
                      </td>
                    )}
                    <td className="px-4 py-2.5">
                      <DeployBadge kind={kind} name={r.name} revision={r.source?.revision} />
                    </td>
                  </tr>
                );
              })}
            </tbody>
          </table>
        </div>
      )}
    </Panel>
  );
}

/** 「一覧に戻る」 */
export function Back({ onClick }: { onClick: () => void }) {
  return (
    <button type="button" className="text-accent hover:underline pointer-coarse:min-h-[44px]" onClick={onClick}>
      一覧に戻る
    </button>
  );
}
