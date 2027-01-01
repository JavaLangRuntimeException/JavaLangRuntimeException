// サブドメインのフォーム（純粋な関数）。決まりは backend の domain/service/domain.go と同じ
import { aliasLabelError } from "./hosting";

export type TargetType = "cdn" | "api" | "webapp" | "bucket";

export const targetLabels: Record<TargetType, { label: string; note: string }> = {
  cdn: { label: "CDN", note: "バケットか API を、キャッシュしながら配る" },
  api: { label: "API Gateway", note: "パスごとに関数へ渡す" },
  webapp: { label: "Web アプリ", note: "GitHub からビルドしたブランチ" },
  bucket: { label: "公開バケット", note: "置いたファイルをそのまま配る" },
};

/** 向けられるもの。isPublic は、ログインなしで見せてよいと決めてあるか */
export type Target = { type: TargetType; name: string; branch: string; isPublic: boolean };

export type DomainForm = { name: string; targetType: TargetType; target: string; branch: string; public: boolean };

export function targetTypeOf(t: string): TargetType {
  return t in targetLabels ? (t as TargetType) : "cdn";
}

type Spec = { name: string; public: boolean } | undefined;

/** 一覧から、向けられるものを集める。公開していないバケットには向けられない */
export function targetsOf(src: {
  cdn: readonly { spec?: Spec }[];
  apis: readonly { spec?: Spec }[];
  webApps: readonly { spec?: { name: string; branches: readonly { name: string; public: boolean }[] } }[];
  buckets: readonly { name: string; public: boolean }[];
}): Target[] {
  const simple = (type: TargetType, list: readonly { spec?: Spec }[]) => list.flatMap(({ spec }) => (spec?.name ? [{ type, name: spec.name, branch: "", isPublic: spec.public }] : []));
  return [
    ...simple("cdn", src.cdn),
    ...simple("api", src.apis),
    ...src.webApps.flatMap(({ spec }) => (spec?.branches ?? []).map((b) => ({ type: "webapp" as const, name: spec?.name ?? "", branch: b.name, isPublic: b.public }))),
    ...src.buckets.filter((b) => b.public).map((b) => ({ type: "bucket" as const, name: b.name, branch: "", isPublic: true })),
  ];
}

export function findTarget(targets: readonly Target[], f: DomainForm): Target | undefined {
  return targets.find((t) => t.type === f.targetType && t.name === f.target && t.branch === f.branch);
}

export type DomainErrors = Partial<Record<"name" | "target" | "public", string>>;

export function domainFormErrors(f: DomainForm, targets: readonly Target[], loginEnabled: boolean): DomainErrors {
  const e: DomainErrors = {};
  const name = aliasLabelError(f.name);
  if (name) e.name = name;
  const t = findTarget(targets, f);
  if (!t) e.target = "向ける先を選んでください";
  else if (f.public && !t.isPublic) e.public = "向ける先が公開されていません。先に向ける先を公開するか、「自分だけ」にしてください";
  if (!f.public && !loginEnabled) e.public = "この環境では、ログインの要るサブドメインを作れません";
  return e;
}
