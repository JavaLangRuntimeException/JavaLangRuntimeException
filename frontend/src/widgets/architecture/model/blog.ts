import type { FlowCall, FlowEdge, FlowLayout, FlowScenario, RouteSpec } from "@/shared/ui/flow";
import type { ArchNode, ArchScene } from "./types";

// 技術ブログ（blogs.taramanji.com）と Published Articles:
//   記事はコンソールのエディタが HTML・一覧・共有の画像まで作り、taramanji cloud の公開バケットに置く（リリースは要らない）。
//   読むときは web の nginx がバケットから取って返す。Published Articles はブラウザが、ブログの一覧と Qiita の記事を日付順に混ぜる

const nodes: ArchNode[] = [
  {
    id: "browser",
    name: "Browser",
    meta: "React 19",
    rows: [
      { id: "br:merge", label: "mergeByDate" },
      { id: "br:editor", label: "CodeMirror" },
      { id: "br:ogp", label: "Canvas · OGP" },
    ],
    details: [
      ["blog", "blogs.taramanji.com"],
      ["articles", "blogs.taramanji.com · 6 / page"],
      ["editor", "cloud.taramanji.com/blog"],
      ["ogp", "Canvas · 1200×630 · PNG"],
    ],
  },
  {
    id: "cloudflare",
    name: "Cloudflare",
    logo: "cloudflare",
    external: true,
    rows: [
      { id: "cf:access", label: "Access" },
      { id: "cf:tunnel", label: "Tunnel" },
    ],
    details: [
      ["access", "cloud.taramanji.com"],
      ["public", "blogs.taramanji.com · blog-storage-cloud.taramanji.com"],
      ["tunnel", "taramanji-onprem · taramanji-cloud"],
    ],
  },
  {
    id: "envoy",
    name: "Envoy Gateway",
    meta: "taramanji",
    logo: "envoy",
    details: [["routes", "HTTPRoute · web-site · web-blogs · content"]],
  },
  {
    id: "content",
    name: "content",
    meta: "Go · Connect",
    logo: "go",
    details: [
      ["rpc", "ListQiitaItems · GetOgp"],
      ["fields", "url · title · body · tags · created_at"],
    ],
  },
  {
    id: "web",
    name: "web",
    meta: "nginx 1.30",
    logo: "nginx",
    rows: [
      { id: "web:cache", label: "proxy_cache 15s" },
      { id: "web:ssi", label: "SSI" },
    ],
    details: [
      ["data", "/_data/index.json · /_data/<slug>.json"],
      ["html", "/<slug> · SSI → JS · CSS"],
      ["feeds", "/sitemap.xml · /feed.xml"],
      ["cache", "200 15s · 404 5s"],
      ["stale", "error · timeout · 5xx · 429"],
    ],
  },
  {
    id: "api",
    name: "cloud-api",
    meta: "Connect · cfaccess",
    logo: "go",
    details: [
      ["auth", "Cf-Access-Jwt-Assertion · RS256"],
      ["objects", "PUT / GET /_objects/<bucket>/<key>"],
    ],
  },
  {
    id: "gw",
    name: "cloud-gw",
    meta: "public bucket",
    logo: "cloud-apis",
    details: [["host", "blog-storage-cloud.taramanji.com"]],
  },
  {
    id: "storage",
    name: "cloud-storage",
    meta: "bucket",
    logo: "cloud-storage",
    rows: [
      { id: "st:blog", label: "blog" },
      { id: "st:drafts", label: "blog-drafts" },
    ],
    details: [
      ["blog", "public · posts/<slug>.html · .json · index.json · <slug>/<image>"],
      ["blog-drafts", "private · <slug>.md"],
    ],
  },
  {
    id: "qiita",
    name: "Qiita API",
    meta: "api/v2",
    external: true,
    details: [["items", "GET /api/v2/users/<user>/items"]],
  },
];

const edges: FlowEdge[] = [
  { id: "browser>cloudflare", from: "browser", to: "cloudflare", label: "HTTPS" },
  { id: "cloudflare>envoy", from: "cloudflare", to: "envoy", label: "Tunnel" },
  { id: "cloudflare>api", from: "cloudflare", to: "api", label: "Access" },
  { id: "envoy>content", from: "envoy", to: "content" },
  { id: "envoy>web", from: "envoy", to: "web" },
  { id: "content>qiita", from: "content", to: "qiita", label: "HTTPS" },
  { id: "web>gw", from: "web", to: "gw", label: "HTTPS" },
  { id: "gw>storage", from: "gw", to: "storage" },
  { id: "api>storage", from: "api", to: "storage", label: "PUT" },
];

