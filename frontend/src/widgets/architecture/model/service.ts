import type { FlowCall, FlowEdge, FlowLayout, FlowScenario, RouteSpec } from "@/shared/ui/flow";
import type { ArchNode, ArchScene } from "./types";

// 1 つのサービスの中（DDD・クリーンアーキテクチャ）: Envoy → net/http（h2c）→ interceptor → handler（生成）→ usecase
//   → domain/service、infra/repository → Redis、infra/gateway → 外部。失敗は errs.DomainError → errs.ToConnect で Connect のエラーに

const nodes: ArchNode[] = [
  {
    id: "envoy",
    name: "Envoy Gateway",
    meta: "h2c",
    logo: "envoy",
    details: [
      ["upstream", "h2c · appProtocol kubernetes.io/h2c"],
      ["header", "Cf-Connecting-Ip"],
    ],
  },
  {
    id: "server",
    name: "net/http",
    meta: "h2c · dd-trace-go",
    logo: "go",
    details: [
      ["package", "pkg/util/server"],
      ["protocols", "HTTP/1.1 · unencrypted HTTP/2"],
      ["trace", "dd-trace-go v2 contrib/net/http"],
      ["log", "slog JSON · dd.trace_id"],
      ["health", "/healthz"],
    ],
  },
  {
    id: "interceptors",
    name: "interceptors",
    meta: "connect-go 1.21",
    logo: "go",
    rows: [
      { id: "ic:ratelimit", label: "ratelimit" },
      { id: "ic:auth", label: "auth" },
    ],
    details: [
      ["ratelimit", "x/time/rate · Cf-Connecting-Ip"],
      ["SubmitContact", "burst 5 / 2m"],
      ["CreateReservation", "burst 5 / 2m"],
      ["auth", "taramanji_session · HS256 · golang-jwt v5"],
    ],
  },
  {
    id: "handler",
    name: "handler",
    meta: "*.gen.go",
    logo: "buf",
    details: [
      ["generator", "mss-protoc-gen · buf"],
      ["generates", "entity · repository · redis repo · dto · usecase interface · handler · di"],
      ["proto", "protobuf · connect-go"],
    ],
  },
  {
    id: "usecase",
    name: "usecase",
    meta: "interface *.gen.go",
    logo: "go",
    details: [
      ["role", "application service"],
      ["metrics", "datadog-go v5 · DogStatsD"],
    ],
  },
  {
    id: "domain",
    name: "domain/service",
    trace: "domain",
    meta: "errs.DomainError",
    logo: "go",
    details: [
      ["rules", "CheckWindow · lead_time_violation · holiday_period · location_unavailable"],
      ["errors", "errs.ToConnect · x-error-code · ErrorInfo · BadRequest"],
    ],
  },
  {
    id: "repository",
    name: "infra/repository",
    trace: "repository",
    meta: "go-redis v9",
    logo: "redis",
    details: [
      ["client", "go-redis v9 · dd-trace-go contrib"],
      ["generated", "*_redis_repository.gen.go"],
    ],
  },
  {
    id: "gateway",
    name: "infra/gateway",
    trace: "gateway",
    meta: "x/oauth2 · gRPC",
    logo: "go",
    details: [
      ["http", "x/oauth2 · httptrace.WrapClient"],
      ["grpc", "connect.WithGRPC · h2c"],
      ["aws", "aws-sdk-go-v2"],
    ],
  },
  {
    id: "redis",
    name: "redis-0",
    meta: "redis:8.2",
    logo: "redis",
    details: [
      ["image", "redis:8.2-alpine"],
      ["acl", "user per service"],
    ],
  },
  {
    id: "external",
    name: "peer · Google API",
    trace: "upstream",
    meta: "gRPC · HTTPS",
    external: true,
    details: [
      ["grpc", "worklocation · notification"],
      ["https", "Google Calendar · Amazon SES · Qiita"],
    ],
  },
];

const edges: FlowEdge[] = [
  { id: "envoy>server", from: "envoy", to: "server", label: "h2c" },
  { id: "server>interceptors", from: "server", to: "interceptors" },
  { id: "interceptors>handler", from: "interceptors", to: "handler" },
  { id: "handler>usecase", from: "handler", to: "usecase" },
  { id: "usecase>domain", from: "usecase", to: "domain" },
  { id: "usecase>repository", from: "usecase", to: "repository" },
  { id: "usecase>gateway", from: "usecase", to: "gateway" },
  { id: "repository>redis", from: "repository", to: "redis", label: "RESP" },
  { id: "gateway>external", from: "gateway", to: "external", label: "gRPC" },
];

