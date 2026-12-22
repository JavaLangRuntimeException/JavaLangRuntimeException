import type { FlowCall, FlowEdge, FlowLayout, FlowScenario, RouteSpec } from "@/shared/ui/flow";
import type { ArchNode, ArchScene } from "./types";

// リクエストの通り道: ブラウザ → Cloudflare → cloudflared → Envoy Gateway → 各サービス → Redis・外部 API
// 箱の中身・版・ルートは deploy/k8s と backend の実装から写したもの

const ROUTED = ["web", "identity", "content", "reservation", "worklocation", "inquiry", "calendarsync", "analytics"] as const;

const ROUTE_LINES: Record<(typeof ROUTED)[number], string[]> = {
  web: ["/"],
  identity: ["/api/auth/", "IdentityService/"],
  content: ["ContentService/"],
  reservation: ["ReservationService/"],
  worklocation: ["WorkLocationService/"],
  inquiry: ["InquiryService/"],
  calendarsync: ["gws.taramanji.com", "CalendarSyncService/"],
  analytics: ["/api/metrics/pageview"],
};

const GO_IMAGE: [string, string] = ["image", "distroless/static-debian12:nonroot"];
const GO_BASE: [string, string] = ["runtime", "Go 1.27 · connect-go 1.21"];
const GO_APM: [string, string] = ["apm", "dd-trace-go v2 · slog JSON"];

