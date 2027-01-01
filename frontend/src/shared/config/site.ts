// 環境ごとのホスト名。サイト本体と、カレンダー同期の管理画面だけを出すホスト（gws）と、技術ブログ（blogs）が 1 組
//   prod: taramanji.com / gws.taramanji.com / blogs.taramanji.com
//   stg:  stg.taramanji.com / stg-gws.taramanji.com / stg-blogs.taramanji.com
//   dev:  dev01〜03.taramanji.com / dev01〜03-gws.taramanji.com / dev01〜03-blogs.taramanji.com（PR ごとに空いている dev に出る）
// （gws.stg.taramanji.com のような 2 段にしないのは、Cloudflare の無料の証明書 *.taramanji.com が 1 段までしか効かないため）
const ENVS = [
  { prefix: "dev01", site: "dev01.taramanji.com", calendar: "dev01-gws.taramanji.com", blogs: "dev01-blogs.taramanji.com" },
  { prefix: "dev02", site: "dev02.taramanji.com", calendar: "dev02-gws.taramanji.com", blogs: "dev02-blogs.taramanji.com" },
  { prefix: "dev03", site: "dev03.taramanji.com", calendar: "dev03-gws.taramanji.com", blogs: "dev03-blogs.taramanji.com" },
  { prefix: "stg", site: "stg.taramanji.com", calendar: "stg-gws.taramanji.com", blogs: "stg-blogs.taramanji.com" },
] as const;
const PROD = { site: "taramanji.com", calendar: "gws.taramanji.com", blogs: "blogs.taramanji.com" };

function current() {
  const host = window.location.hostname;
  return ENVS.find((e) => host === e.site || host === e.calendar || host === e.blogs) ?? PROD;
}

export const CALENDAR_HOSTS = [PROD.calendar, ...ENVS.map((e) => e.calendar)];

export const isCalendarHost = () => CALENDAR_HOSTS.includes(window.location.hostname);

/** 技術ブログのホスト（手元では http://blogs.localhost:5173） */
const BLOG_HOSTS = [PROD.blogs, ...ENVS.map((e) => e.blogs), "blogs.localhost"];
export const isBlogHost = () => BLOG_HOSTS.includes(window.location.hostname);

/** 技術ブログの名前（ヘッダー・記事の一覧に出す） */
export const BLOG_NAME = "taramanji Times";

/** いまの環境のサイト・管理画面・技術ブログの URL */
export function siteOrigins() {
  const e = current();
  return { site: `https://${e.site}`, calendar: `https://${e.calendar}`, blogs: `https://${e.blogs}` };
}

/** Datadog の env タグ（RUM） */
export function envName(): "prod" | (typeof ENVS)[number]["prefix"] {
  const host = window.location.hostname;
  const e = ENVS.find((x) => host === x.site || host === x.calendar || host === x.blogs);
  return e ? e.prefix : "prod";
}

/** タブのタイトル。dev01〜03・stg では先頭に [DEV01] / [STG] などを付け、本番と見分けられるようにする */
export function withEnvTitle(title: string) {
  const env = envName();
  return env === "prod" ? title : `[${env.toUpperCase()}] ${title}`;
}

/** Cloudflare Access のチームのドメイン（stg・dev01〜03 の全体と、各環境の /admin の前でログインを求める） */
export const ACCESS_TEAM_DOMAIN = "solitary-sun-32e2.cloudflareaccess.com";

/** 画面全体が Cloudflare Access の後ろにある環境か（stg・dev01〜03） */
export const isAccessProtectedEnv = () => envName() !== "prod";
