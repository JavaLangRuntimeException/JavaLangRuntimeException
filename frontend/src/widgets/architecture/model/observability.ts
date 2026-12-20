import type { FlowCall, FlowEdge, FlowLayout, FlowScenario, RouteSpec } from "@/shared/ui/flow";
import type { ArchNode, ArchScene } from "./types";

// 見張り方: ブラウザ（RUM）と Go サービス（APM・DogStatsD・slog）→ Datadog Agent → Datadog us5。
//   モニターは webhook で Cloudflare Workers（taramanji-uptime）へ。Workers は毎分サイトを叩き、2 回続けて落ちたら SES と Discord へ

const nodes: ArchNode[] = [
  {
    id: "browser",
    name: "Browser",
    meta: "browser-rum 7.15",
    logo: "datadog",
    details: [
      ["package", "@datadog/browser-rum 7.15"],
      ["tracing", "traceparent · tracecontext · datadog"],
      ["privacy", "mask-user-input"],
      ["sample", "session 100% · replay 0%"],
    ],
  },
  {
    id: "envoy",
    name: "Envoy Gateway",
    meta: "access log",
    logo: "envoy",
    details: [
      ["log", "stdout · JSON · client_ip ← Cf-Connecting-Ip"],
      ["metric", "envoy.cluster.upstream_rq"],
      ["SLO", "non-5xx 99.5% · 30d"],
    ],
  },
  {
    id: "service",
    name: "Go service",
    meta: "dd-trace-go v2",
    logo: "go",
    rows: [
      { id: "svc:apm", label: "spans" },
      { id: "svc:statsd", label: "metrics" },
      { id: "svc:log", label: "slog JSON" },
    ],
    details: [
      ["trace", "dd-trace-go v2.10 · DD_AGENT_HOST:8126"],
      ["metrics", "datadog-go v5.9 · 8125/udp"],
      ["log", "slog JSON · dd.trace_id · dd.span_id"],
    ],
  },
  {
    id: "agent",
    name: "Datadog Agent",
    meta: "DaemonSet",
    logo: "datadog",
    rows: [
      { id: "agent:apm", label: "8126/tcp" },
      { id: "agent:statsd", label: "8125/udp" },
      { id: "agent:log", label: "/var/log/pods" },
    ],
    details: [
      ["namespace", "datadog"],
      ["apm", "portEnabled · 8126"],
      ["dogstatsd", "useHostPort · originDetection"],
      ["logs", "containerCollectAll · containerIncludeLogs"],
      ["cluster agent", "http_check · kube-state-metrics · events"],
    ],
  },
  {
    id: "datadog",
    name: "Datadog",
    meta: "us5.datadoghq.com",
    logo: "datadog",
    external: true,
    rows: [
      { id: "dd:apm", label: "APM" },
      { id: "dd:metrics", label: "Metrics" },
      { id: "dd:logs", label: "Logs" },
      { id: "dd:rum", label: "RUM" },
      { id: "dd:monitors", label: "Monitors" },
    ],
    details: [
      ["site", "us5.datadoghq.com"],
      ["cluster", "taramanji-kind"],
      ["monitors", "monitors.py · @webhook-taramanji-mail"],
      ["pipelines", "log_pipelines.py"],
      ["dashboard", "dashboard.py"],
    ],
  },
  {
    id: "worker",
    name: "taramanji-uptime",
    meta: "Cloudflare Workers",
    logo: "workers",
    external: true,
    rows: [
      { id: "w:cron", label: "cron * * * * *" },
      { id: "w:hook", label: "POST /datadog" },
      { id: "w:kv", label: "KV" },
    ],
    details: [
      ["cron", "* * * * *"],
      ["threshold", "FAIL_THRESHOLD 2"],
      ["timeout", "10s · redirect manual"],
      ["webhook", "/datadog · ?to=mail · ?to=discord"],
    ],
  },
  {
    id: "targets",
    name: "taramanji.com",
    meta: "gws.taramanji.com",
    logo: "cloudflare",
    details: [
      ["GET", "https://taramanji.com/"],
      ["GET", "https://gws.taramanji.com/admin"],
      ["down", "5xx · connect error · timeout"],
    ],
  },
  {
    id: "ses",
    name: "Amazon SES",
    meta: "SendRawEmail",
    logo: "ses",
    external: true,
    details: [
      ["action", "SendRawEmail · 2010-12-01"],
      ["from", "noreply@taramanji.com"],
    ],
  },
  {
    id: "discord",
    name: "Discord",
    meta: "webhook",
    external: true,
    details: [["url", "discord.com/api/webhooks/"]],
  },
];

