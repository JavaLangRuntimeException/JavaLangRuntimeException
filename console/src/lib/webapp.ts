// Web アプリのフォームと、ビルドの表示（純粋な関数）。決まりは backend の domain/service/webapp.go と同じ
import { num } from "./capacity";
import type { DeployLevel } from "./deploy";

export type WebAppForm = {
  name: string;
  repository: string;
  tokenSecret: string;
  appRoot: string;
  nodeVersion: string;
  installCommand: string;
  buildCommand: string;
  outputDir: string;
  spa: boolean;
  env: { name: string; value: string }[];
  secrets: { name: string; secret: string }[];
  apis: { path: string; api: string }[];
  branches: { name: string; public: boolean; autoBuild: boolean }[];
  /** サーバーとして動かす（SSR）。下の 5 つは SSR のときだけ使う */
  ssr: boolean;
  startCommand: string;
  instanceType: string;
  databases: string[];
  buckets: string[];
  queues: string[];
};

export const MAX_BRANCHES = 10;

/** 新しく作るときの初期値。公開は、選ぶまでオフ */
export function emptyWebAppForm(nodeVersions: readonly string[], serverType = ""): WebAppForm {
  return {
    name: "",
    repository: "",
    tokenSecret: "",
    appRoot: "",
    nodeVersion: nodeVersions[0] ?? "",
    installCommand: "",
    buildCommand: "",
    outputDir: "",
    spa: true,
    env: [],
    secrets: [],
    apis: [],
    branches: [{ name: "main", public: false, autoBuild: true }],
    ssr: false,
    startCommand: "",
    instanceType: serverType,
    databases: [],
    buckets: [],
    queues: [],
  };
}

/** API から来た定義をフォームにする（余分な項目は落とす） */
export function webAppFormOf(s: WebAppForm, serverType = ""): WebAppForm {
  return {
    name: s.name,
    repository: s.repository,
    tokenSecret: s.tokenSecret,
    appRoot: s.appRoot,
    nodeVersion: s.nodeVersion,
    installCommand: s.installCommand,
    buildCommand: s.buildCommand,
    outputDir: s.outputDir,
    spa: s.spa,
    env: s.env.map(({ name, value }) => ({ name, value })),
    secrets: s.secrets.map(({ name, secret }) => ({ name, secret })),
    apis: s.apis.map(({ path, api }) => ({ path, api })),
    branches: s.branches.map((b) => ({ name: b.name, public: b.public, autoBuild: b.autoBuild })),
    ssr: s.ssr,
    startCommand: s.startCommand,
    instanceType: s.instanceType || serverType,
    databases: [...s.databases],
    buckets: [...s.buckets],
    queues: [...s.queues],
  };
}

/** 保存する形。何も入れていない行と、選んだ動かし方で使わない項目は落とす */
export function webAppSpecOf(f: WebAppForm): WebAppForm {
  return {
    ...f,
    name: f.name.trim(),
    repository: f.repository.trim(),
    env: f.env.filter((e) => e.name.trim() !== "" || e.value !== "").map((e) => ({ ...e, name: e.name.trim() })),
    secrets: f.secrets.filter((s) => s.name.trim() !== "" || s.secret !== "").map((s) => ({ ...s, name: s.name.trim() })),
    apis: f.apis.filter((a) => a.path.trim() !== "" || a.api !== "").map((a) => ({ ...a, path: a.path.trim() })),
    branches: f.branches.filter((b) => b.name.trim() !== "").map((b) => ({ ...b, name: b.name.trim() })),
    ...(f.ssr ? { outputDir: "", spa: false, startCommand: f.startCommand.trim() } : { startCommand: "", instanceType: "", databases: [], buckets: [], queues: [] }),
  };
}

/** ブランチの名前をホスト名に使える形にする（feat/New_UI → feat-new-ui） */
export function branchSlug(branch: string): string {
  return branch
    .toLowerCase()
    .replace(/[^a-z0-9]+/g, "-")
    .replace(/^-/, "")
    .slice(0, 18)
    .replace(/^-+|-+$/g, "");
}

