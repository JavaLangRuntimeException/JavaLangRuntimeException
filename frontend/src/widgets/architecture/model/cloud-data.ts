import type { FlowCall, FlowEdge, FlowLayout, FlowScenario, RouteSpec } from "@/shared/ui/flow";
import type { ArchNode, ArchScene } from "./types";

// taramanji cloud の 2 枚目: 関数が AWS の SDK で使うサービス（cloud-core）。
//   関数は鍵を持たない。ServiceAccount のトークンを STS でロールの認証情報に替え、リクエストのたびに許可を確かめる。
//   スケジュール・ログ・配信（Firehose）・ユーザープールも同じ cloud-core が受け持ち、中身は PostgreSQL に置く。
//   ログイン（auth-cloud）は別のポートで、Envoy からはそこにしか届かない。スナップショットは別の Pod（cloud-backup）が取る

const nodes: ArchNode[] = [
  { id: "app", name: "Browser · app", meta: "OIDC · PKCE", details: [["login", "auth-cloud.taramanji.com/<pool>"], ["api", "Authorization: Bearer <access token>"]] },
  {
    id: "edge",
    name: "Cloudflare · Envoy",
    meta: "Tunnel",
    logo: "cloudflare",
    details: [
      ["login", "auth-cloud → cloud-core:8081"],
      ["api", "*-api-cloud → cloud-gw"],
      ["isolation", "NetworkPolicy · 8081 only"],
    ],
  },
  {
    id: "gw",
    name: "cloud-gw",
    meta: "API Gateway",
    logo: "cloud-apis",
    rows: [
      { id: "gw:jwt", label: "JWT · JWKS" },
      { id: "gw:scale", label: "0 ⇄ 1" },
    ],
    details: [
      ["jwt", "RS256 · iss · exp · token_use=access · 401"],
      ["headers", "X-User-Id · X-User-Name · X-User-Groups"],
      ["events", "X-Cloud-Event: schedule"],
    ],
  },
  {
    id: "fn",
    name: "function",
    meta: "AWS SDK",
    logo: "cloud-functions",
    gauge: "replicas",
    details: [
      ["identity", "projected ServiceAccount token · aud sts"],
      ["env", "AWS_ROLE_ARN · AWS_ENDPOINT_URL · RDS_HOST"],
      ["keys", "none"],
    ],
  },
  {
    id: "core",
    name: "cloud-core",
    meta: "CLOUD_MODE=core",
    logo: "cloud-logo",
    rows: [
      { id: "co:pool", label: "User pool" },
      { id: "co:sched", label: "Scheduler" },
      { id: "co:sts", label: "STS · IAM" },
      { id: "co:ddb", label: "DynamoDB" },
      { id: "co:s3", label: "S3 · SQS" },
      { id: "co:rds", label: "RDS IAM auth" },
      { id: "co:logs", label: "Logs" },
      { id: "co:firehose", label: "Firehose" },
    ],
    details: [
      ["8080", "AWS API · SigV4 · in-cluster"],
      ["8081", "login · JWKS · Envoy only"],
      ["5432", "RDS proxy · token 15m · 30 connections"],
      ["sts", "AssumeRoleWithWebIdentity · TokenReview · 1h"],
      ["iam", "default deny · Deny > Allow · reload 5s"],
      ["logs", "14d"],
      ["firehose", "60–900s · 1–16 MiB · gzip"],
      ["scheduler", "rate · cron · at · time zone · retry"],
    ],
  },
  {
    id: "kube",
    name: "Kubernetes API",
    logo: "k8s",
    details: [
      ["identity", "TokenReview"],
      ["logs", "pods/log · follow"],
    ],
  },
  { id: "storage", name: "cloud-storage", meta: "PVC", logo: "cloud-storage", details: [["firehose", "<prefix>/yyyy/mm/dd/hh/….gz"], ["s3", "GetObject · PutObject · ListObjectsV2"]] },
  { id: "queue", name: "cloud-queue", meta: "SQS", logo: "cloud-queues", details: [["sqs", "SendMessage · ReceiveMessage · DeleteMessage"]] },
  {
    id: "postgres",
    name: "cloud-postgres",
    meta: "postgres:17",
    logo: "cloud-databases",
    details: [
      ["cloud_core", "items · log lines · runs · users (PBKDF2)"],
      ["<name>", "one database · one role"],
    ],
  },
  {
    id: "backup",
    name: "cloud-backup",
    meta: "pg_dump · PVC",
    logo: "cloud-databases",
    details: [
      ["schedule", "daily · keep 1–35d"],
      ["restore", "pg_restore → new database"],
      ["store", "PVC cloud-snapshots"],
    ],
  },
];