const edges: FlowEdge[] = [
  { id: "browser>envoy", from: "browser", to: "envoy", label: "traceparent" },
  { id: "browser>datadog", from: "browser", to: "datadog", label: "RUM" },
  { id: "envoy>service", from: "envoy", to: "service", label: "h2c" },
  { id: "service>agent:apm", from: "service", to: "agent", label: "APM" },
  { id: "service>agent:statsd", from: "service", to: "agent", label: "UDP" },
  { id: "service>agent:log", from: "service", to: "agent", label: "stdout" },
  { id: "agent>datadog:apm", from: "agent", to: "datadog", label: "HTTPS" },
  { id: "agent>datadog:metrics", from: "agent", to: "datadog" },
  { id: "agent>datadog:logs", from: "agent", to: "datadog" },
  { id: "datadog>worker", from: "datadog", to: "worker", label: "webhook" },
  { id: "worker>targets", from: "worker", to: "targets", label: "GET" },
  { id: "worker>ses", from: "worker", to: "ses", label: "HTTPS" },
  { id: "worker>discord", from: "worker", to: "discord" },
];

/** 行どうしを横につなぐ（行の高さがずれていても段差で吸収する） */
const lane = (from: string, to: string): RouteSpec => ({ shape: "hvh", from: { node: from, side: "right" }, to: { node: to, side: "left" }, mid: 0.5 });
const down = (from: string, to: string, at = 0.5): RouteSpec => ({ shape: "v", from: { node: from, side: "bottom", at }, to: { node: to, side: "top", at } });

// 広い画面: 上の段 Browser → Envoy → service ═ Agent ═ Datadog（3 本の線）。下の段に Workers と送り先
const wide: FlowLayout = {
  id: "wide",
  minWidth: 960,
  className: "pt-14 pb-3",
  columns: "repeat(5, minmax(0, 1fr))",
  rows: "auto 44px auto auto",
  columnGap: 44,
  rowGap: 10,
  place: {
    browser: { col: "1", row: "1", align: "start" },
    envoy: { col: "2", row: "1", align: "start" },
    service: { col: "3", row: "1", align: "start" },
    agent: { col: "4", row: "1", align: "start" },
    datadog: { col: "5", row: "1", align: "start" },
    targets: { col: "3", row: "3 / span 2", align: "center" },
    worker: { col: "4", row: "3 / span 2" },
    ses: { col: "5", row: "3", align: "center" },
    discord: { col: "5", row: "4", align: "center" },
  },
  routes: {
    "browser>envoy": { shape: "straight", from: { node: "browser", side: "right", px: 22 }, to: { node: "envoy", side: "left", px: 22 } },
    "browser>datadog": { shape: "bracket", from: { node: "browser", side: "top" }, to: { node: "datadog", side: "top" }, offset: 48 },
    "envoy>service": { shape: "straight", from: { node: "envoy", side: "right", px: 22 }, to: { node: "service", side: "left", px: 22 } },
    "service>agent:apm": lane("svc:apm", "agent:apm"),
    "service>agent:statsd": lane("svc:statsd", "agent:statsd"),
    "service>agent:log": lane("svc:log", "agent:log"),
    "agent>datadog:apm": lane("agent:apm", "dd:apm"),
    "agent>datadog:metrics": lane("agent:statsd", "dd:metrics"),
    "agent>datadog:logs": lane("agent:log", "dd:logs"),
    "datadog>worker": { shape: "hv", from: { node: "datadog", side: "left", align: "dd:monitors" }, to: { node: "worker", side: "top", at: 0.8 } },
    "worker>targets": { shape: "straight", from: { node: "worker", side: "left", align: "targets" }, to: { node: "targets", side: "right" } },
    "worker>ses": { shape: "straight", from: { node: "worker", side: "right", align: "ses" }, to: { node: "ses", side: "left" } },
    "worker>discord": { shape: "straight", from: { node: "worker", side: "right", align: "discord" }, to: { node: "discord", side: "left" } },
  },
  labels: {
    "browser>envoy": null,
    "service>agent:apm": null,
    "service>agent:statsd": null,
    "service>agent:log": null,
    "datadog>worker": { text: "webhook", seg: 0, side: "below" },
    "worker>ses": null,
  },
  zones: [{ id: "kind", label: "kind", boxes: [{ nodes: ["envoy", "agent"], pad: [36, 16, 14, 16] }] }],
};