const nodes: ArchNode[] = [
  {
    id: "browser",
    name: "Browser",
    meta: "React 19 SPA",
    logo: "react",
    details: [
      ["ui", "React 19.2 · Tailwind CSS 4.3"],
      ["build", "Vite 8.3 · TypeScript 6.0"],
      ["router", "React Router 8.4"],
      ["rpc", "connect-web 2.2 · JSON"],
      ["state", "TanStack Query 5 · jotai 3 · zod 4"],
      ["rum", "@datadog/browser-rum 7.15"],
    ],
  },
  {
    id: "cloudflare",
    name: "Cloudflare",
    logo: "cloudflare",
    external: true,
    rows: [
      { id: "cf:dns", label: "DNS · TLS" },
      { id: "cf:access", label: "Access" },
      { id: "cf:workers", label: "Workers" },
      { id: "cf:tunnel", label: "Tunnel" },
    ],
    details: [
      ["dns", "taramanji.com · gws.taramanji.com"],
      ["tls", "Universal SSL"],
      ["access", "/admin · stg · dev"],
      ["workers", "taramanji-maintenance · 502/530 → 503"],
      ["tunnel", "taramanji-onprem"],
    ],
  },
  {
    id: "cloudflared",
    name: "cloudflared",
    meta: "2026.9.3 ×2",
    logo: "cloudflare",
    details: [
      ["image", "cloudflare/cloudflared:2026.9.3"],
      ["ns", "cloudflared"],
      ["replicas", "2"],
      ["origin", "taramanji-gateway.envoy-gateway-system:80"],
    ],
  },
  {
    id: "envoy",
    name: "Envoy Gateway",
    meta: "v1.9.2 · ×2",
    logo: "envoy",
    variant: "panel",
    details: [
      ["helm", "gateway-helm v1.9.2"],
      ["api", "Gateway API · HTTPRoute"],
      ["replicas", "2"],
      ["upstream", "h2c · appProtocol kubernetes.io/h2c"],
      ["client ip", "Cf-Connecting-Ip"],
      ["timeout", "60s · 95s calendarsync"],
      ["log", "JSON access log"],
    ],
  },
  ...ROUTED.map((id): ArchNode => ({ id: `route:${id}`, name: ROUTE_LINES[id].join(" "), variant: "route", lines: ROUTE_LINES[id] })),
  {
    id: "web",
    name: "web",
    meta: "nginx 1.30",
    logo: "nginx",
    details: [
      ["image", "nginx:1.30.7-alpine"],
      ["build", "node:24-alpine · vite build"],
      ["ns", "taramanji"],
      ["replicas", "HPA 2–4"],
      ["serves", "/index.html · /assets/*"],
    ],
  },
  {
    id: "identity",
    name: "identity",
    meta: "golang-jwt v5",
    logo: "go",
    details: [
      ["rpc", "GetSession"],
      ["http", "/api/auth/signin/access · /api/auth/signout"],
      ["verify", "Cf-Access-Jwt-Assertion · RS256"],
      ["session", "taramanji_session · HS256"],
      GO_BASE,
      GO_IMAGE,
      ["replicas", "2"],
    ],
  },
  {
    id: "content",
    name: "content",
    meta: "goquery · go-redis",
    logo: "go",
    details: [
      ["rpc", "ListQiitaItems · ScrapeQiitaProfile · ScrapeQiitaArticleLinks · ListConnpassEvents · ListOrcidWorks · GetOgp"],
      ["packages", "goquery 1.13 · go-redis v9"],
      ["cache", "db1 · orcid 1h · ogp 1y"],
      GO_BASE,
      GO_APM,
      ["replicas", "HPA 2–4"],
    ],
  },
  {
    id: "reservation",
    name: "reservation",
    meta: "x/oauth2",
    logo: "go",
    details: [
      ["rpc", "CreateReservation · GetReservation · CancelReservation · GetBusy · ResolveMapsUrl · ReserveResearch · ListIcalSources"],
      ["google", "service account · domain-wide delegation"],
      ["calls", "worklocation · Calendar API v3 · iCal · maps.app.goo.gl"],
      GO_BASE,
      ["replicas", "HPA 2–4"],
    ],
  },
  {
    id: "worklocation",
    name: "worklocation",
    meta: "go-redis v9",
    logo: "go",
    details: [
      ["rpc", "ListWorkLocations · SetWorkLocations · DeleteWorkLocation · GetWorkLocation"],
      ["redis", "db0 · workLocations:rec:*"],
      GO_BASE,
      ["replicas", "2"],
    ],
  },
  {
    id: "inquiry",
    name: "inquiry",
    meta: "x/time/rate",
    logo: "go",
    details: [
      ["rpc", "SubmitContact · SubmitQuestionnaire · SendAdminEmail"],
      ["rate limit", "Cf-Connecting-Ip · rate_limited"],
      ["calls", "notification · gRPC"],
      GO_BASE,
      ["replicas", "2"],
    ],
  },
  {
    id: "notification",
    name: "notification",
    meta: "aws-sdk-go-v2",
    logo: "go",
    details: [
      ["rpc", "SendEmail"],
      ["ses", "SendRawEmail · ap-northeast-1"],
      ["from", "noreply@taramanji.com"],
      ["exposure", "cluster only · NetworkPolicy"],
      GO_BASE,
      ["replicas", "2"],
    ],
  },
  {
    id: "cron",
    name: "CronJob",
    meta: "curl 8.16 · */5",
    logo: "k8s",
    details: [
      ["image", "curlimages/curl:8.16.0"],
      ["jobs", "calendarsync-run · calendarsync-remind"],
      ["schedule", "*/5 * * * *"],
      ["auth", "Authorization: Bearer"],
    ],
  },
  {
    id: "calendarsync",
    name: "calendarsync",
    meta: "x/oauth2 · AES-GCM",
    logo: "go",
    details: [
      ["rpc", "GetStatus · RunSync · RunReminder · UpdateSettings · Disconnect"],
      ["http", "/api/calendar-sync/*"],
      ["host", "gws.taramanji.com"],
      ["tokens", "OAuth 2.0 · AES-GCM"],
      ["redis", "db2 · cal_sync:*"],
      GO_BASE,
      ["replicas", "2"],
    ],
  },
  {
    id: "analytics",
    name: "analytics",
    meta: "datadog-go v5",
    logo: "go",
    details: [
      ["http", "POST /api/metrics/pageview"],
      ["metric", "web.pageviews · page · site"],
      ["packages", "datadog-go v5 · DogStatsD"],
      GO_BASE,
      ["replicas", "2"],
    ],
  },
  ...(
    [
      ["redis-db1", "db1", "content"],
      ["redis-db0", "db0", "worklocation"],
      ["redis-db2", "db2", "calendarsync"],
    ] as const
  ).map(
    ([id, db, owner]): ArchNode => ({
      id,
      name: "redis-0",
      meta: db,
      trace: `redis-0 ${db}`,
      logo: "redis",
      details: [
        ["client", owner],
        ["image", "redis:8.2-alpine"],
        ["kind", "StatefulSet · ns data"],
        ["persistence", "AOF"],
        ["acl", "user per service"],
        ["db", "0 worklocation · 1 content · 2 calendarsync"],
      ],
    }),
  ),
  {
    id: "agent",
    name: "Datadog Agent",
    meta: "8125/udp · 8126",
    logo: "datadog",
    details: [
      ["ns", "datadog"],
      ["dogstatsd", "8125/udp"],
      ["apm", "8126"],
      ["logs", "container stdout"],
      ["site", "us5.datadoghq.com"],
    ],
  },
  {
    id: "ext-access",
    name: "Cloudflare Access",
    meta: "certs · RS256",
    logo: "cloudflare",
    external: true,
    details: [
      ["keys", "/cdn-cgi/access/certs"],
      ["alg", "RS256"],
      ["checks", "iss · aud · exp"],
    ],
  },
  {
    id: "ext-sources",
    name: "Sources",
    external: true,
    rows: [
      { id: "src:qiita", label: "qiita.com" },
      { id: "src:connpass", label: "connpass.com" },
      { id: "src:orcid", label: "pub.orcid.org" },
    ],
    details: [
      ["qiita", "api/v2/users/{id}/items"],
      ["connpass", "user/{id}/open/ · goquery"],
      ["orcid", "v3.0/{id}/works"],
    ],
  },
  {
    id: "ext-gcal",
    name: "Google Calendar",
    meta: "calendar/v3 · Meet",
    external: true,
    details: [
      ["api", "www.googleapis.com/calendar/v3"],
      ["auth", "service account · domain-wide delegation"],
      ["meet", "conferenceDataVersion=1"],
    ],
  },
  {
    id: "ext-ses",
    name: "Amazon SES",
    meta: "ap-northeast-1",
    logo: "ses",
    external: true,
    details: [
      ["api", "SendRawEmail"],
      ["region", "ap-northeast-1"],
    ],
  },
  {
    id: "ext-google",
    name: "Google",
    meta: "Calendar · Tasks",
    external: true,
    details: [
      ["calendar", "www.googleapis.com/calendar/v3"],
      ["tasks", "tasks.googleapis.com/tasks/v1"],
      ["auth", "OAuth 2.0 · openidconnect userinfo"],
      ["scopes", "calendar.events · tasks.readonly"],
    ],
  },
  {
    id: "ext-discord",
    name: "Discord",
    meta: "webhook",
    external: true,
    details: [["api", "discord.com/api/webhooks"]],
  },
  {
    id: "ext-datadog",
    name: "Datadog",
    meta: "us5",
    logo: "datadog",
    external: true,
    details: [
      ["site", "us5.datadoghq.com"],
      ["products", "APM · Metrics · Logs · RUM · Monitors"],
    ],
  },
];