const edges: FlowEdge[] = [
  { id: "app>edge", from: "app", to: "edge", label: "HTTPS" },
  { id: "edge>core", from: "edge", to: "core", label: "login" },
  { id: "edge>gw", from: "edge", to: "gw" },
  { id: "gw>core", from: "gw", to: "core", label: "JWKS" },
  { id: "core>gw", from: "core", to: "gw", label: "POST" },
  { id: "gw>fn", from: "gw", to: "fn", label: "HTTP" },
  { id: "fn>core", from: "fn", to: "core", label: "SigV4" },
  { id: "core>kube", from: "core", to: "kube" },
  { id: "core>storage", from: "core", to: "storage" },
  { id: "core>queue", from: "core", to: "queue" },
  { id: "core>postgres", from: "core", to: "postgres" },
  { id: "backup>postgres", from: "backup", to: "postgres", label: "pg_dump" },
];

const fromCore = (to: string): RouteSpec => ({ shape: "straight", from: { node: "core", side: "right", align: to }, to: { node: to, side: "left" } });

// 左から アプリ・入口 → cloud-gw・関数 → cloud-core → つながる先。ログインの線は cloud-gw の上を通す
const wide: FlowLayout = {
  id: "wide",
  minWidth: 960,
  className: "pt-11 pb-3",
  columns: "minmax(150px,0.9fr) minmax(150px,1fr) minmax(190px,1.15fr) minmax(170px,1fr)",
  rows: "repeat(10, minmax(40px, auto))",
  columnGap: 72,
  rowGap: 8,
  place: {
    app: { col: "1", row: "1 / 3" },
    edge: { col: "1", row: "4 / 6" },
    gw: { col: "2", row: "3 / 6" },
    fn: { col: "2", row: "7 / 10" },
    core: { col: "3", row: "1 / 11" },
    kube: { col: "4", row: "1 / 3" },
    storage: { col: "4", row: "3 / 5" },
    queue: { col: "4", row: "5 / 7" },
    postgres: { col: "4", row: "7 / 9" },
    backup: { col: "4", row: "10" },
  },
  routes: {
    "app>edge": { shape: "v", from: { node: "app", side: "bottom", at: 0.5 }, to: { node: "edge", side: "top", at: 0.5 } },
    "edge>core": { shape: "hvh", from: { node: "edge", side: "right", at: 0.25 }, to: { node: "core", side: "left", align: "app" }, mid: 0.1 },
    "edge>gw": { shape: "straight", from: { node: "edge", side: "right", at: 0.7 }, to: { node: "gw", side: "left", align: "edge" } },
    "gw>core": { shape: "straight", from: { node: "gw", side: "right", at: 0.3 }, to: { node: "core", side: "left" } },
    "core>gw": { shape: "straight", from: { node: "core", side: "left", align: "edge" }, to: { node: "gw", side: "right" } },
    "gw>fn": { shape: "v", from: { node: "gw", side: "bottom", at: 0.5 }, to: { node: "fn", side: "top", at: 0.5 } },
    "fn>core": { shape: "straight", from: { node: "fn", side: "right" }, to: { node: "core", side: "left", align: "fn" } },
    "core>kube": fromCore("kube"),
    "core>storage": fromCore("storage"),
    "core>queue": fromCore("queue"),
    "core>postgres": fromCore("postgres"),
    "backup>postgres": { shape: "v", from: { node: "backup", side: "top", at: 0.5 }, to: { node: "postgres", side: "bottom", at: 0.5 } },
  },
  labels: { "gw>fn": null, "backup>postgres": null },
  zones: [
    {
      id: "kind",
      label: "kind · taramanji-cloud",
      boxes: [{ nodes: ["gw", "core", "backup"], pad: [36, 14, 14, 20] }],
    },
  ],
};

