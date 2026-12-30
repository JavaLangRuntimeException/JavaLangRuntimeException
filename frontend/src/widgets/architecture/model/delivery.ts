import type { FlowCall, FlowEdge, FlowLayout, FlowScenario, RouteSpec } from "@/shared/ui/flow";
import type { ArchNode, ArchScene } from "./types";

// 届け方: push → GitHub Actions（lint・test・security・build）→ ghcr.io → cd が deploy/k8s の版を書き換えてコミット
//   → Argo CD が同期 → kind（PR は dev01〜03、main は stg、タグ v* は prod）。prod は Argo Rollouts のカナリアと Datadog の判定

const nodes: ArchNode[] = [
  {
    id: "dev",
    name: "git",
    meta: "PR · main · v*",
    details: [
      ["pull_request", "dev01–03"],
      ["push main", "stg"],
      ["tag v*", "prod"],
    ],
  },
  {
    id: "github",
    name: "GitHub",
    meta: "monorepo",
    logo: "github",
    details: [
      ["workflows", "lint · test · security · build · cd"],
      ["dirs", "backend · frontend · deploy · docs"],
    ],
  },
  {
    id: "actions",
    name: "GitHub Actions",
    logo: "actions",
    rows: [
      { id: "ci:lint", label: "lint" },
      { id: "ci:test", label: "test" },
      { id: "ci:security", label: "security" },
      { id: "ci:build", label: "build" },
    ],
    details: [
      ["lint", "buf lint · gofmt · go vet · go mod tidy · oxlint · lint:fsd · kubeconform"],
      ["test", "go test -race · vitest"],
      ["security", "gitleaks"],
      ["build", "docker buildx · linux/arm64 · linux/amd64"],
      ["cd", "gate · bump-and-push · GitHub Release"],
    ],
  },
  {
    id: "ghcr",
    name: "ghcr.io",
    meta: "arm64 · amd64",
    logo: "github",
    external: true,
    details: [
      ["registry", "ghcr.io/javalangruntimeexception"],
      ["tags", "sha-<7> · v*"],
      ["base", "distroless/static-debian12 · nginx:1.30.7-alpine"],
    ],
  },
  {
    id: "bump",
    name: "deploy commit",
    meta: "[skip ci]",
    details: [
      ["path", "deploy/k8s/overlays/<env>"],
      ["message", "deploy(<env>): sha-<7>"],
      ["dev", "pick-dev.sh · copy-versions.sh stg"],
    ],
  },
  {
    id: "argocd",
    name: "Argo CD",
    meta: "app-of-apps",
    logo: "argo",
    details: [
      ["helm", "argo-cd 10.9.6"],
      ["root", "deploy/gitops/apps"],
      ["sync", "automated · prune · selfHeal"],
    ],
  },
  {
    id: "envs",
    name: "kind",
    logo: "k8s",
    rows: [
      { id: "env:dev", label: "dev01–03" },
      { id: "env:stg", label: "stg" },
      { id: "env:prod", label: "prod" },
    ],
    details: [
      ["dev01–03", "taramanji-dev01 · dev02 · dev03"],
      ["stg", "taramanji-stg"],
      ["prod", "taramanji"],
      ["secrets", "Sealed Secrets"],
    ],
  },
  {
    id: "rollouts",
    name: "Argo Rollouts",
    meta: "canary",
    logo: "argo",
    details: [
      ["helm", "argo-rollouts 2.43.5"],
      ["steps", "10% · pause · 25% · 5m · 50% · 5m · 100%"],
      ["plugin", "argoproj-labs/gatewayAPI"],
      ["services", "<svc> · <svc>-canary"],
    ],
  },
  {
    id: "route",
    name: "HTTPRoute",
    meta: "weight",
    logo: "envoy",
    meter: ["stable", "canary"],
    details: [
      ["routes", "<svc>-site · <svc>-gws"],
      ["backends", "<svc> · <svc>-canary"],
    ],
  },
  {
    id: "datadog",
    name: "Datadog",
    meta: "canary-health",
    logo: "datadog",
    external: true,
    details: [
      ["template", "ClusterAnalysisTemplate canary-health"],
      ["error rate", "< 0.05"],
      ["p95", "< 3s"],
      ["interval", "1m × 15"],
    ],
  },
];