const POD = "Pod · Go 1.27 · distroless";

/** 上をそろえた箱どうしを、名前の行の高さでまっすぐつなぐ */
const chain = (from: string, to: string): RouteSpec => ({ shape: "straight", from: { node: from, side: "right", px: 18 }, to: { node: to, side: "left", px: 18 } });
const down = (from: string, to: string, at = 0.3): RouteSpec => ({ shape: "v", from: { node: from, side: "bottom", at }, to: { node: to, side: "top", at } });

// 広い画面: 上の段に Envoy → net/http → interceptor → handler → usecase。usecase の下に domain・repository・gateway、右に Redis と外
const wide: FlowLayout = {
  id: "wide",
  minWidth: 960,
  className: "pt-11 pb-3",
  columns: "repeat(4, minmax(0, 1fr)) minmax(0, 1.15fr) minmax(0, 1fr)",
  rows: "auto 26px auto 22px auto 22px auto",
  columnGap: 40,
  rowGap: 8,
  place: {
    envoy: { col: "1", row: "1", align: "start" },
    server: { col: "2", row: "1", align: "start" },
    interceptors: { col: "3", row: "1", align: "start" },
    handler: { col: "4", row: "1", align: "start" },
    usecase: { col: "5", row: "1", align: "start" },
    domain: { col: "5", row: "3" },
    repository: { col: "5", row: "5" },
    gateway: { col: "5", row: "7" },
    redis: { col: "6", row: "5" },
    external: { col: "6", row: "7" },
  },
  routes: {
    "envoy>server": chain("envoy", "server"),
    "server>interceptors": chain("server", "interceptors"),
    "interceptors>handler": chain("interceptors", "handler"),
    "handler>usecase": chain("handler", "usecase"),
    "usecase>domain": down("usecase", "domain", 0.5),
    "usecase>repository": { shape: "bracket", from: { node: "usecase", side: "left", px: -12 }, to: { node: "repository", side: "left" }, offset: 12 },
    "usecase>gateway": { shape: "bracket", from: { node: "usecase", side: "left", px: -5 }, to: { node: "gateway", side: "left" }, offset: 24 },
    "repository>redis": { shape: "straight", from: { node: "repository", side: "right" }, to: { node: "redis", side: "left" } },
    "gateway>external": { shape: "straight", from: { node: "gateway", side: "right" }, to: { node: "external", side: "left" } },
  },
  zones: [
    {
      id: "pod",
      label: POD,
      boxes: [
        { nodes: ["server", "interceptors", "usecase"], pad: [36, 16, 12, 14] },
        { nodes: ["usecase", "gateway"], pad: [36, 16, 12, 36] },
      ],
    },
  ],
};

// 狭い画面: 縦に 1 列。usecase から repository・gateway への線は左の余白を回る
const narrow: FlowLayout = {
  id: "narrow",
  minWidth: 0,
  className: "mx-auto w-full max-w-[720px] pt-1 pb-3",
  columns: "34px minmax(0,1.25fr) 36px minmax(0,1fr)",
  rows: "auto 36px auto 22px auto 22px auto 22px auto 22px auto 22px auto 22px auto 10px",
  rowGap: 8,
  place: {
    envoy: { col: "2", row: "1" },
    server: { col: "2", row: "3" },
    interceptors: { col: "2", row: "5" },
    handler: { col: "2", row: "7" },
    usecase: { col: "2", row: "9" },
    domain: { col: "2", row: "11" },
    repository: { col: "2", row: "13" },
    gateway: { col: "2", row: "15" },
    redis: { col: "4", row: "13" },
    external: { col: "4", row: "15" },
  },
  routes: {
    "envoy>server": down("envoy", "server"),
    "server>interceptors": down("server", "interceptors"),
    "interceptors>handler": down("interceptors", "handler"),
    "handler>usecase": down("handler", "usecase"),
    "usecase>domain": down("usecase", "domain"),
    "usecase>repository": { shape: "bracket", from: { node: "usecase", side: "left", at: 0.7 }, to: { node: "repository", side: "left" }, offset: 12 },
    "usecase>gateway": { shape: "bracket", from: { node: "usecase", side: "left", at: 0.3 }, to: { node: "gateway", side: "left" }, offset: 24 },
    "repository>redis": { shape: "straight", from: { node: "repository", side: "right" }, to: { node: "redis", side: "left" } },
    "gateway>external": { shape: "straight", from: { node: "gateway", side: "right" }, to: { node: "external", side: "left" } },
  },
  zones: [{ id: "pod", label: "Pod", boxes: [{ nodes: ["server", "gateway"], pad: [34, 12, 12, 32] }] }],
};

