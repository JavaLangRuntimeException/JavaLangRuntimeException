import type { FlowCall, FlowEdge, FlowLayout, FlowScenario, RouteSpec } from "@/shared/ui/flow";
import type { ArchNode, ArchScene } from "./types";

// taramanji cloud: 同じ kind の中の、入口（トンネル・Gateway）から分けた小さなクラウド。
//   コンソール（cloud-api）は YAML をアプリ用のリポジトリにコミットするだけで、cloud-ctl のデプロイヤーが 15 秒ごとに入れる。
//   関数は cloud-gw（API Gateway）が受け、0 台なら 1 台にしてから渡す。CDN は cloud-gw がバケット（読むだけのポート）から返す

type Routed = "console" | "api" | "cdn" | "apigw" | "bucket";

const ROUTE_LINES: Record<Routed, string[]> = {
  console: ["cloud.taramanji.com /"],
  api: ["ConsoleService/", "/_objects/"],
  cdn: ["<name>-cdn-cloud"],
  apigw: ["<name>-apigw-cloud"],
  bucket: ["<bucket>-storage-cloud"],
};

const nodes: ArchNode[] = [
  {
    id: "client",
    name: "Browser · curl",
    meta: "HTTPS",
    details: [
      ["console", "cloud.taramanji.com"],
      ["api", "<name>-apigw-cloud.taramanji.com"],
      ["cdn", "<name>-cdn-cloud.taramanji.com"],
      ["bucket", "<bucket>-storage-cloud.taramanji.com"],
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
      ["public", "*-storage-cloud"],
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
      ["routes", "HTTPRoute · console · apis · cdn · buckets"],
      ["headers", "X-Cloud-Function · X-Cloud-Bucket · X-Cloud-Api"],
      ["isolation", "from-cloud-gateway"],
    ],
  },
  ...(Object.keys(ROUTE_LINES) as Routed[]).map((id): ArchNode => ({ id: `route:${id}`, name: ROUTE_LINES[id].join(" "), variant: "route", lines: ROUTE_LINES[id] })),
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
    ],
  },
  {
    id: "fn",
    name: "function",
    meta: "taramanji-cloud-fn-<name>",
    logo: "cloud-functions",
    gauge: "replicas",
    details: [
      ["namespace", "taramanji-cloud-fn-<name>"],
      ["ingress", "cloud-gw only · NetworkPolicy"],
      ["priority", "cloud-workload · -100"],
      ["quota", "ResourceQuota apps · LimitRange"],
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
    meta: "deployer · controller",
    logo: "k8s",
    details: [
      ["mode", "CLOUD_MODE=controller"],
      ["deployer", "poll 15s · server-side apply · prune · resync 5m"],
      ["controller", "every 20s · namespace · Secret db-<name> · bucket-<name>"],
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
  { id: "envoy>gw:cdn", from: "envoy", to: "gw" },
  { id: "envoy>gw:apigw", from: "envoy", to: "gw" },
  { id: "envoy>gw:bucket", from: "envoy", to: "gw" },
  { id: "api>cfapi", from: "api", to: "cfapi", label: "HTTPS" },
  { id: "api>repo", from: "api", to: "repo", label: "commit" },
  { id: "api>storage", from: "api", to: "storage" },
  { id: "gw>storage", from: "gw", to: "storage" },
  { id: "gw>fn", from: "gw", to: "fn", label: "HTTP" },
  { id: "ctl>repo", from: "ctl", to: "repo", label: "15s" },
  { id: "ctl>fn", from: "ctl", to: "fn", label: "apply" },
  { id: "ctl>postgres", from: "ctl", to: "postgres", label: "pgx" },
  { id: "ctl>redis", from: "ctl", to: "redis", label: "RESP" },
];

const across = (from: string, to: string): RouteSpec => ({ shape: "straight", from: { node: from, side: "right", align: to }, to: { node: to, side: "left" } });
const toLeft = (from: string, to: string): RouteSpec => ({ shape: "straight", from: { node: from, side: "left", align: to }, to: { node: to, side: "right" } });
/** 高さのずれた箱どうしを、列の間の段差でつなぐ（行き先は箱の中の行の高さ） */
const lane = (from: string, at: number, to: string, row: string): RouteSpec => ({
  shape: "hvh",
  from: { node: from, side: "right", at },
  to: { node: to, side: "left", align: row },
  mid: 0.5,
});

// 広い画面: 左から Client・Cloudflare・cloudflared → Envoy（HTTPRoute の行）→ console・cloud-api・cloud-gw → ストレージ・関数・DB → 外と cloud-ctl
const wide: FlowLayout = {
  id: "wide",
  minWidth: 960,
  className: "pt-11 pb-3",
  columns: "136px 236px minmax(132px,1fr) minmax(120px,0.9fr) minmax(150px,1.15fr)",
  rows: "56px repeat(8, minmax(46px, auto)) 18px repeat(2, minmax(46px, auto))",
  columnGap: 44,
  rowGap: 8,
  place: {
    client: { col: "1", row: "1" },
    cloudflare: { col: "1", row: "3 / 6" },
    cloudflared: { col: "1", row: "7" },
    envoy: { col: "2", row: "1 / 10" },
    "route:console": { col: "2", row: "2" },
    "route:api": { col: "2", row: "3" },
    "route:cdn": { col: "2", row: "7" },
    "route:apigw": { col: "2", row: "8" },
    "route:bucket": { col: "2", row: "9" },
    console: { col: "3", row: "2" },
    api: { col: "3", row: "3 / 6" },
    gw: { col: "3", row: "7 / 10" },
    storage: { col: "4", row: "5 / 8" },
    fn: { col: "4", row: "8 / 10" },
    postgres: { col: "4", row: "11" },
    redis: { col: "4", row: "12" },
    cfapi: { col: "5", row: "3" },
    repo: { col: "5", row: "4" },
    ctl: { col: "5", row: "8 / -1" },
  },
  routes: {
    "client>cloudflare": { shape: "v", from: { node: "client", side: "bottom", at: 0.5 }, to: { node: "cloudflare", side: "top", at: 0.5 } },
    "cloudflare>cloudflared": { shape: "v", from: { node: "cloudflare", side: "bottom", at: 0.5 }, to: { node: "cloudflared", side: "top", at: 0.5 } },
    "cloudflared>envoy": { shape: "straight", from: { node: "cloudflared", side: "right" }, to: { node: "envoy", side: "left", align: "cloudflared" } },
    "envoy>console": { shape: "straight", from: { node: "route:console", side: "right" }, to: { node: "console", side: "left" } },
    "envoy>api": { shape: "straight", from: { node: "route:api", side: "right" }, to: { node: "api", side: "left", align: "route:api" } },
    "envoy>gw:cdn": { shape: "straight", from: { node: "route:cdn", side: "right" }, to: { node: "gw", side: "left", align: "route:cdn" } },
    "envoy>gw:apigw": { shape: "straight", from: { node: "route:apigw", side: "right" }, to: { node: "gw", side: "left", align: "route:apigw" } },
    "envoy>gw:bucket": { shape: "straight", from: { node: "route:bucket", side: "right" }, to: { node: "gw", side: "left", align: "route:bucket" } },
    "api>cfapi": across("api", "cfapi"),
    "api>repo": across("api", "repo"),
    "api>storage": lane("api", 0.88, "storage", "st:rw"),
    "gw>storage": lane("gw", 0.1, "storage", "st:ro"),
    "gw>fn": across("gw", "fn"),
    "ctl>repo": { shape: "v", from: { node: "ctl", side: "top", at: 0.5 }, to: { node: "repo", side: "bottom", at: 0.5 } },
    "ctl>fn": toLeft("ctl", "fn"),
    "ctl>postgres": toLeft("ctl", "postgres"),
    "ctl>redis": toLeft("ctl", "redis"),
  },
  labels: { "cloudflared>envoy": null },
  zones: [
    {
      id: "kind",
      label: "kind · taramanji-cloud",
      boxes: [
        { nodes: ["envoy", "redis"], pad: [36, 18, 14, 16] },
        { nodes: ["cloudflared"], pad: [14, 60, 14, 14] },
        { nodes: ["ctl"], pad: [14, 14, 14, 60] },
      ],
    },
  ],
};

// 狭い画面: 入口を縦に並べ、Envoy の下の線（左の余白）から console・cloud-api・cloud-gw へ。つながる先は右の列。
//   cloud-ctl は右の列の下で、リポジトリへは右の余白を通す
const narrow: FlowLayout = {
  id: "narrow",
  minWidth: 0,
  className: "mx-auto max-w-[640px] pb-3",
  columns: "18px minmax(0,1fr) 24px minmax(0,1.15fr) 14px",
  rows: "auto 24px auto 24px auto 24px auto 24px auto 10px auto auto auto auto auto auto 24px auto auto",
  rowGap: 8,
  hidden: ["route:console", "route:api", "route:cdn", "route:apigw", "route:bucket"],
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
    postgres: { col: "2", row: "18" },
    redis: { col: "2", row: "19" },
    ctl: { col: "4", row: "18 / 20" },
  },
  routes: {
    "client>cloudflare": { shape: "v", from: { node: "client", side: "bottom", at: 0.3 }, to: { node: "cloudflare", side: "top", at: 0.3 } },
    "cloudflare>cloudflared": { shape: "v", from: { node: "cloudflare", side: "bottom", at: 0.3 }, to: { node: "cloudflared", side: "top", at: 0.3 } },
    "cloudflared>envoy": { shape: "v", from: { node: "cloudflared", side: "bottom", at: 0.3 }, to: { node: "envoy", side: "top", at: 0.3 } },
    "envoy>console": { shape: "vh", from: { node: "envoy", side: "bottom", px: 9 }, to: { node: "console", side: "left" } },
    "envoy>api": { shape: "vh", from: { node: "envoy", side: "bottom", px: 9 }, to: { node: "api", side: "left", at: 0.2 } },
    "envoy>gw:cdn": { shape: "vh", from: { node: "envoy", side: "bottom", px: 9 }, to: { node: "gw", side: "left", at: 0.25 } },
    "envoy>gw:apigw": { shape: "vh", from: { node: "envoy", side: "bottom", px: 9 }, to: { node: "gw", side: "left", at: 0.5 } },
    "envoy>gw:bucket": { shape: "vh", from: { node: "envoy", side: "bottom", px: 9 }, to: { node: "gw", side: "left", at: 0.75 } },
    "api>cfapi": across("api", "cfapi"),
    "api>repo": across("api", "repo"),
    "api>storage": lane("api", 0.9, "storage", "st:rw"),
    "gw>storage": lane("gw", 0.1, "storage", "st:ro"),
    "gw>fn": { shape: "hvh", from: { node: "gw", side: "right", at: 0.55 }, to: { node: "fn", side: "left" }, mid: 0.5 },
    "ctl>fn": { shape: "v", from: { node: "ctl", side: "top", at: 0.5 }, to: { node: "fn", side: "bottom", at: 0.5 } },
    "ctl>repo": { shape: "bracket", from: { node: "ctl", side: "right" }, to: { node: "repo", side: "right" }, offset: 11 },
    "ctl>postgres": toLeft("ctl", "postgres"),
    "ctl>redis": toLeft("ctl", "redis"),
  },
  labels: {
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
function via(route: Routed, edge: string, call: Omit<FlowCall, "edge">, access = true): FlowCall {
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
        calls: [{ edge: "cloudflared>envoy", op: `HTTPRoute ${ROUTE_LINES[route][0]}`, highlight: [`route:${route}`], work: 100, calls: [{ edge, ...call }] }],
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
      via("api", "envoy>api", {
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
      via("apigw", "envoy>gw:apigw", {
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
    calls: [via("apigw", "envoy>gw:apigw", { op: "429 · Retry-After: 1", highlight: ["gw:rate"], error: true, work: 160 })],
  },
  {
    id: "cdn",
    label: "<name>-cdn-cloud",
    root: "client",
    op: "GET https://<name>-cdn-cloud.taramanji.com/index.html",
    focus: "storage",
    calls: [
      via("cdn", "envoy>gw:cdn", {
        op: "X-Cloud-Bucket · cache",
        highlight: ["cf:cache"],
        work: 120,
        calls: [{ edge: "gw>storage", op: "GET :8081/<bucket>/index.html", highlight: ["st:ro"], work: 200 }],
        after: 60,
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
      via("api", "envoy>api", {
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