const edges: FlowEdge[] = [
  { id: "browser>cloudflare", from: "browser", to: "cloudflare", label: "HTTPS" },
  { id: "cloudflare>cloudflared", from: "cloudflare", to: "cloudflared", label: "QUIC" },
  { id: "cloudflared>envoy", from: "cloudflared", to: "envoy", label: "HTTP/1.1" },
  ...ROUTED.map((id): FlowEdge => ({ id: `envoy>${id}`, from: "envoy", to: id })),
  { id: "identity>ext-access", from: "identity", to: "ext-access", label: "HTTPS" },
  { id: "content>redis-db1", from: "content", to: "redis-db1", label: "RESP" },
  { id: "content>ext-sources", from: "content", to: "ext-sources", label: "HTTPS" },
  { id: "reservation>worklocation", from: "reservation", to: "worklocation", label: "gRPC" },
  { id: "reservation>ext-gcal", from: "reservation", to: "ext-gcal", label: "HTTPS" },
  { id: "worklocation>redis-db0", from: "worklocation", to: "redis-db0", label: "RESP" },
  { id: "inquiry>notification", from: "inquiry", to: "notification", label: "gRPC" },
  { id: "notification>ext-ses", from: "notification", to: "ext-ses", label: "HTTPS" },
  { id: "cron>calendarsync", from: "cron", to: "calendarsync", label: "Connect" },
  { id: "calendarsync>redis-db2", from: "calendarsync", to: "redis-db2", label: "RESP" },
  { id: "calendarsync>ext-google", from: "calendarsync", to: "ext-google", label: "HTTPS" },
  { id: "calendarsync>ext-discord", from: "calendarsync", to: "ext-discord", label: "HTTPS" },
  { id: "analytics>agent", from: "analytics", to: "agent", label: "UDP" },
  { id: "agent>ext-datadog", from: "agent", to: "ext-datadog", label: "HTTPS" },
];

