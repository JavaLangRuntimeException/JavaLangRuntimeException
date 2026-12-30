import { mkdirSync, readdirSync, readFileSync, writeFileSync } from "node:fs";
import { basename, join } from "node:path";
import type { Plugin, ResolvedConfig } from "vite";
import type { PostMeta } from "../src/entities/post/model/types.ts";
import { revisionOf } from "./blog-editor.ts";
import { parsePost, renderPost } from "./markdown.ts";

// 技術ブログ（blogs.taramanji.com）。
//  - content/blog/*.md を import すると { html, toc }、?meta を付けると題名などだけになる
//  - ビルドの最後に、記事ごとの HTML（dist/_blogs/<スラッグ>.html）・サイトマップ・RSS を作る。
//    画面は同じ SPA だが、<head> と noscript をその記事のものにして、検索と SNS の共有で題名・説明・画像が出るようにする

const ORIGIN = "https://blogs.taramanji.com";
const SITE_NAME = "taramanji blog";
const SITE_DESCRIPTION = "棚橋 柊太（taramanji）の技術ブログ";
const DEFAULT_IMAGE = "https://taramanji.com/ogp.png";

const esc = (s: string) => s.replace(/&/g, "&amp;").replace(/</g, "&lt;").replace(/>/g, "&gt;").replace(/"/g, "&quot;");
/** <script> の中に置く JSON（</script> で閉じられないように） */
const json = (v: unknown) => JSON.stringify(v).replace(/</g, "\\u003c");

/** index.html の <title> から構造化データまでと noscript を、ブログのものに差し替える */
export function blogHtml(template: string, page: { path: string; title: string; description: string; image?: string; post?: PostMeta; body: string }): string {
  const url = ORIGIN + page.path;
  const image = page.image ?? DEFAULT_IMAGE;
  const head = [
    `<title>${esc(page.title)}</title>`,
    `<meta name="description" content="${esc(page.description)}" />`,
    `<meta name="author" content="Shuta Tanahashi" />`,
    `<meta name="robots" content="index,follow,max-snippet:-1,max-image-preview:large" />`,
    `<link rel="canonical" href="${url}" />`,
    `<link rel="alternate" type="application/rss+xml" title="${SITE_NAME}" href="${ORIGIN}/feed.xml" />`,
    `<meta property="og:type" content="${page.post ? "article" : "website"}" />`,
    `<meta property="og:locale" content="ja_JP" />`,
    `<meta property="og:site_name" content="${SITE_NAME}" />`,
    `<meta property="og:title" content="${esc(page.post?.title ?? page.title)}" />`,
    `<meta property="og:description" content="${esc(page.description)}" />`,
    `<meta property="og:url" content="${url}" />`,
    `<meta property="og:image" content="${esc(image)}" />`,
    `<meta name="twitter:card" content="summary_large_image" />`,
    `<meta name="twitter:site" content="@JavaLangRuntime" />`,
    `<script type="application/ld+json">${json({
      "@context": "https://schema.org",
      "@type": page.post ? "BlogPosting" : "Blog",
      url,
      ...(page.post
        ? { headline: page.post.title, datePublished: page.post.date, dateModified: page.post.updated ?? page.post.date, keywords: page.post.tags, image }
        : { name: SITE_NAME }),
      description: page.description,
      inLanguage: "ja",
      author: { "@type": "Person", "@id": "https://taramanji.com/#shuta-tanahashi", name: "Shuta Tanahashi", url: "https://taramanji.com/" },
    })}</script>`,
  ].join("\n    ");
  const replace = (html: string, pattern: RegExp, value: string) => {
    if (!pattern.test(html)) throw new Error(`index.html に ${pattern} がありません（plugins/blog.ts）`);
    return html.replace(pattern, () => value);
  };
  const withHead = replace(template, /<title>[\s\S]*<script type="application\/ld\+json">[\s\S]*?<\/script>/, head);
  return replace(withHead, /<noscript>[\s\S]*?<\/noscript>/, `<noscript>\n${page.body}\n    </noscript>`);
}

export function sitemap(posts: PostMeta[]): string {
  const url = (path: string, date?: string) => `  <url>\n    <loc>${ORIGIN}${path}</loc>${date ? `\n    <lastmod>${date}</lastmod>` : ""}\n  </url>`;
  return `<?xml version="1.0" encoding="UTF-8"?>\n<urlset xmlns="http://www.sitemaps.org/schemas/sitemap/0.9">\n${[url("/"), ...posts.map((p) => url(`/${p.slug}`, p.updated ?? p.date))].join("\n")}\n</urlset>\n`;
}

export function feed(posts: PostMeta[]): string {
  const items = posts.map((p) => `    <item>
      <title>${esc(p.title)}</title>
      <link>${ORIGIN}/${p.slug}</link>
      <guid>${ORIGIN}/${p.slug}</guid>
      <pubDate>${new Date(`${p.date}T00:00:00+09:00`).toUTCString()}</pubDate>
      <description>${esc(p.description)}</description>
    </item>`);
  return `<?xml version="1.0" encoding="UTF-8"?>\n<rss version="2.0">\n  <channel>\n    <title>${SITE_NAME}</title>\n    <link>${ORIGIN}/</link>\n    <description>${SITE_DESCRIPTION}</description>\n    <language>ja</language>\n${items.join("\n")}\n  </channel>\n</rss>\n`;
}

export function blog(): Plugin {
  let config: ResolvedConfig;
  const dir = () => join(config.root, "content/blog");
  // 下書き（draft: true）は開発サーバーでだけ見える
  const visible = (meta: PostMeta) => !meta.draft || config.command === "serve";
  return {
    name: "taramanji-blog",
    enforce: "pre",
    configResolved(c) {
      config = c;
    },
    transform(source, id) {
      const [file, query] = id.split("?");
      if (!file.endsWith(".md") || !file.startsWith(dir())) return null;
      const { meta, markdown, line } = parsePost(basename(file, ".md"), source);
      const body = () => (config.command === "serve" ? { ...renderPost(meta.slug, markdown, line), revision: revisionOf(source) } : renderPost(meta.slug, markdown));
      const value = !visible(meta) ? null : query === "meta" ? meta : body();
      return { code: `export default ${JSON.stringify(value)};`, map: null };
    },
    writeBundle(options, bundle) {
      const index = bundle["index.html"];
      if (!options.dir || index?.type !== "asset") return;
      const template = String(index.source);
      const out = join(options.dir, "_blogs");
      mkdirSync(out, { recursive: true });
      const posts = readdirSync(dir())
        .filter((f) => f.endsWith(".md") && f !== "README.md")
        .map((f) => parsePost(basename(f, ".md"), readFileSync(join(dir(), f), "utf8")))
        .filter((p) => visible(p.meta))
        .sort((a, b) => b.meta.date.localeCompare(a.meta.date) || a.meta.slug.localeCompare(b.meta.slug));
      for (const { meta, markdown } of posts) {
        writeFileSync(join(out, `${meta.slug}.html`), blogHtml(template, {
          path: `/${meta.slug}`,
          title: `${meta.title} | ${SITE_NAME}`,
          description: meta.description,
          image: meta.image,
          post: meta,
          body: `<article>\n<h1>${esc(meta.title)}</h1>\n${renderPost(meta.slug, markdown).html}</article>`,
        }));
      }
      const metas = posts.map((p) => p.meta);
      writeFileSync(join(out, "index.html"), blogHtml(template, {
        path: "/",
        title: SITE_NAME,
        description: SITE_DESCRIPTION,
        body: `<h1>${SITE_NAME}</h1>\n<ul>\n${metas.map((p) => `<li><a href="/${p.slug}">${esc(p.title)}</a></li>`).join("\n")}\n</ul>`,
      }));
      writeFileSync(join(out, "sitemap.xml"), sitemap(metas));
      writeFileSync(join(out, "feed.xml"), feed(metas));
      writeFileSync(join(out, "robots.txt"), `User-agent: *\nAllow: /\n\nSitemap: ${ORIGIN}/sitemap.xml\n`);
    },
  };
}