/** ログインの要るホスト名（CDN と同じ接尾辞）はいつもあり、公開するブランチには、ログインなしの -web-cloud も付く（最後が一番見せたいもの） */
export function webAppHosts(app: string, b: { name: string; public: boolean }, suffix: { private: string; public: string }): string[] {
  const label = `${branchSlug(b.name) || "<ブランチ>"}--${app.trim() || "<名前>"}`;
  return b.public ? [label + suffix.private, label + suffix.public] : [label + suffix.private];
}

export type WebAppErrors = Partial<Record<keyof WebAppForm, string>>;

const envName = /^[A-Za-z_][A-Za-z0-9_]*$/;

export function webAppFormErrors(form: WebAppForm): WebAppErrors {
  const f = webAppSpecOf(form);
  const e: WebAppErrors = {};
  if (!/^[a-z]([a-z0-9-]*[a-z0-9])?$/.test(f.name) || f.name.length > 28 || f.name.includes("--")) e.name = "英小文字で始め、英小文字・数字・ハイフンで 28 文字まで（-- は使えません）にしてください";
  if (!/^(https:\/\/github\.com\/)?[A-Za-z0-9][A-Za-z0-9-]*\/[A-Za-z0-9_][\w.-]*\/?$/.test(f.repository)) e.repository = "GitHub の owner/name で入れてください";
  for (const k of ["appRoot", "outputDir"] as const) {
    const p = f[k].trim();
    if (p.startsWith("/") || p.split("/").includes("..")) e[k] = "リポジトリの中の相対パスにしてください";
  }
  const names = [...f.env, ...f.secrets].map((x) => x.name);
  const bad = names.find((n, i) => !envName.test(n) || names.indexOf(n) !== i || n === "HOME" || n === "PATH" || n.startsWith("CLOUD_"));
  if (bad !== undefined) e[f.env.some((x) => x.name === bad) ? "env" : "secrets"] = `名前「${bad}」が正しくないか、重複しているか、予約されています`;
  else if (f.secrets.some((s) => s.secret === "")) e.secrets = "シークレットを選んでください";
  if (f.apis.some((a, i) => !/^\/[A-Za-z0-9]/.test(a.path) || a.api === "" || f.apis.findIndex((x) => x.path === a.path) !== i)) e.apis = "/ で始まるパス（/ だけは不可）と、渡し先の API を入れてください。パスは重複できません";
  const slugs = f.branches.map((b) => branchSlug(b.name));
  if (f.branches.length === 0) e.branches = "ブランチを 1 つ以上入れてください";
  else if (f.branches.length > MAX_BRANCHES) e.branches = `ブランチは ${MAX_BRANCHES} 個までです`;
  else if (slugs.some((s) => s === "")) e.branches = "ホスト名にできないブランチの名前があります";
  else if (new Set(slugs).size !== slugs.length) e.branches = "ホスト名にすると同じになるブランチがあります";
  return e;
}

const phases: Record<string, { label: string; level: DeployLevel }> = {
  Queued: { label: "待っています", level: "warn" },
  Running: { label: "ビルド中", level: "warn" },
  Succeeded: { label: "成功", level: "ok" },
  Failed: { label: "失敗", level: "bad" },
  Superseded: { label: "飛ばした", level: "off" },
};

export function buildPhase(phase: string): { label: string; level: DeployLevel } {
  return phases[phase] ?? { label: phase || "まだありません", level: "off" };
}

export function isLive(phase: string): boolean {
  return phase === "Queued" || phase === "Running";
}

/** かかった時間。始まっていなければ空、動いていれば今まで */
export function buildDuration(b: { startedMs: bigint | number; finishedMs: bigint | number }, nowMs = Date.now()): string {
  const start = num(b.startedMs);
  if (!start) return "";
  const s = Math.max(0, Math.round(((num(b.finishedMs) || nowMs) - start) / 1000));
  return s < 60 ? `${s} 秒` : `${Math.floor(s / 60)} 分 ${s % 60} 秒`;
}

// oxlint-disable-next-line no-control-regex
const ansi = /\u001b\[[0-9;?]*[A-Za-z]/g;

/** 端末の色の指定を落とす（Vite などが付ける） */
export function plainLog(log: string): string {
  return log.replace(ansi, "");
}
