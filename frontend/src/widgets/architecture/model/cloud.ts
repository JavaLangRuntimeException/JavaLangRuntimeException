import type { FlowCall, FlowEdge, FlowLayout, FlowScenario, RouteSpec } from "@/shared/ui/flow";
import type { ArchNode, ArchScene } from "./types";

// taramanji cloud: 同じ kind の中の、入口（トンネル・Gateway）から分けた小さなクラウド。
//   コンソール（cloud-api）は YAML をアプリ用のリポジトリにコミットするだけで、cloud-ctl のデプロイヤーが 15 秒ごとに入れる。
//   Web アプリは、cloud-ctl のオペレーターが push を見つけてビルドの Job を動かし、できたファイルをバケットに置く（SSR なら、それを Node.js のサーバーとして動かす）。
//   キュー（cloud-queue）は、バケットの変更や関数からのメッセージを PostgreSQL にため、cloud-gw を通して関数を呼ぶ。
//   関数は cloud-gw（API Gateway）が受け、0 台なら 1 台にしてから渡す。CDN は cloud-gw がバケット（読むだけのポート）から返す

/** Envoy が振り分ける先（表示の名前） */
const ROUTED = { console: "console", api: "cloud-api", gw: "cloud-gw" } as const;
type Routed = keyof typeof ROUTED;