/** 左の箱の右辺から、右の箱の中心の高さで、まっすぐ右へ */
const across = (from: string, to: string): RouteSpec => ({
  shape: "straight",
  from: { node: from, side: "right", align: to },
  to: { node: to, side: "left" },
});
/** 上の箱の下辺から、下の箱の上辺へまっすぐ */
const down = (from: string, to: string, at = 0.72): RouteSpec => ({
  shape: "v",
  from: { node: from, side: "bottom", at },
  to: { node: to, side: "top", at },
});

const deps: [string, string][] = [
  ["identity", "ext-access"],
  ["content", "redis-db1"],
  ["content", "ext-sources"],
  ["reservation", "ext-gcal"],
  ["worklocation", "redis-db0"],
  ["notification", "ext-ses"],
  ["calendarsync", "redis-db2"],
  ["calendarsync", "ext-google"],
  ["calendarsync", "ext-discord"],
  ["analytics", "agent"],
];

// 広い画面: 左から 端末・Cloudflare | Envoy | サービス | クラスター内のデータ | インターネット
//   行: 1 見出し / 2 web / 3 identity / 4-5 content / 6 reservation / 7 間 / 8 worklocation / 9 inquiry / 10 間
//       11 notification / 12 CronJob / 13 間 / 14-16 calendarsync / 17 analytics
const wide: FlowLayout = {
  id: "wide",
  minWidth: 960,
  className: "pt-11 pb-3",
  columns: "136px 236px minmax(132px,1fr) minmax(120px,0.9fr) minmax(150px,1.15fr)",
  rows: [
    "56px",
    "repeat(5, minmax(46px, auto))",
    "24px",
    "repeat(2, minmax(46px, auto))",
    "24px",
    "repeat(2, minmax(46px, auto))",
    "24px",
    "repeat(4, minmax(46px, auto))",
  ].join(" "),
  columnGap: 44,
  rowGap: 8,
  place: {
    browser: { col: "1", row: "1" },
    cloudflare: { col: "1", row: "3 / 6" },
    cloudflared: { col: "1", row: "8" },
    envoy: { col: "2", row: "1 / -1" },
    "route:web": { col: "2", row: "2" },
    "route:identity": { col: "2", row: "3" },
    "route:content": { col: "2", row: "4" },
    "route:reservation": { col: "2", row: "6" },
    "route:worklocation": { col: "2", row: "8" },
    "route:inquiry": { col: "2", row: "9" },
    "route:calendarsync": { col: "2", row: "14" },
    "route:analytics": { col: "2", row: "17" },
    web: { col: "3", row: "2" },
    identity: { col: "3", row: "3" },
    content: { col: "3", row: "4 / 6" },
    reservation: { col: "3", row: "6" },
    worklocation: { col: "3", row: "8" },
    inquiry: { col: "3", row: "9" },
    notification: { col: "3", row: "11" },
    cron: { col: "3", row: "12" },
    calendarsync: { col: "3", row: "14 / 17" },
    analytics: { col: "3", row: "17" },
    "redis-db1": { col: "4", row: "4" },
    "redis-db0": { col: "4", row: "8" },
    "redis-db2": { col: "4", row: "14" },
    agent: { col: "4", row: "17" },
    "ext-access": { col: "5", row: "3" },
    "ext-sources": { col: "5", row: "4 / 6" },
    "ext-gcal": { col: "5", row: "6" },
    "ext-ses": { col: "5", row: "11" },
    "ext-google": { col: "5", row: "15" },
    "ext-discord": { col: "5", row: "16" },
    "ext-datadog": { col: "5", row: "17" },
  },
  routes: {
    ...Object.fromEntries(
      ROUTED.map((id) => [`envoy>${id}`, { shape: "straight", from: { node: `route:${id}`, side: "right" }, to: { node: id, side: "left" } } satisfies RouteSpec]),
    ),
    ...Object.fromEntries(deps.map(([a, b]) => [`${a}>${b}`, across(a, b)])),
    "agent>ext-datadog": across("agent", "ext-datadog"),
    "reservation>worklocation": down("reservation", "worklocation"),
    "inquiry>notification": down("inquiry", "notification"),
    "cron>calendarsync": down("cron", "calendarsync"),
  },
  labels: { "cloudflared>envoy": null, "agent>ext-datadog": null },
  zones: [
    {
      id: "kind",
      label: "kind v1.34 · Mac mini M4",
      boxes: [
        { nodes: ["envoy", "web", "analytics", "redis-db1", "agent"], pad: [36, 18, 14, 16] },
        { nodes: ["cloudflared"], pad: [14, 60, 14, 14] },
      ],
    },
  ],
};