// 狭い画面: 縦に 1 列。RUM の線は右の余白を通す
const narrow: FlowLayout = {
  id: "narrow",
  minWidth: 0,
  className: "mx-auto max-w-[640px] pb-3",
  columns: "minmax(0,1fr) minmax(0,1fr) 22px",
  rows: "auto 26px auto 26px auto 30px auto 30px auto 26px auto 26px auto auto",
  rowGap: 8,
  place: {
    browser: { col: "1 / span 2", row: "1" },
    envoy: { col: "1 / span 2", row: "3" },
    service: { col: "1 / span 2", row: "5" },
    agent: { col: "1 / span 2", row: "7" },
    datadog: { col: "1 / span 2", row: "9" },
    worker: { col: "1 / span 2", row: "11" },
    ses: { col: "1", row: "13" },
    discord: { col: "2", row: "13" },
    targets: { col: "1 / span 2", row: "14" },
  },
  routes: {
    "browser>envoy": down("browser", "envoy", 0.3),
    "browser>datadog": { shape: "bracket", from: { node: "browser", side: "right" }, to: { node: "datadog", side: "right" }, offset: 12 },
    "envoy>service": down("envoy", "service", 0.3),
    "service>agent:apm": down("service", "agent", 0.25),
    "service>agent:statsd": down("service", "agent", 0.5),
    "service>agent:log": down("service", "agent", 0.75),
    "agent>datadog:apm": down("agent", "datadog", 0.25),
    "agent>datadog:metrics": down("agent", "datadog", 0.5),
    "agent>datadog:logs": down("agent", "datadog", 0.75),
    "datadog>worker": down("datadog", "worker", 0.3),
    "worker>ses": down("worker", "ses", 0.15),
    "worker>discord": { shape: "v", from: { node: "worker", side: "bottom", at: 0.75 }, to: { node: "discord", side: "top" } },
    "worker>targets": { shape: "bracket", from: { node: "worker", side: "right" }, to: { node: "targets", side: "right" }, offset: 12 },
  },
  labels: {
    "browser>datadog": null,
    "service>agent:apm": null,
    "service>agent:log": null,
    "agent>datadog:apm": null,
    "agent>datadog:logs": null,
    "worker>targets": null,
    "worker>ses": null,
  },
};

/** service と Agent の 3 本の線（Agent はそのまま Datadog へ送る） */
const emit = (lane: "apm" | "statsd" | "log", op: string, intake: string): FlowCall => {
  const dd = lane === "apm" ? "apm" : lane === "statsd" ? "metrics" : "logs";
  const ddEdge = lane === "apm" ? "agent>datadog:apm" : lane === "statsd" ? "agent>datadog:metrics" : "agent>datadog:logs";
  return {
    edge: `service>agent:${lane}`,
    op,
    oneway: true,
    highlight: [`svc:${lane}`, `agent:${lane}`],
    work: 200,
    calls: [{ edge: ddEdge, op: intake, oneway: true, highlight: [`dd:${dd}`], work: 260 }],
  };
};

/** メールと Discord に同時に送る（Promise.allSettled） */
const notify = (subject: string): FlowCall[] => [
  { edge: "worker>ses", op: `SendRawEmail · ${subject}`, work: 240 },
  { edge: "worker>discord", op: `POST webhook · ${subject}`, work: 200, together: true },
];

const scenarios: FlowScenario[] = [
  {
    id: "request",
    label: "CreateReservation",
    root: "browser",
    op: "POST /taramanji.reservation.v1.ReservationService/CreateReservation",
    focus: "agent",
    calls: [
      {
        edge: "browser>envoy",
        op: "traceparent: 00-<trace_id>-<span_id>-01",
        calls: [
          {
            edge: "envoy>service",
            op: "span grpc.server",
            work: 220,
            parallel: true,
            calls: [
              emit("apm", "trace · span grpc.server", "trace intake"),
              emit("statsd", "reservation.created:1|c|#status:ok", "series"),
              emit("log", "{\"level\":\"INFO\",\"dd.trace_id\":…}", "logs intake"),
            ],
          },
        ],
      },
      { edge: "browser>datadog", op: "RUM resource · trace_id", oneway: true, highlight: ["dd:rum"], work: 260 },
    ],
  },
  {
    id: "monitor",
    label: "email.sent failed",
    root: "datadog",
    op: "sum(last_1h):sum:email.sent{status:failed}.as_count() >= 1",
    highlight: ["dd:monitors"],
    focus: "worker",
    calls: [{ edge: "datadog>worker", op: "POST /datadog · @webhook-taramanji-mail", highlight: ["w:hook"], work: 200, calls: notify("$EVENT_TITLE") }],
  },
  {
    id: "uptime",
    label: "cron * * * * *",
    root: "worker",
    op: "scheduled · * * * * *",
    highlight: ["w:cron", "w:kv"],
    focus: "targets",
    calls: [
      { edge: "worker>targets", op: "GET https://taramanji.com/ → 502", error: true, handled: true, work: 220 },
      { edge: "worker>targets", op: "GET https://taramanji.com/ → timeout 10s", error: true, handled: true, work: 420 },
      ...notify("down"),
      { edge: "worker>targets", op: "GET https://taramanji.com/ → 200", work: 220 },
      ...notify("recovered"),
    ],
  },
];

export const observabilityScene: ArchScene = { id: "observability", nodes, edges, layouts: [wide, narrow], scenarios };