const nodes: ArchNode[] = [
  {
    id: "client",
    name: "Browser · curl",
    meta: "HTTPS",
    details: [
      ["console", "cloud.taramanji.com"],
      ["api", "<name>-apigw-cloud · <name>-api-cloud.taramanji.com"],
      ["cdn", "<name>-cdn-cloud · <name>-edge-cloud.taramanji.com"],
      ["web app", "<branch>--<name>-web-cloud.taramanji.com"],
      ["bucket", "<bucket>-storage-cloud.taramanji.com"],
      ["domain", "<label>.taramanji.com"],
    ],
  },
  {
    id: "cloudflare",
    name: "Cloudflare",
    logo: "cloudflare",
    external: true,
    rows: [
      { id: "cf:access", label: "Access" },
      { id: "cf:cache", label: "Cache" },
      { id: "cf:tunnel", label: "Tunnel" },
    ],
    details: [
      ["dns", "CNAME → <tunnel>.cfargotunnel.com"],
      ["access", "taramanji-cloud · *-cdn-cloud · *-apigw-cloud"],
      ["public", "*-edge-cloud · *-api-cloud · *-web-cloud · *-storage-cloud"],
      ["cache", "Cache-Control: public, max-age"],
      ["tunnel", "taramanji-cloud"],
    ],
  },
  {
    id: "cloudflared",
    name: "cloudflared",
    meta: "2026.9.3",
    logo: "cloudflare",
    details: [
      ["image", "cloudflare/cloudflared:2026.9.3"],
      ["namespace", "taramanji-cloud-cloudflared"],
      ["egress", "NetworkPolicy · cloud Envoy only"],
    ],
  },
  {
    id: "envoy",
    name: "Envoy Gateway",
    meta: "taramanji-cloud-gateway",
    logo: "envoy",
    variant: "panel",
    details: [
      ["gateway", "taramanji-cloud-gateway/cloud"],
      ["routes", "HTTPRoute · console · apis · cdn · web apps · domains · buckets"],
      ["headers", "X-Cloud-Function · X-Cloud-Bucket · X-Cloud-Api"],
      ["isolation", "from-cloud-gateway"],
    ],
  },
  {
    id: "console",
    name: "console",
    meta: "nginx 1.30 · React 19",
    logo: "cloud-logo",
    details: [
      ["image", "taramanji/console · nginx:1.30.7-alpine"],
      ["stack", "React 19 · Vite 8 · React Router 8 · TanStack Query 5"],
      ["api", "@connectrpc/connect-web 2.2"],
    ],
  },
  {
    id: "api",
    name: "cloud-api",
    meta: "Connect · cfaccess",
    logo: "go",
    details: [
      ["image", "taramanji/cloud"],
      ["service", "taramanji.cloud.v1.ConsoleService"],
      ["auth", "Cf-Access-Jwt-Assertion · RS256 · iss · aud · email"],
      ["rbac", "ServiceAccount read-only · Secret ×"],
      ["objects", "PUT / GET /_objects/<bucket>/<key> · 1 GiB"],
      ["metrics", "Datadog api.us5 /api/v1/query"],
    ],
  },
  {
    id: "gw",
    name: "cloud-gw",
    meta: "CLOUD_MODE=gateway",
    logo: "cloud-apis",
    rows: [
      { id: "gw:key", label: "x-api-key" },
      { id: "gw:rate", label: "20 rps · 60" },
      { id: "gw:cors", label: "CORS" },
      { id: "gw:scale", label: "0 ⇄ 1" },
    ],
    details: [
      ["api key", "SHA-256 · 401"],
      ["rate limit", "Cf-Connecting-Ip · 20 rps · burst 60 · 429"],
      ["cors", "Access-Control-Allow-Origin · preflight 204"],
      ["scale", "0 → 1 · wait ≤ 60s"],
      ["idle", "FUNCTION_IDLE_TIMEOUT 5m → 0"],
      ["cdn", "X-Cloud-Cdn · HMAC-SHA256"],
      ["web app", "webapp-<name>/sites/<build> · SPA · 404.html"],
      ["events", "X-Cloud-Event · HMAC-SHA256"],
    ],
  },
  {
    id: "fn",
    name: "function · web server",
    meta: "0 ⇄ 1",
    logo: "cloud-functions",
    gauge: "replicas",
    details: [
      ["function", "taramanji-cloud-fn-<name>"],
      ["web server", "taramanji-cloud-web · node:24 · Next.js · Nuxt"],
      ["ingress", "cloud-gw only · NetworkPolicy"],
      ["priority", "cloud-workload · -100"],
      ["quota", "ResourceQuota apps · LimitRange"],
    ],
  },
  {
    id: "build",
    name: "web app build",
    meta: "Job · WebAppBuild",
    logo: "cloud-webapps",
    rows: [
      { id: "bd:fetch", label: "fetch" },
      { id: "bd:build", label: "build" },
      { id: "bd:publish", label: "publish" },
    ],
    details: [
      ["namespace", "taramanji-cloud-builds"],
      ["image", "node:24-bookworm-slim · taramanji/cloud"],
      ["limits", "1 at a time · 1536 MiB · 20m"],
      ["priority", "cloud-build · -200"],
      ["isolation", "Pod Security restricted · NetworkPolicy · token ×"],
      ["retry", "podFailurePolicy · DisruptionTarget"],
      ["cache", "PVC webapp-<name> · npm · pnpm · yarn"],
    ],
  },
  {
    id: "source",
    name: "GitHub repository",
    meta: "branch · push",
    logo: "github",
    external: true,
    details: [
      ["refs", "git-upload-pack · refs/heads"],
      ["source", "codeload · tar.gz/<commit>"],
      ["token", "fine-grained PAT · Contents r"],
    ],
  },
  {
    id: "storage",
    name: "cloud-storage",
    meta: "StatefulSet · PVC",
    logo: "cloud-storage",
    rows: [
      { id: "st:rw", label: "8080 rw" },
      { id: "st:ro", label: "8081 ro" },
    ],
    details: [
      ["mode", "CLOUD_MODE=storage"],
      ["8080", "read · write · Bearer"],
      ["8081", "read-only · cloud-gw"],
      ["key", "cloud-storage-key → token"],
      ["bucket", "ConfigMap bucket-<name> · 15s"],
      ["web app", "sites/<build>/ · logs/<build>.log"],
      ["events", "outbox on PVC → cloud-queue"],
    ],
  },
  {
    id: "queue",
    name: "cloud-queue",
    meta: "CLOUD_MODE=queue",
    logo: "cloud-queues",
    rows: [
      { id: "q:send", label: "send" },
      { id: "q:retry", label: "retry" },
      { id: "q:dead", label: "dead" },
    ],
    details: [
      ["delivery", "at least once · visibility timeout"],
      ["store", "PostgreSQL · FOR UPDATE SKIP LOCKED"],
      ["retry", "5s → 15m · max receives → dead letters"],
      ["sources", "bucket created · deleted"],
      ["invoke", "cloud-gw · HMAC-SHA256 · 0 → 1"],
      ["token", "QUEUE_<NAME>_URL · QUEUE_<NAME>_TOKEN"],
    ],
  },
  {
    id: "postgres",
    name: "cloud-postgres",
    meta: "postgres:17",
    logo: "cloud-databases",
    details: [
      ["image", "postgres:17-alpine"],
      ["driver", "pgx v5 · cloud-ctl"],
      ["create", "CREATE ROLE · CREATE DATABASE <name> OWNER <name>"],
      ["memory", "256 MiB"],
    ],
  },
  {
    id: "redis",
    name: "cloud-redis",
    meta: "redis:7",
    logo: "redis",
    details: [
      ["image", "redis:7-alpine"],
      ["client", "go-redis v9 · cloud-ctl"],
      ["create", "ACL SETUSER <name> ~<name>:* -@admin -@dangerous"],
      ["memory", "128 MiB · maxmemory 96mb"],
    ],
  },
  {
    id: "ctl",
    name: "cloud-ctl",
    meta: "deployer · controller · operator",
    logo: "k8s",
    details: [
      ["mode", "CLOUD_MODE=controller"],
      ["deployer", "poll 15s · server-side apply · prune · resync 5m"],
      ["controller", "every 20s · namespace · Secret db-<name> · bucket-<name>"],
      ["operator", "WebApp · WebAppBuild · watch · finalizer · ownerReferences"],
      ["git", "refs/heads · 30s"],
      ["status", "cloud.taramanji.com/status · ConfigMap cloud-deployments"],
    ],
  },
  {
    id: "cfapi",
    name: "Cloudflare API",
    meta: "DNS · purge_cache",
    logo: "cloudflare",
    external: true,
    details: [
      ["dns", "CNAME <host> → <tunnel>.cfargotunnel.com"],
      ["cache", "purge_cache"],
      ["access", "taramanji-cloud-domains"],
    ],
  },
  {
    id: "repo",
    name: "taramanji-cloud-apps",
    meta: "GitHub",
    logo: "github",
    external: true,
    details: [
      ["functions", "<env>/functions/<name>.yaml"],
      ["apis", "<env>/apis/<name>.yaml"],
      ["cdn", "<env>/cdn/<name>.yaml"],
      ["buckets", "<env>/buckets/<name>.yaml"],
      ["databases", "<env>/databases/<name>.yaml"],
      ["web apps", "<env>/webapps/<name>.yaml"],
      ["queues", "<env>/queues/<name>.yaml"],
      ["domains", "<env>/domains/<label>.yaml"],
      ["token", "fine-grained PAT · Contents rw"],
    ],
  },
];

