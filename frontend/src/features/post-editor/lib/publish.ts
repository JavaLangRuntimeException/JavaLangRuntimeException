import type { PostBody, PostMeta } from "@/entities/post";

// 公開したときにバケットの posts/ に置くファイル。ブログの nginx（frontend/nginx.conf）がここから取って返す。
// HTML は記事ごとの <head>（検索と SNS の共有のため）と、JavaScript が動かないときの本文だけを持つ。
// フォントや JS・CSS は版ごとに変わるので、nginx の SSI で今の版のもの（/_blogs/head.html・body.html）を差し込む

const ORIGIN = "https://blogs.taramanji.com";
const SITE_NAME = "taramanji Times";
const SITE_DESCRIPTION = "棚橋 柊太（taramanji）が、技術と好きなことを書くブログ";
/** 一覧の画像（frontend/public/ogp-blog.png）。題字とイラスト（times-reader.svg）を並べたもの */
const DEFAULT_IMAGE = "https://taramanji.com/ogp-blog.png";

/** 一覧の 1 件。revision は公開したときの下書きのハッシュ（公開のあとに書き換えたかを見分ける） */
export type IndexEntry = PostMeta & { revision: string };
export type PublishedFile = { key: string; type: string; body: string };

const esc = (s: string) => s.replace(/&/g, "&amp;").replace(/</g, "&lt;").replace(/>/g, "&gt;").replace(/"/g, "&quot;");
/** <script> の中に置く JSON（</script> や SSI の命令にならないように） */
const json = (v: unknown) => JSON.stringify(v).replace(/</g, "\\u003c");

function page({ path, title, description, post, body }: { path: string; title: string; description: string; post?: PostMeta; body: string }): string {
  const url = ORIGIN + path;
  const image = post?.image ?? DEFAULT_IMAGE;
  return `<!doctype html>
<html lang="ja" class="dark" style="color-scheme: dark">
  <head>
    <!--# include virtual="/_blogs/head.html" -->
    <title>${esc(title)}</title>
    <meta name="description" content="${esc(description)}" />
    <meta name="author" content="Shuta Tanahashi" />
    <meta name="robots" content="index,follow,max-snippet:-1,max-image-preview:large" />
    <link rel="canonical" href="${url}" />
    <link rel="alternate" type="application/rss+xml" title="${SITE_NAME}" href="${ORIGIN}/feed.xml" />
    <meta property="og:type" content="${post ? "article" : "website"}" />
    <meta property="og:locale" content="ja_JP" />
    <meta property="og:site_name" content="${SITE_NAME}" />
    <meta property="og:title" content="${esc(post?.title ?? title)}" />
    <meta property="og:description" content="${esc(description)}" />
    <meta property="og:url" content="${url}" />
    <meta property="og:image" content="${esc(image)}" />
    <meta property="og:image:width" content="1200" />
    <meta property="og:image:height" content="630" />
    <meta property="og:image:alt" content="${esc(post?.title ?? description)}" />
    <meta name="twitter:card" content="summary_large_image" />
    <meta name="twitter:site" content="@JavaLangRuntime" />
    <script type="application/ld+json">${json({
      "@context": "https://schema.org",
      "@type": post ? "BlogPosting" : "Blog",
      url,
      ...(post ? { headline: post.title, datePublished: post.date, dateModified: post.updated ?? post.date, keywords: post.tags, image } : { name: SITE_NAME }),
      description,
      inLanguage: "ja",
      author: { "@type": "Person", "@id": "https://taramanji.com/#shuta-tanahashi", name: "Shuta Tanahashi", url: "https://taramanji.com/" },
    })}</script>
  </head>
  <body>
    <noscript>
${body}
    </noscript>
    <!--# include virtual="/_blogs/body.html" -->
  </body>
</html>
`;
}

export function postFiles(meta: PostMeta, body: PostBody): PublishedFile[] {
  return [
    { key: `posts/${meta.slug}.json`, type: "application/json", body: JSON.stringify({ ...meta, ...body }) },
    {
      key: `posts/${meta.slug}.html`,
      type: "text/html",
      body: page({ path: `/${meta.slug}`, title: `${meta.title} | ${SITE_NAME}`, description: meta.description, post: meta, body: `<article>\n<h1>${esc(meta.title)}</h1>\n${body.html}</article>` }),
    },
  ];
}

export const sortPosts = <T extends PostMeta>(posts: T[]): T[] => [...posts].sort((a, b) => b.date.localeCompare(a.date) || a.slug.localeCompare(b.slug));

/** 一覧・サイトマップ・RSS。posts は公開中の全部 */
export function indexFiles(entries: IndexEntry[]): PublishedFile[] {
  const posts = sortPosts(entries);
  const url = (path: string, date?: string) => `  <url>\n    <loc>${ORIGIN}${path}</loc>${date ? `\n    <lastmod>${date}</lastmod>` : ""}\n  </url>`;
  const items = posts.map((p) => `    <item>
      <title>${esc(p.title)}</title>
      <link>${ORIGIN}/${p.slug}</link>
      <guid>${ORIGIN}/${p.slug}</guid>
      <pubDate>${new Date(`${p.date}T00:00:00+09:00`).toUTCString()}</pubDate>
      <description>${esc(p.description)}</description>
    </item>`);
  return [
    { key: "posts/index.json", type: "application/json", body: JSON.stringify(posts) },
    {
      key: "posts/index.html",
      type: "text/html",
      body: page({ path: "/", title: SITE_NAME, description: SITE_DESCRIPTION, body: `<h1>${SITE_NAME}</h1>\n<ul>\n${posts.map((p) => `<li><a href="/${p.slug}">${esc(p.title)}</a></li>`).join("\n")}\n</ul>` }),
    },
    { key: "posts/sitemap.xml", type: "application/xml", body: `<?xml version="1.0" encoding="UTF-8"?>\n<urlset xmlns="http://www.sitemaps.org/schemas/sitemap/0.9">\n${[url("/"), ...posts.map((p) => url(`/${p.slug}`, p.updated ?? p.date))].join("\n")}\n</urlset>\n` },
    { key: "posts/feed.xml", type: "application/xml", body: `<?xml version="1.0" encoding="UTF-8"?>\n<rss version="2.0">\n  <channel>\n    <title>${SITE_NAME}</title>\n    <link>${ORIGIN}/</link>\n    <description>${SITE_DESCRIPTION}</description>\n    <language>ja</language>\n${items.join("\n")}\n  </channel>\n</rss>\n` },
  ];
}

export const IMAGE_TYPES = [".png", ".jpg", ".jpeg", ".gif", ".webp"];
export const MAX_IMAGE_BYTES = 20 * 1024 * 1024;

export async function sha256(data: string | ArrayBuffer): Promise<string> {
  const bytes = typeof data === "string" ? new TextEncoder().encode(data) : data;
  return [...new Uint8Array(await crypto.subtle.digest("SHA-256", bytes))].map((b) => b.toString(16).padStart(2, "0")).join("");
}

/** バケットに置く名前。URL に使える文字だけにし、中身のハッシュを付けて、別の画像を上書きしないようにする */
export async function imageName(file: File): Promise<string> {
  const ext = /\.[^.]+$/.exec(file.name)?.[0].toLowerCase() ?? "";
  if (!IMAGE_TYPES.includes(ext)) throw new Error(`${file.name}: 置ける画像は png・jpg・gif・webp です`);
  if (file.size > MAX_IMAGE_BYTES) throw new Error(`${file.name}: 画像は 1 枚 20 MB までです`);
  const stem = file.name.slice(0, -ext.length).normalize("NFKC").toLowerCase().replace(/[^a-z0-9]+/g, "-").replace(/^-|-$/g, "").slice(0, 60) || "image";
  return `${stem}-${(await sha256(await file.arrayBuffer())).slice(0, 8)}${ext}`;
}

export const postUrl = (slug: string) => `${ORIGIN}/${slug}`;