// 狭い画面: 上から 端末 → Cloudflare → cloudflared → Envoy、その下に左の線（バス）からサービスへ。右の列に依存先
//   列: 1 バス / 2 サービス / 3 間 / 4 依存先
const narrow: FlowLayout = {
  id: "narrow",
  minWidth: 0,
  className: "mx-auto max-w-[640px] pb-3",
  columns: "18px minmax(0,1fr) 24px minmax(0,1.15fr)",
  rows: [
    "auto 30px auto 30px auto 30px auto 16px",
    "repeat(6, minmax(44px, auto))",
    "24px",
    "repeat(2, minmax(44px, auto))",
    "24px",
    "repeat(2, minmax(44px, auto))",
    "24px",
    "repeat(4, minmax(44px, auto))",
    "24px",
    "minmax(44px, auto)",
  ].join(" "),
  rowGap: 8,
  hidden: ROUTED.map((id) => `route:${id}`),
  place: {
    browser: { col: "1 / -1", row: "1" },
    cloudflare: { col: "1 / -1", row: "3" },
    cloudflared: { col: "1 / -1", row: "5" },
    envoy: { col: "1 / -1", row: "7" },
    web: { col: "2", row: "9" },
    identity: { col: "2", row: "10" },
    content: { col: "2", row: "11 / 14" },
    reservation: { col: "2", row: "14" },
    worklocation: { col: "2", row: "16" },
    inquiry: { col: "2", row: "17" },
    notification: { col: "2", row: "19" },
    cron: { col: "2", row: "20" },
    calendarsync: { col: "2", row: "22 / 25" },
    analytics: { col: "2", row: "25" },
    "ext-access": { col: "4", row: "10" },
    "redis-db1": { col: "4", row: "11" },
    "ext-sources": { col: "4", row: "12 / 14" },
    "ext-gcal": { col: "4", row: "14" },
    "redis-db0": { col: "4", row: "16" },
    "ext-ses": { col: "4", row: "19" },
    "redis-db2": { col: "4", row: "22" },
    "ext-google": { col: "4", row: "23" },
    "ext-discord": { col: "4", row: "24" },
    agent: { col: "4", row: "25" },
    "ext-datadog": { col: "4", row: "27" },
  },
  routes: {
    ...Object.fromEntries(
      ROUTED.map((id) => [`envoy>${id}`, { shape: "vh", from: { node: "envoy", side: "bottom", px: 9 }, to: { node: id, side: "left" } } satisfies RouteSpec]),
    ),
    ...Object.fromEntries(deps.map(([a, b]) => [`${a}>${b}`, across(a, b)])),
    "agent>ext-datadog": down("agent", "ext-datadog", 0.5),
    "reservation>worklocation": down("reservation", "worklocation", 0.62),
    "inquiry>notification": down("inquiry", "notification", 0.62),
    "cron>calendarsync": down("cron", "calendarsync", 0.62),
  },
  // サービスと依存先の間は狭いので、線の文字は縦の線だけに付ける
  labels: Object.fromEntries(deps.map(([a, b]) => [`${a}>${b}`, null])),
};