const edges: FlowEdge[] = [
  { id: "client>cloudflare", from: "client", to: "cloudflare", label: "HTTPS" },
  { id: "cloudflare>cloudflared", from: "cloudflare", to: "cloudflared", label: "QUIC" },
  { id: "cloudflared>envoy", from: "cloudflared", to: "envoy" },
  { id: "envoy>console", from: "envoy", to: "console" },
  { id: "envoy>api", from: "envoy", to: "api" },
  { id: "envoy>gw", from: "envoy", to: "gw" },
  { id: "api>cfapi", from: "api", to: "cfapi", label: "HTTPS" },
  { id: "api>repo", from: "api", to: "repo", label: "commit" },
  { id: "api>storage", from: "api", to: "storage" },
  { id: "gw>storage", from: "gw", to: "storage" },
  { id: "gw>fn", from: "gw", to: "fn", label: "HTTP" },
  { id: "storage>queue", from: "storage", to: "queue", label: "events" },
  { id: "fn>queue", from: "fn", to: "queue", label: "send" },
  { id: "queue>gw", from: "queue", to: "gw", label: "POST" },
  { id: "queue>postgres", from: "queue", to: "postgres" },
  { id: "ctl>repo", from: "ctl", to: "repo", label: "15s" },
  { id: "ctl>fn", from: "ctl", to: "fn", label: "apply" },
  { id: "ctl>build", from: "ctl", to: "build", label: "Job" },
  { id: "build>source", from: "build", to: "source", label: "HTTPS" },
  { id: "build>storage", from: "build", to: "storage", label: "PUT" },
  { id: "ctl>postgres", from: "ctl", to: "postgres", label: "pgx" },
  { id: "ctl>redis", from: "ctl", to: "redis", label: "RESP" },
];