/** 行き先の高さにそろえて、まっすぐ右へ */
const across = (from: string, to: string): RouteSpec => ({ shape: "straight", from: { node: from, side: "right", align: to }, to: { node: to, side: "left" } });
/** 出る箱の高さのまま、まっすぐ右へ（行き先のほうが背が高い） */
const level = (from: string, to: string): RouteSpec => ({ shape: "straight", from: { node: from, side: "right" }, to: { node: to, side: "left", align: from } });
const down = (from: string, to: string, at = 0.3): RouteSpec => ({ shape: "v", from: { node: from, side: "bottom", at }, to: { node: to, side: "top", at } });

// 広い画面: 上の段が Qiita、真ん中が記事を読む道、下が記事を書く道
const wide: FlowLayout = {
  id: "wide",
  minWidth: 960,
  className: "pt-3 pb-3",
  columns: "minmax(0,1fr) minmax(0,0.9fr) minmax(0,1.1fr) minmax(0,1.15fr) minmax(0,1fr) minmax(0,1.15fr)",
  rows: "auto 20px auto 44px auto",
  columnGap: 40,
  rowGap: 8,
  place: {
    browser: { col: "1", row: "3" },
    cloudflare: { col: "2", row: "3 / 6" },
    envoy: { col: "3", row: "1 / 4" },
    content: { col: "4", row: "1" },
    web: { col: "4", row: "3" },
    api: { col: "4", row: "5" },
    gw: { col: "5", row: "3", align: "center" },
    storage: { col: "6", row: "3 / 6" },
    qiita: { col: "6", row: "1" },
  },
  routes: {
    "browser>cloudflare": level("browser", "cloudflare"),
    "cloudflare>envoy": { shape: "straight", from: { node: "cloudflare", side: "right", align: "web" }, to: { node: "envoy", side: "left", align: "web" } },
    "cloudflare>api": across("cloudflare", "api"),
    "envoy>content": across("envoy", "content"),
    "envoy>web": across("envoy", "web"),
    "content>qiita": { shape: "straight", from: { node: "content", side: "right" }, to: { node: "qiita", side: "left", align: "content" } },
    "web>gw": level("web", "gw"),
    "gw>storage": level("gw", "storage"),
    "api>storage": level("api", "storage"),
  },
  // 列の間が狭いところの文字は出さない
  labels: { "browser>cloudflare": null, "cloudflare>envoy": null, "web>gw": null },
  // web は taramanji.com 側なので、枠に入れない（cloud-api の右を gw の列までつなぐ）
  zones: [{ id: "cloud", label: "taramanji cloud", boxes: [{ nodes: ["gw", "storage"], pad: [34, 14, 14, 14] }, { nodes: ["api"], pad: [14, 44, 14, 14] }] }],
};

// 狭い画面: 左の列を上から下へ。Cloudflare と Envoy から離れた箱へは、左の余白を通す
const narrow: FlowLayout = {
  id: "narrow",
  minWidth: 0,
  className: "mx-auto max-w-[640px] pt-1 pb-3",
  columns: "22px minmax(0,1fr) 26px minmax(0,1fr)",
  rows: "auto 26px auto 26px auto 26px auto 18px auto 30px auto",
  rowGap: 8,
  place: {
    browser: { col: "2 / span 3", row: "1" },
    cloudflare: { col: "2 / span 3", row: "3" },
    envoy: { col: "2 / span 3", row: "5" },
    content: { col: "2", row: "7" },
    qiita: { col: "4", row: "7" },
    web: { col: "2", row: "9" },
    gw: { col: "4", row: "9" },
    api: { col: "2", row: "11" },
    storage: { col: "4", row: "11" },
  },
  routes: {
    "browser>cloudflare": down("browser", "cloudflare"),
    "cloudflare>envoy": down("cloudflare", "envoy"),
    "cloudflare>api": { shape: "bracket", from: { node: "cloudflare", side: "left" }, to: { node: "api", side: "left" }, offset: 16 },
    "envoy>content": { shape: "v", from: { node: "envoy", side: "bottom", align: "content" }, to: { node: "content", side: "top" } },
    "envoy>web": { shape: "bracket", from: { node: "envoy", side: "left" }, to: { node: "web", side: "left" }, offset: 8 },
    "content>qiita": level("content", "qiita"),
    "web>gw": across("web", "gw"),
    "gw>storage": { shape: "v", from: { node: "gw", side: "bottom" }, to: { node: "storage", side: "top" } },
    "api>storage": level("api", "storage"),
  },
  labels: { "browser>cloudflare": null, "cloudflare>envoy": null, "cloudflare>api": null, "content>qiita": null, "web>gw": null, "api>storage": null },
};