const edges: FlowEdge[] = [
  { id: "dev>github", from: "dev", to: "github", label: "push" },
  { id: "github>actions", from: "github", to: "actions" },
  { id: "actions>ghcr", from: "actions", to: "ghcr", label: "OCI" },
  { id: "actions>bump", from: "actions", to: "bump" },
  { id: "bump>argocd", from: "bump", to: "argocd", label: "poll" },
  { id: "argocd>envs", from: "argocd", to: "envs", label: "sync" },
  { id: "envs>rollouts", from: "envs", to: "rollouts" },
  { id: "rollouts>route", from: "rollouts", to: "route", label: "setWeight" },
  { id: "rollouts>datadog", from: "rollouts", to: "datadog", label: "query" },
];

const across = (from: string, to: string): RouteSpec => ({ shape: "straight", from: { node: from, side: "right" }, to: { node: to, side: "left" } });
const down = (from: string, to: string, at = 0.5): RouteSpec => ({ shape: "v", from: { node: from, side: "bottom", at }, to: { node: to, side: "top", at } });

// 広い画面: 上の段 git → GitHub → Actions → ghcr.io、下の段 deploy commit → Argo CD → kind → Rollouts → HTTPRoute（Datadog はその下）
const wide: FlowLayout = {
  id: "wide",
  minWidth: 900,
  className: "pb-3",
  columns: "repeat(5, minmax(0, 1fr))",
  rows: "auto 40px auto 30px auto",
  columnGap: 44,
  rowGap: 8,
  place: {
    dev: { col: "1", row: "1", align: "center" },
    github: { col: "2", row: "1", align: "center" },
    actions: { col: "3", row: "1" },
    ghcr: { col: "4", row: "1", align: "center" },
    bump: { col: "1", row: "3", align: "center" },
    argocd: { col: "2", row: "3", align: "center" },
    envs: { col: "3", row: "3" },
    rollouts: { col: "4", row: "3", align: "end" },
    route: { col: "5", row: "3", align: "end" },
    datadog: { col: "4", row: "5" },
  },
  routes: {
    "dev>github": across("dev", "github"),
    "github>actions": { shape: "straight", from: { node: "github", side: "right" }, to: { node: "actions", side: "left" } },
    "actions>ghcr": { shape: "straight", from: { node: "actions", side: "right", align: "ghcr" }, to: { node: "ghcr", side: "left" } },
    "actions>bump": { shape: "vhv", from: { node: "actions", side: "bottom" }, to: { node: "bump", side: "top" } },
    "bump>argocd": across("bump", "argocd"),
    "argocd>envs": { shape: "straight", from: { node: "argocd", side: "right" }, to: { node: "envs", side: "left" } },
    "envs>rollouts": { shape: "straight", from: { node: "envs", side: "right", align: "env:prod" }, to: { node: "rollouts", side: "left" } },
    "rollouts>route": { shape: "straight", from: { node: "rollouts", side: "right", align: "route" }, to: { node: "route", side: "left" } },
    "rollouts>datadog": down("rollouts", "datadog"),
  },
  labels: { "actions>ghcr": null, "rollouts>route": null },
};