const across = (from: string, to: string): RouteSpec => ({ shape: "straight", from: { node: from, side: "right", align: to }, to: { node: to, side: "left" } });
const toLeft = (from: string, to: string): RouteSpec => ({ shape: "straight", from: { node: from, side: "left", align: to }, to: { node: to, side: "right" } });
/** 広い画面の Envoy の板の幅と、列の間（px） */
const ENVOY_W = 212;
const GAP = 44;
/**
 * Envoy の板の中を通って行き先へ: 入口（cloudflared の高さ）から板の真ん中の幹まで進み、行き先の高さで曲がって右へ
 * （mid は板の左端から行き先の左端までに対する割合）
 */
const fabric = (to: string): RouteSpec => ({
  shape: "hvh",
  from: { node: "envoy", side: "left", align: "cloudflared" },
  to: { node: to, side: "left" },
  mid: ENVOY_W / 2 / (ENVOY_W + GAP),
});
/** 高さのずれた箱どうしを、列の間の段差でつなぐ（行き先は箱の中の行の高さ） */
const lane = (from: string, at: number, to: string, row: string): RouteSpec => ({
  shape: "hvh",
  from: { node: from, side: "right", at },
  to: { node: to, side: "left", align: row },
  mid: 0.5,
});

// 広い画面: 左から Client・Cloudflare・cloudflared → Envoy（線が板の中で行き先へ分かれる）→ console・cloud-api・cloud-gw → ストレージ・関数・DB → 外と cloud-ctl
const wide: FlowLayout = {
  id: "wide",
  minWidth: 960,
  className: "pt-11 pb-3",
  columns: `136px ${ENVOY_W}px minmax(132px,1fr) minmax(120px,0.9fr) minmax(150px,1.15fr)`,
  rows: "56px repeat(8, minmax(46px, auto)) 18px repeat(2, minmax(46px, auto)) 26px repeat(3, minmax(40px, auto))",
  columnGap: GAP,
  rowGap: 8,
  place: {
    client: { col: "1", row: "1" },
    cloudflare: { col: "1", row: "3 / 6" },
    cloudflared: { col: "1", row: "7" },
    envoy: { col: "2", row: "1 / 10" },
    console: { col: "3", row: "2" },
    api: { col: "3", row: "3 / 6" },
    gw: { col: "3", row: "7 / 10" },
    storage: { col: "4", row: "5 / 8" },
    fn: { col: "4", row: "8 / 10" },
    queue: { col: "3", row: "11 / 13" },
    postgres: { col: "4", row: "11" },
    redis: { col: "4", row: "12" },
    source: { col: "3", row: "14 / 17" },
    build: { col: "4", row: "14 / 17" },
    cfapi: { col: "5", row: "3" },
    repo: { col: "5", row: "4" },
    ctl: { col: "5", row: "8 / -1" },
  },
  routes: {
    "client>cloudflare": { shape: "v", from: { node: "client", side: "bottom", at: 0.5 }, to: { node: "cloudflare", side: "top", at: 0.5 } },
    "cloudflare>cloudflared": { shape: "v", from: { node: "cloudflare", side: "bottom", at: 0.5 }, to: { node: "cloudflared", side: "top", at: 0.5 } },
    "cloudflared>envoy": { shape: "straight", from: { node: "cloudflared", side: "right" }, to: { node: "envoy", side: "left", align: "cloudflared" } },
    "envoy>console": fabric("console"),
    "envoy>api": fabric("api"),
    "envoy>gw": fabric("gw"),
    "api>cfapi": across("api", "cfapi"),
    "api>repo": across("api", "repo"),
    "api>storage": lane("api", 0.88, "storage", "st:rw"),
    "gw>storage": lane("gw", 0.1, "storage", "st:ro"),
    "gw>fn": across("gw", "fn"),
    "queue>gw": { shape: "v", from: { node: "queue", side: "top", at: 0.4 }, to: { node: "gw", side: "bottom", at: 0.4 } },
    "queue>postgres": across("queue", "postgres"),
    // 列の間を下りて、キューの右辺へ
    "storage>queue": { shape: "hvh", from: { node: "storage", side: "left", at: 0.81 }, to: { node: "queue", side: "right", at: 0.12 }, mid: 0.72 },
    "fn>queue": { shape: "hvh", from: { node: "fn", side: "left", at: 0.8 }, to: { node: "queue", side: "right", at: 0.5 }, mid: 0.42 },
    "ctl>repo": { shape: "v", from: { node: "ctl", side: "top", at: 0.5 }, to: { node: "repo", side: "bottom", at: 0.5 } },
    "ctl>fn": toLeft("ctl", "fn"),
    "ctl>postgres": toLeft("ctl", "postgres"),
    "ctl>redis": toLeft("ctl", "redis"),
    "ctl>build": toLeft("ctl", "build"),
    "build>source": toLeft("build", "source"),
    // 関数と DB の左（列の間）を上り、ストレージの左辺へ
    "build>storage": { shape: "bracket", from: { node: "build", side: "left", at: 0.16 }, to: { node: "storage", side: "left", at: 0.9 }, offset: 11 },
  },
  labels: { "cloudflared>envoy": null, "build>storage": null, "gw>fn": null, "storage>queue": null, "fn>queue": null, "queue>postgres": null, "queue>gw": null },
  zones: [
    {
      id: "kind",
      label: "kind · taramanji-cloud",
      boxes: [
        { nodes: ["envoy", "redis"], pad: [36, 18, 14, 16] },
        { nodes: ["cloudflared"], pad: [14, 60, 14, 14] },
        { nodes: ["ctl"], pad: [14, 14, 14, 60] },
        { nodes: ["build"], pad: [44, 60, 14, 20] },
      ],
    },
  ],
};