/** Envoy から interceptor を通って usecase まで。fail なら interceptor で止める（その行を光らせる） */
const through = (procedure: string, checks: string[], usecase: Omit<FlowCall, "edge"> | null, fail?: { row: string; op: string }): FlowCall => ({
  edge: "envoy>server",
  op: `span ${procedure}`,
  work: 90,
  calls: [
    fail || !usecase
      ? { edge: "server>interceptors", op: fail?.op, highlight: fail ? [fail.row] : [], error: Boolean(fail), work: 160 }
      : {
          edge: "server>interceptors",
          op: checks.join(" · "),
          highlight: checks.map((c) => `ic:${c}`),
          work: 120,
          calls: [{ edge: "interceptors>handler", op: "proto → input", work: 80, calls: [{ edge: "handler>usecase", ...usecase }] }],
        },
  ],
});

const scenarios: FlowScenario[] = [
  {
    id: "reserve",
    label: "CreateReservation",
    root: "envoy",
    op: "POST /taramanji.reservation.v1.ReservationService/CreateReservation",
    focus: "gateway",
    calls: [
      through("CreateReservation", ["ratelimit", "auth"], {
        op: "CreateReservation",
        calls: [
          { edge: "usecase>gateway", op: "worklocation.GetWorkLocation", calls: [{ edge: "gateway>external", op: "gRPC GetWorkLocation", work: 180 }] },
          { edge: "usecase>domain", op: "CheckWindow", work: 120 },
          { edge: "usecase>gateway", op: "calendar.Create", calls: [{ edge: "gateway>external", op: "POST events · conferenceDataVersion=1", work: 360 }] },
        ],
      }),
    ],
  },
  {
    id: "set",
    label: "SetWorkLocations",
    root: "envoy",
    op: "POST /taramanji.worklocation.v1.WorkLocationService/SetWorkLocations",
    focus: "repository",
    calls: [
      through("SetWorkLocations", ["auth"], {
        op: "SetWorkLocations",
        calls: [
          { edge: "usecase>domain", op: "validate dates", work: 100 },
          { edge: "usecase>repository", op: "Upsert", calls: [{ edge: "repository>redis", op: "MULTI · SET workLocations:rec:{date} · EXEC", work: 120 }] },
        ],
      }),
    ],
  },
  {
    id: "invalid",
    label: "lead_time_violation",
    root: "envoy",
    op: "POST /taramanji.reservation.v1.ReservationService/CreateReservation",
    focus: "domain",
    calls: [
      through("CreateReservation", ["ratelimit", "auth"], {
        op: "errs.ToConnect → InvalidArgument",
        calls: [
          { edge: "usecase>gateway", op: "worklocation.GetWorkLocation", calls: [{ edge: "gateway>external", op: "gRPC GetWorkLocation", work: 180 }] },
          { edge: "usecase>domain", op: "CheckWindow → lead_time_violation", error: true, work: 140 },
        ],
      }),
    ],
  },
  {
    id: "limited",
    label: "rate_limited",
    root: "envoy",
    op: "POST /taramanji.inquiry.v1.InquiryService/SubmitContact",
    focus: "interceptors",
    calls: [through("SubmitContact", [], null, { row: "ic:ratelimit", op: "ResourceExhausted · x-error-code: rate_limited" })],
  },
  {
    id: "unauth",
    label: "unauthorized",
    root: "envoy",
    op: "POST /taramanji.worklocation.v1.WorkLocationService/SetWorkLocations",
    focus: "interceptors",
    calls: [through("SetWorkLocations", [], null, { row: "ic:auth", op: "Unauthenticated · x-error-code: unauthorized" })],
  },
];

export const serviceScene: ArchScene = { id: "service", nodes, edges, layouts: [wide, narrow], scenarios };