// 狭い画面: 縦に 入口 → cloud-gw と関数 → cloud-core → つながる先。ログインの線は右の余白を通す
const narrow: FlowLayout = {
  id: "narrow",
  minWidth: 0,
  className: "mx-auto max-w-[640px] pb-3",
  columns: "18px minmax(0,1fr) 28px minmax(0,1fr) 18px",
  rows: "auto 22px auto 26px auto 30px auto 28px auto 10px auto 24px auto",
  rowGap: 6,
  place: {
    app: { col: "2 / span 3", row: "1" },
    edge: { col: "2 / span 3", row: "3" },
    gw: { col: "2", row: "5" },
    fn: { col: "4", row: "5" },
    core: { col: "2 / span 3", row: "7" },
    storage: { col: "2", row: "9" },
    queue: { col: "4", row: "9" },
    postgres: { col: "2", row: "11" },
    kube: { col: "4", row: "11" },
    backup: { col: "2", row: "13" },
  },
  routes: {
    "app>edge": { shape: "v", from: { node: "app", side: "bottom", at: 0.3 }, to: { node: "edge", side: "top", at: 0.3 } },
    "edge>gw": { shape: "straight", from: { node: "edge", side: "bottom", align: "gw" }, to: { node: "gw", side: "top" } },
    "edge>core": { shape: "bracket", from: { node: "edge", side: "right" }, to: { node: "core", side: "right", at: 0.2 }, offset: 10 },
    "gw>fn": { shape: "straight", from: { node: "gw", side: "right", align: "fn" }, to: { node: "fn", side: "left" } },
    "gw>core": { shape: "straight", from: { node: "gw", side: "bottom", at: 0.3 }, to: { node: "core", side: "top" } },
    "core>gw": { shape: "straight", from: { node: "core", side: "top", align: "gw" }, to: { node: "gw", side: "bottom", at: 0.5 } },
    "fn>core": { shape: "straight", from: { node: "fn", side: "bottom" }, to: { node: "core", side: "top", align: "fn" } },
    "core>storage": { shape: "straight", from: { node: "core", side: "bottom", align: "storage" }, to: { node: "storage", side: "top" } },
    "core>queue": { shape: "straight", from: { node: "core", side: "bottom", align: "queue" }, to: { node: "queue", side: "top" } },
    "core>postgres": { shape: "bracket", from: { node: "core", side: "left", at: 0.7 }, to: { node: "postgres", side: "left" }, offset: 10 },
    "core>kube": { shape: "bracket", from: { node: "core", side: "right", at: 0.7 }, to: { node: "kube", side: "right" }, offset: 10 },
    "backup>postgres": { shape: "v", from: { node: "backup", side: "top", at: 0.5 }, to: { node: "postgres", side: "bottom", at: 0.5 } },
  },
  labels: { "app>edge": null, "edge>gw": null, "edge>core": null, "gw>fn": null, "gw>core": null, "core>gw": null, "fn>core": null, "core>storage": null, "core>queue": null, "backup>postgres": null },
};

/** 関数が SDK で cloud-core を呼ぶ */
const sdk = (op: string, rows: string[], calls: FlowCall[] = [], more: Partial<FlowCall> = {}): FlowCall => ({ edge: "fn>core", op, highlight: ["co:sts", ...rows], work: 120, calls, ...more });