// 狭い画面: 入口を縦に並べ、Envoy の左辺から左の余白を下る線で console・cloud-api・cloud-gw へ。つながる先は右の列。
//   cloud-ctl は右の列の下で、リポジトリへは右の余白を通す
const narrow: FlowLayout = {
  id: "narrow",
  minWidth: 0,
  className: "mx-auto max-w-[640px] pb-3",
  columns: "18px minmax(0,1fr) 24px minmax(0,1.15fr) 14px",
  rows: "auto 24px auto 24px auto 24px auto 24px auto 10px auto auto auto auto auto auto 24px auto 24px auto auto 24px auto",
  rowGap: 8,
  place: {
    client: { col: "2 / span 3", row: "1" },
    cloudflare: { col: "2 / span 3", row: "3" },
    cloudflared: { col: "2 / span 3", row: "5" },
    envoy: { col: "2 / span 3", row: "7" },
    console: { col: "2", row: "9" },
    api: { col: "2", row: "11 / 14" },
    cfapi: { col: "4", row: "11" },
    repo: { col: "4", row: "12" },
    storage: { col: "4", row: "13 / 15" },
    gw: { col: "2", row: "14 / 17" },
    fn: { col: "4", row: "15 / 17" },
    queue: { col: "2", row: "18" },
    postgres: { col: "2", row: "20" },
    redis: { col: "2", row: "21" },
    ctl: { col: "4", row: "20 / 22" },
    source: { col: "2", row: "23" },
    build: { col: "4", row: "23" },
  },
  routes: {
    "client>cloudflare": { shape: "v", from: { node: "client", side: "bottom", at: 0.3 }, to: { node: "cloudflare", side: "top", at: 0.3 } },
    "cloudflare>cloudflared": { shape: "v", from: { node: "cloudflare", side: "bottom", at: 0.3 }, to: { node: "cloudflared", side: "top", at: 0.3 } },
    "cloudflared>envoy": { shape: "v", from: { node: "cloudflared", side: "bottom", at: 0.3 }, to: { node: "envoy", side: "top", at: 0.3 } },
    // Envoy の左辺から左の余白へ出て下り、行き先の左辺へ（箱の下を通らない）
    "envoy>console": { shape: "bracket", from: { node: "envoy", side: "left", px: -12 }, to: { node: "console", side: "left" }, offset: 9 },
    "envoy>api": { shape: "bracket", from: { node: "envoy", side: "left", px: -12 }, to: { node: "api", side: "left", at: 0.2 }, offset: 9 },
    "envoy>gw": { shape: "bracket", from: { node: "envoy", side: "left", px: -12 }, to: { node: "gw", side: "left", at: 0.3 }, offset: 9 },
    "api>cfapi": across("api", "cfapi"),
    "api>repo": across("api", "repo"),
    "api>storage": lane("api", 0.9, "storage", "st:rw"),
    "gw>storage": lane("gw", 0.1, "storage", "st:ro"),
    "gw>fn": { shape: "hvh", from: { node: "gw", side: "right", at: 0.55 }, to: { node: "fn", side: "left" }, mid: 0.5 },
    "queue>gw": { shape: "v", from: { node: "queue", side: "top", at: 0.5 }, to: { node: "gw", side: "bottom", at: 0.5 } },
    "queue>postgres": { shape: "v", from: { node: "queue", side: "bottom", at: 0.5 }, to: { node: "postgres", side: "top", at: 0.5 } },
    "storage>queue": { shape: "hvh", from: { node: "storage", side: "left", at: 0.94 }, to: { node: "queue", side: "right", at: 0.3 }, mid: 0.7 },
    "fn>queue": { shape: "hvh", from: { node: "fn", side: "left", at: 0.85 }, to: { node: "queue", side: "right", at: 0.7 }, mid: 0.3 },
    "ctl>fn": { shape: "v", from: { node: "ctl", side: "top", at: 0.5 }, to: { node: "fn", side: "bottom", at: 0.5 } },
    "ctl>repo": { shape: "bracket", from: { node: "ctl", side: "right" }, to: { node: "repo", side: "right" }, offset: 11 },
    "ctl>postgres": toLeft("ctl", "postgres"),
    "ctl>redis": toLeft("ctl", "redis"),
    "ctl>build": { shape: "v", from: { node: "ctl", side: "bottom", at: 0.5 }, to: { node: "build", side: "top", at: 0.5 } },
    "build>source": toLeft("build", "source"),
    "build>storage": { shape: "bracket", from: { node: "build", side: "right" }, to: { node: "storage", side: "right" }, offset: 5 },
  },
  labels: {
    "queue>gw": null,
    "queue>postgres": null,
    "storage>queue": null,
    "fn>queue": null,
    "ctl>build": null,
    "build>source": null,
    "build>storage": null,
    "client>cloudflare": null,
    "cloudflare>cloudflared": null,
    "api>cfapi": null,
    "api>repo": null,
    "api>storage": null,
    "gw>storage": null,
    "gw>fn": null,
    "ctl>repo": null,
    "ctl>fn": null,
    "ctl>postgres": null,
    "ctl>redis": null,
  },
};