/** ブラウザから Envoy を通ってサービスに届くまで（Cloudflare・cloudflared・Envoy の区間を含む） */
function viaEdge(service: (typeof ROUTED)[number], match: string, call: Omit<FlowCall, "edge">, access = false): FlowCall {
  return {
    edge: "browser>cloudflare",
    op: access ? "Access · CF_Authorization" : "TLS · proxy",
    highlight: access ? ["cf:dns", "cf:access"] : ["cf:dns"],
    work: 110,
    calls: [
      {
        edge: "cloudflare>cloudflared",
        op: "Tunnel taramanji-onprem",
        highlight: ["cf:tunnel"],
        work: 80,
        calls: [
          {
            edge: "cloudflared>envoy",
            op: `HTTPRoute ${match}`,
            highlight: [`route:${service}`],
            work: 100,
            calls: [{ edge: `envoy>${service}`, ...call }],
          },
        ],
      },
    ],
  };
}

const scenarios: FlowScenario[] = [
  {
    id: "page",
    label: "GET /",
    root: "browser",
    op: "GET /",
    focus: "web",
    calls: [viaEdge("web", "PathPrefix /", { op: "try_files → /index.html", work: 220 })],
  },
  {
    id: "qiita",
    label: "ListQiitaItems",
    root: "browser",
    op: "POST ContentService/ListQiitaItems",
    focus: "content",
    calls: [
      viaEdge("content", "PathPrefix ContentService/", {
        op: "ListQiitaItems",
        calls: [{ edge: "content>ext-sources", op: "GET qiita.com/api/v2/users/{id}/items", highlight: ["src:qiita"], work: 420 }],
      }),
    ],
  },
  {
    id: "orcid",
    label: "ListOrcidWorks",
    root: "browser",
    op: "POST ContentService/ListOrcidWorks",
    focus: "redis-db1",
    calls: [
      viaEdge("content", "PathPrefix ContentService/", {
        op: "ListOrcidWorks",
        calls: [
          { edge: "content>redis-db1", op: "GET content:orcid:{id} → nil", work: 60 },
          { edge: "content>ext-sources", op: "GET pub.orcid.org/v3.0/{id}/works", highlight: ["src:orcid"], work: 480 },
          { edge: "content>redis-db1", op: "SET content:orcid:{id} EX 3600", work: 60 },
        ],
      }),
    ],
  },
  {
    id: "reserve",
    label: "CreateReservation",
    root: "browser",
    op: "POST ReservationService/CreateReservation",
    focus: "reservation",
    calls: [
      viaEdge("reservation", "PathPrefix ReservationService/", {
        op: "CreateReservation",
        after: 120,
        calls: [
          {
            edge: "reservation>worklocation",
            op: "gRPC GetWorkLocation",
            calls: [{ edge: "worklocation>redis-db0", op: "GET workLocations:rec:{date}", work: 60 }],
          },
          { edge: "reservation>ext-gcal", op: "POST calendars/{id}/events · Meet", work: 520 },
        ],
      }),
    ],
  },
  {
    id: "location",
    label: "ListWorkLocations",
    root: "browser",
    op: "POST WorkLocationService/ListWorkLocations",
    focus: "worklocation",
    calls: [
      viaEdge("worklocation", "PathPrefix WorkLocationService/", {
        op: "ListWorkLocations",
        calls: [{ edge: "worklocation>redis-db0", op: "SCAN workLocations:rec:* · MGET", work: 120 }],
      }),
    ],
  },
  {
    id: "contact",
    label: "SubmitContact",
    root: "browser",
    op: "POST InquiryService/SubmitContact",
    focus: "notification",
    calls: [
      viaEdge("inquiry", "PathPrefix InquiryService/", {
        op: "SubmitContact · rate limit",
        calls: [
          {
            edge: "inquiry>notification",
            op: "gRPC SendEmail · admin",
            calls: [{ edge: "notification>ext-ses", op: "SendRawEmail", work: 360 }],
          },
          {
            edge: "inquiry>notification",
            op: "gRPC SendEmail · auto-reply",
            calls: [{ edge: "notification>ext-ses", op: "SendRawEmail", work: 360 }],
          },
        ],
      }),
    ],
  },
  {
    id: "pageview",
    label: "pageview",
    root: "browser",
    op: "sendBeacon /api/metrics/pageview",
    focus: "analytics",
    calls: [
      viaEdge("analytics", "Exact /api/metrics/pageview", {
        op: "count web.pageviews",
        work: 90,
        calls: [
          {
            edge: "analytics>agent",
            op: "web.pageviews:1|c",
            oneway: true,
            work: 700,
            calls: [{ edge: "agent>ext-datadog", op: "flush · us5", oneway: true, work: 400 }],
          },
        ],
      }),
    ],
  },
  {
    id: "signin",
    label: "signin/access",
    root: "browser",
    op: "GET /api/auth/signin/access",
    focus: "identity",
    calls: [
      viaEdge(
        "identity",
        "PathPrefix /api/auth/",
        {
          op: "verify RS256 → taramanji_session",
          after: 100,
          calls: [{ edge: "identity>ext-access", op: "GET /cdn-cgi/access/certs", work: 260 }],
        },
        true,
      ),
    ],
  },
  {
    id: "sync",
    label: "RunSync",
    root: "cron",
    op: "*/5 calendarsync-run",
    focus: "calendarsync",
    calls: [
      {
        edge: "cron>calendarsync",
        op: "RunSync",
        calls: [
          { edge: "calendarsync>redis-db2", op: "SET cal_sync:lock NX EX 600", work: 60 },
          { edge: "calendarsync>ext-google", op: "events.list · tasks.list", work: 420 },
          { edge: "calendarsync>ext-google", op: "events.insert · events.patch", work: 360 },
          { edge: "calendarsync>redis-db2", op: "SET cal_sync:last_run", work: 60 },
        ],
      },
    ],
  },
  {
    id: "remind",
    label: "RunReminder",
    root: "cron",
    op: "*/5 calendarsync-remind",
    focus: "calendarsync",
    calls: [
      {
        edge: "cron>calendarsync",
        op: "RunReminder",
        calls: [
          { edge: "calendarsync>ext-google", op: "events.list", work: 380 },
          { edge: "calendarsync>redis-db2", op: "SET cal_sync:reminded:{key} NX EX 3600", work: 60 },
          { edge: "calendarsync>ext-discord", op: "POST /api/webhooks/{id}", work: 300 },
        ],
      },
    ],
  },
];

export const requestScene: ArchScene = { id: "request", nodes, edges, layouts: [wide, narrow], scenarios };