const scenarios: FlowScenario[] = [
  {
    id: "role",
    label: "IAM role",
    root: "fn",
    op: "new DynamoDBClient({})",
    focus: "core",
    calls: [
      { edge: "fn>core", op: "AssumeRoleWithWebIdentity", highlight: ["co:sts"], work: 120, calls: [{ edge: "core>kube", op: "TokenReview", work: 160 }] },
      sdk("PutItem orders · Allow", ["co:ddb"], [{ edge: "core>postgres", op: "INSERT … ON CONFLICT", work: 160 }]),
      sdk("GetObject photos · AccessDenied", ["co:s3"], [], { error: true }),
    ],
  },
  {
    id: "s3sqs",
    label: "S3 · SQS",
    root: "fn",
    op: "PutObject · SendMessage",
    focus: "core",
    parallel: true,
    calls: [
      sdk("PutObject photos/a.png", ["co:s3"], [{ edge: "core>storage", op: "PUT photos/a.png", work: 200 }]),
      sdk("SendMessage uploads", ["co:s3"], [{ edge: "core>queue", op: "POST uploads", work: 180 }]),
    ],
  },
  {
    id: "rds",
    label: "RDS IAM auth",
    root: "fn",
    op: "Signer.getAuthToken · 15m",
    focus: "core",
    calls: [sdk("connect <name> · rds-db:connect", ["co:rds"], [{ edge: "core>postgres", op: "SCRAM · <name>", work: 200 }]), sdk("SELECT …", ["co:rds"], [{ edge: "core>postgres", op: "SELECT …", work: 180 }])],
  },
  {
    id: "logs",
    label: "stdout → Logs → Firehose → S3",
    root: "core",
    op: "follow pods/log",
    focus: "core",
    calls: [
      { edge: "core>kube", op: "GET pods/log?follow", highlight: ["co:logs"], work: 200 },
      { edge: "core>postgres", op: "INSERT log lines", highlight: ["co:logs"], work: 160 },
      { edge: "core>postgres", op: "buffer · 300s · 5 MiB", highlight: ["co:firehose"], work: 160 },
      { edge: "core>storage", op: "PUT logs/yyyy/mm/dd/hh/….gz", highlight: ["co:firehose"], work: 260 },
    ],
  },
  {
    id: "schedule",
    label: "cron(0 9 * * ? *)",
    root: "core",
    op: "09:00 Asia/Tokyo",
    focus: "fn",
    highlight: ["co:sched"],
    calls: [
      { edge: "core>gw", op: "POST · 500", highlight: ["co:sched"], error: true, work: 100, calls: [{ edge: "gw>fn", op: "POST / · 500", value: 1, error: true, highlight: ["gw:scale"], work: 400 }] },
      { edge: "core>gw", op: "retry · X-Cloud-Event: schedule", highlight: ["co:sched"], work: 100, calls: [{ edge: "gw>fn", op: "POST /", value: 1, work: 260 }] },
      { edge: "core>postgres", op: "run · ok", highlight: ["co:sched"], work: 120 },
    ],
  },
  {
    id: "login",
    label: "login → API",
    root: "app",
    op: "GET /oauth2/authorize · S256",
    focus: "gw",
    calls: [
      { edge: "app>edge", op: "auth-cloud.taramanji.com/<pool>", work: 90, calls: [{ edge: "edge>core", op: "login · token", highlight: ["co:pool"], work: 160, calls: [{ edge: "core>postgres", op: "users · PBKDF2", work: 180 }] }] },
      {
        edge: "app>edge",
        op: "GET /me · Bearer",
        work: 90,
        calls: [
          {
            edge: "edge>gw",
            op: "verify",
            highlight: ["gw:jwt"],
            work: 120,
            calls: [
              { edge: "gw>core", op: "GET jwks.json · cached", highlight: ["co:pool", "gw:jwt"], work: 120 },
              { edge: "gw>fn", op: "GET /me · X-User-Id", value: 1, work: 240 },
            ],
          },
        ],
      },
    ],
  },
  {
    id: "unauthorized",
    label: "401",
    root: "app",
    op: "GET /me",
    focus: "gw",
    calls: [{ edge: "app>edge", op: "no token", work: 90, calls: [{ edge: "edge>gw", op: "401 · invalid_token", highlight: ["gw:jwt"], error: true, work: 140 }] }],
  },
  {
    id: "snapshot",
    label: "snapshot → restore",
    root: "backup",
    op: "daily 03:00 · keep 7d",
    focus: "postgres",
    calls: [
      { edge: "backup>postgres", op: "pg_dump <name>", work: 420 },
      { edge: "backup>postgres", op: "pg_restore → <name>-copy", work: 420 },
    ],
  },
];

export const cloudDataScene: ArchScene = { id: "cloud-data", nodes, edges, layouts: [wide, narrow], scenarios };