/** Client → Cloudflare → cloudflared → cloud の Envoy → 渡し先 */
function via(to: Routed, call: Omit<FlowCall, "edge">, access = true): FlowCall {
  return {
    edge: "client>cloudflare",
    op: access ? "Access · CF_Authorization" : "proxy",
    highlight: access ? ["cf:access"] : [],
    work: 110,
    calls: [
      {
        edge: "cloudflare>cloudflared",
        op: "Tunnel taramanji-cloud",
        highlight: ["cf:tunnel"],
        work: 80,
        calls: [{ edge: "cloudflared>envoy", op: `HTTPRoute → ${ROUTED[to]}`, work: 100, calls: [{ edge: `envoy>${to}`, ...call }] }],
      },
    ],
  };
}

const scenarios: FlowScenario[] = [
  {
    id: "apply",
    label: "ApplyApi",
    root: "client",
    op: "POST /taramanji.cloud.v1.ConsoleService/ApplyApi",
    focus: "api",
    calls: [
      via("api", {
        op: "Cf-Access-Jwt-Assertion · RS256",
        work: 160,
        calls: [
          { edge: "api>repo", op: "commit prod/apis/<name>.yaml", work: 320 },
          { edge: "api>cfapi", op: "CNAME <name>-apigw-cloud → <tunnel>.cfargotunnel.com", work: 260 },
        ],
      }),
    ],
  },
  {
    id: "deploy",
    label: "deployer",
    root: "ctl",
    op: "deployer · every 15s",
    focus: "ctl",
    calls: [
      { edge: "ctl>repo", op: "GET prod/ · HEAD changed", work: 220 },
      { edge: "ctl>fn", op: "server-side apply · Deployment · Service · HTTPRoute", work: 360 },
    ],
  },
  {
    id: "invoke",
    label: "<name>-apigw-cloud",
    root: "client",
    op: "POST https://<name>-apigw-cloud.taramanji.com/",
    focus: "gw",
    calls: [
      via("gw", {
        op: "X-Cloud-Function: <name>",
        highlight: ["gw:key", "gw:rate", "gw:cors"],
        work: 140,
        calls: [
          { edge: "gw>fn", op: "scale 0 → 1 · wait ≤ 60s", value: 1, highlight: ["gw:scale"], work: 900 },
          { edge: "gw>fn", op: "POST /", value: 1, work: 260 },
        ],
      }),
    ],
  },
  {
    id: "limited",
    label: "429",
    root: "client",
    op: "POST https://<name>-apigw-cloud.taramanji.com/ × 61",
    focus: "gw",
    calls: [via("gw", { op: "429 · Retry-After: 1", highlight: ["gw:rate"], error: true, work: 160 })],
  },
  {
    id: "cdn",
    label: "<name>-cdn-cloud",
    root: "client",
    op: "GET https://<name>-cdn-cloud.taramanji.com/index.html",
    focus: "storage",
    calls: [
      via("gw", {
        op: "X-Cloud-Bucket · cache",
        highlight: ["cf:cache"],
        work: 120,
        calls: [{ edge: "gw>storage", op: "GET :8081/<bucket>/index.html", highlight: ["st:ro"], work: 200 }],
        after: 60,
      }),
    ],
  },
  {
    id: "webapp-build",
    label: "git push",
    root: "ctl",
    op: "operator · refs/heads · every 30s",
    focus: "build",
    calls: [
      {
        edge: "ctl>build",
        op: "WebAppBuild → Job",
        work: 140,
        calls: [
          { edge: "build>source", op: "GET tar.gz/<commit>", highlight: ["bd:fetch"], work: 300 },
          { edge: "build>storage", op: "npm ci · npm run build → PUT sites/<build>/", highlight: ["bd:build", "bd:publish", "st:rw"], work: 420 },
        ],
      },
    ],
  },
  {
    id: "webapp",
    label: "<branch>--<name>-web-cloud",
    root: "client",
    op: "GET https://<branch>--<name>-web-cloud.taramanji.com/",
    focus: "gw",
    calls: [
      via(
        "gw",
        {
          op: "X-Cloud-Bucket: webapp-<name>/sites/<build>",
          work: 120,
          calls: [{ edge: "gw>storage", op: "GET :8081/webapp-<name>/sites/<build>/index.html", highlight: ["st:ro"], work: 200 }],
        },
        false,
      ),
    ],
  },
  {
    id: "webapp-ssr",
    label: "SSR",
    root: "client",
    op: "GET https://<label>.taramanji.com/",
    focus: "fn",
    calls: [
      via(
        "gw",
        {
          op: "web server",
          work: 120,
          calls: [
            { edge: "gw>fn", op: "scale 0 → 1 · wait ≤ 60s", value: 1, highlight: ["gw:scale"], work: 900 },
            { edge: "gw>fn", op: "GET / · HTML", value: 1, work: 260 },
          ],
        },
        false,
      ),
    ],
  },
  {
    id: "events",
    label: "bucket → queue → function",
    root: "storage",
    op: "created · <bucket>/<key>",
    focus: "queue",
    calls: [
      {
        edge: "storage>queue",
        op: '{"event":"created","bucket":"<bucket>","key":"<key>"}',
        highlight: ["q:send"],
        work: 120,
        calls: [
          { edge: "queue>postgres", op: "INSERT · SELECT … FOR UPDATE SKIP LOCKED", work: 160 },
          {
            edge: "queue>gw",
            op: "POST · X-Cloud-Event: storage",
            highlight: ["gw:scale"],
            work: 120,
            calls: [{ edge: "gw>fn", op: "POST /", value: 1, work: 260, calls: [{ edge: "fn>queue", op: "POST QUEUE_<NAME>_URL · 202", highlight: ["q:send"], work: 120 }] }],
          },
          { edge: "queue>gw", op: "POST · X-Cloud-Event: queue", work: 120, calls: [{ edge: "gw>fn", op: "POST /", value: 1, work: 260 }] },
        ],
      },
    ],
  },
  {
    id: "retry",
    label: "retry → dead letters",
    root: "queue",
    op: "max receives 2",
    focus: "queue",
    calls: [
      { edge: "queue>gw", op: "attempt 1 · 500", highlight: ["q:retry"], error: true, work: 120, calls: [{ edge: "gw>fn", op: "POST / · 500", value: 1, error: true, work: 200 }] },
      { edge: "queue>gw", op: "attempt 2 · 500", highlight: ["q:retry"], error: true, work: 120, calls: [{ edge: "gw>fn", op: "POST / · 500", value: 1, error: true, work: 200 }] },
      { edge: "queue>postgres", op: "UPDATE dead = true", highlight: ["q:dead"], work: 180 },
    ],
  },
  {
    id: "domain",
    label: "ApplyDomain",
    root: "client",
    op: "POST /taramanji.cloud.v1.ConsoleService/ApplyDomain",
    focus: "cfapi",
    calls: [
      via("api", {
        op: "Cf-Access-Jwt-Assertion · RS256",
        work: 160,
        calls: [
          { edge: "api>cfapi", op: "Access taramanji-cloud-domains + <label>", work: 260 },
          { edge: "api>repo", op: "commit prod/domains/<label>.yaml", work: 320 },
          { edge: "api>cfapi", op: "CNAME <label> → <tunnel>.cfargotunnel.com", work: 260 },
        ],
      }),
    ],
  },
  {
    id: "objects",
    label: "PUT /_objects/",
    root: "client",
    op: "PUT /_objects/<bucket>/<key>",
    focus: "storage",
    calls: [
      via("api", {
        op: "Cf-Access-Jwt-Assertion · RS256",
        work: 140,
        calls: [{ edge: "api>storage", op: "PUT :8080/b/<bucket>/<key> · Bearer", highlight: ["st:rw"], work: 320 }],
      }),
    ],
  },
  {
    id: "database",
    label: "databases",
    root: "ctl",
    op: "controller · every 20s · db-<name>",
    focus: "postgres",
    calls: [
      { edge: "ctl>postgres", op: "CREATE ROLE <name> · CREATE DATABASE <name> OWNER <name>", work: 300 },
      { edge: "ctl>redis", op: "ACL SETUSER <name> ~<name>:* -@admin -@dangerous", work: 240 },
      { edge: "ctl>fn", op: "Secret db-<name> · envFrom", work: 220 },
    ],
  },
];

export const cloudScene: ArchScene = { id: "cloud", nodes, edges, layouts: [wide, narrow], scenarios };