const viaEnvoy = (to: "web" | "content", call: Omit<FlowCall, "edge">): FlowCall => ({
  edge: "browser>cloudflare",
  op: "proxy",
  work: 90,
  calls: [{ edge: "cloudflare>envoy", op: `HTTPRoute → ${to}`, highlight: ["cf:tunnel"], work: 90, calls: [{ edge: `envoy>${to}`, ...call }] }],
});

/** web の nginx がバケットのファイルを取る */
const fromBucket = (key: string): FlowCall[] => [
  { edge: "web>gw", op: `GET blog-storage-cloud.taramanji.com/${key}`, work: 100, calls: [{ edge: "gw>storage", op: `GET blog/${key}`, highlight: ["st:blog"], work: 160 }] },
];

const viaAccess = (call: Omit<FlowCall, "edge">): FlowCall => ({
  edge: "browser>cloudflare",
  op: "Access · CF_Authorization",
  highlight: ["cf:access"],
  work: 110,
  calls: [{ edge: "cloudflare>api", ...call }],
});

const scenarios: FlowScenario[] = [
  {
    id: "articles",
    label: "Published Articles",
    root: "browser",
    op: "blog + Qiita · mergeByDate",
    focus: "browser",
    highlight: ["br:merge"],
    parallel: true,
    calls: [
      viaEnvoy("web", { op: "GET /_data/index.json", highlight: ["web:cache"], work: 90, calls: fromBucket("posts/index.json") }),
      viaEnvoy("content", { op: "ListQiitaItems", work: 110, calls: [{ edge: "content>qiita", op: "GET /api/v2/users/<user>/items", work: 320 }] }),
    ],
  },
  {
    id: "post",
    label: "GET /<slug>",
    root: "browser",
    op: "GET https://blogs.taramanji.com/<slug>",
    focus: "web",
    calls: [viaEnvoy("web", { op: "proxy_cache MISS · SSI", highlight: ["web:cache", "web:ssi"], work: 110, calls: fromBucket("posts/<slug>.html"), after: 80 })],
  },
  {
    id: "hit",
    label: "cache hit",
    root: "browser",
    op: "GET https://blogs.taramanji.com/<slug>",
    focus: "web",
    calls: [viaEnvoy("web", { op: "proxy_cache HIT · SSI", highlight: ["web:cache", "web:ssi"], work: 120 })],
  },
  {
    id: "draft",
    label: "autosave",
    root: "browser",
    op: "blog-drafts/<slug>.md",
    focus: "storage",
    highlight: ["br:editor"],
    calls: [viaAccess({ op: "PUT /_objects/blog-drafts/<slug>.md", work: 100, calls: [{ edge: "api>storage", op: "PUT blog-drafts/<slug>.md", highlight: ["st:drafts"], work: 160 }] })],
  },
  {
    id: "publish",
    label: "publish",
    root: "browser",
    op: "Markdown → HTML · OGP",
    focus: "storage",
    highlight: ["br:editor", "br:ogp"],
    calls: [
      viaAccess({ op: "PUT /_objects/blog/<slug>/ogp-<hash>.png", work: 80, calls: [{ edge: "api>storage", op: "PUT <slug>/ogp-<hash>.png", highlight: ["st:blog"], work: 140 }] }),
      viaAccess({ op: "PUT /_objects/blog/posts/<slug>.html · .json", work: 80, calls: [{ edge: "api>storage", op: "PUT posts/<slug>.html · .json", highlight: ["st:blog"], work: 140 }] }),
      viaAccess({ op: "PUT index.json · index.html · sitemap.xml · feed.xml", work: 80, calls: [{ edge: "api>storage", op: "PUT posts/index.json …", highlight: ["st:blog"], work: 140 }] }),
    ],
  },
];

export const blogScene: ArchScene = { id: "blog", nodes, edges, layouts: [wide, narrow], scenarios };