// 狭い画面: 縦に 1 列。ghcr.io と Datadog だけ右に出す
const narrow: FlowLayout = {
  id: "narrow",
  minWidth: 0,
  className: "mx-auto max-w-[640px] pb-3",
  columns: "minmax(0,1.2fr) 24px minmax(0,1fr)",
  rows: "auto 26px auto 26px auto 26px auto 26px auto 26px auto 26px auto 26px auto",
  rowGap: 8,
  place: {
    dev: { col: "1", row: "1" },
    github: { col: "1", row: "3" },
    actions: { col: "1", row: "5" },
    ghcr: { col: "3", row: "5", align: "center" },
    bump: { col: "1", row: "7" },
    argocd: { col: "1", row: "9" },
    envs: { col: "1", row: "11" },
    rollouts: { col: "1", row: "13" },
    datadog: { col: "3", row: "13", align: "center" },
    route: { col: "1", row: "15" },
  },
  routes: {
    "dev>github": down("dev", "github", 0.4),
    "github>actions": down("github", "actions", 0.4),
    "actions>ghcr": { shape: "straight", from: { node: "actions", side: "right", align: "ghcr" }, to: { node: "ghcr", side: "left" } },
    "actions>bump": down("actions", "bump", 0.4),
    "bump>argocd": down("bump", "argocd", 0.4),
    "argocd>envs": down("argocd", "envs", 0.4),
    "envs>rollouts": down("envs", "rollouts", 0.4),
    "rollouts>route": down("rollouts", "route", 0.4),
    "rollouts>datadog": { shape: "straight", from: { node: "rollouts", side: "right", align: "datadog" }, to: { node: "datadog", side: "left" } },
  },
  labels: { "actions>ghcr": null, "rollouts>datadog": null },
};

const CI = ["ci:lint", "ci:test", "ci:security", "ci:build"];

/** push から、版を書き換えたコミットを Argo CD が同期するまで */
function release(event: string, ci: string, commit: string, env: string, after: FlowCall[] = []): FlowCall {
  return {
    edge: "dev>github",
    op: event,
    work: 140,
    calls: [
      {
        edge: "github>actions",
        op: ci,
        highlight: CI,
        work: 760,
        calls: [
          { edge: "actions>ghcr", op: "push linux/arm64 · linux/amd64", work: 260 },
          {
            edge: "actions>bump",
            op: commit,
            work: 160,
            calls: [
              {
                edge: "bump>argocd",
                op: "poll · OutOfSync",
                oneway: true,
                work: 260,
                calls: [{ edge: "argocd>envs", op: `sync ${env}`, highlight: [env === "taramanji" ? "env:prod" : env === "taramanji-stg" ? "env:stg" : "env:dev"], work: 380, calls: after }],
              },
            ],
          },
        ],
      },
    ],
  };
}

const step = (weight: number): FlowCall => ({ edge: "rollouts>route", op: `setWeight ${weight}`, value: weight, work: 420 });
const analysis = (op: string): FlowCall => ({ edge: "rollouts>datadog", op, work: 300 });

const scenarios: FlowScenario[] = [
  {
    id: "pr",
    label: "pull_request",
    root: "dev",
    op: "git push · pull_request",
    focus: "actions",
    calls: [release("pull_request", "lint · test · security · build", "deploy(dev02): sha-8218c5f", "taramanji-dev02")],
  },
  {
    id: "main",
    label: "push main",
    root: "dev",
    op: "merge → main",
    focus: "argocd",
    calls: [release("push main", "lint · test · security · build", "deploy(stg): sha-590405b", "taramanji-stg")],
  },
  {
    id: "tag",
    label: "tag v*",
    root: "dev",
    op: "git tag v* · push",
    focus: "rollouts",
    calls: [
      release("push tag v*", "cd deploy-prod · tag images · Release", "deploy(prod): v*", "taramanji", [
        {
          edge: "envs>rollouts",
          op: "Rollout · canary",
          calls: [
            step(10),
            analysis("AnalysisRun canary-health"),
            step(25),
            analysis("error rate < 0.05 · p95 < 3s"),
            step(50),
            analysis("error rate < 0.05 · p95 < 3s"),
            step(100),
          ],
        },
      ]),
    ],
  },
];

export const deliveryScene: ArchScene = { id: "delivery", nodes, edges, layouts: [wide, narrow], scenarios };
