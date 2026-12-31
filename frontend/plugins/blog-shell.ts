import { mkdirSync, writeFileSync } from "node:fs";
import { join } from "node:path";
import type { Plugin } from "vite";

// 技術ブログ（blogs.taramanji.com）の HTML の部品を、ビルドの最後に index.html から作る（dist/_blogs/）。
//  - head.html・body.html: バケットにある記事の HTML に、nginx の SSI で差し込む（フォントと、この版の JS・CSS）
//  - index.html: 記事がない・バケットにつながらないときに返す、題名だけの画面。管理画面（/admin）もこれ
// 記事ごとの <head> は、管理画面のエディタが公開するときに作る（src/features/post-editor/lib/publish.ts）

export function blogShell(template: string): { head: string; body: string; index: string } {
  const part = (pattern: RegExp) => {
    const m = pattern.exec(template);
    if (!m) throw new Error(`index.html に ${pattern} がありません（plugins/blog-shell.ts）`);
    return m[1];
  };
  // サイト本体の題名・説明・構造化データは、ブログには出さない
  const own = /<title>[\s\S]*<script type="application\/ld\+json">[\s\S]*?<\/script>/;
  if (!own.test(template)) throw new Error("index.html の <title> から構造化データまでが見つかりません（plugins/blog-shell.ts）");
  const head = part(/<head>([\s\S]*)<\/head>/).replace(own, "").trim();
  const body = part(/<body>([\s\S]*)<\/body>/).replace(/<noscript>[\s\S]*?<\/noscript>/, "").trim();
  const index = `<!doctype html>\n<html lang="ja" class="dark" style="color-scheme: dark">\n  <head>\n    ${head}\n    <title>taramanji Times</title>\n    <meta name="robots" content="noindex" />\n  </head>\n  <body>\n    ${body}\n  </body>\n</html>\n`;
  return { head, body, index };
}

export function blog(): Plugin {
  return {
    name: "taramanji-blog-shell",
    apply: "build",
    writeBundle(options, bundle) {
      const index = bundle["index.html"];
      if (!options.dir || index?.type !== "asset") return;
      const out = join(options.dir, "_blogs");
      mkdirSync(out, { recursive: true });
      const shell = blogShell(String(index.source));
      writeFileSync(join(out, "head.html"), shell.head);
      writeFileSync(join(out, "body.html"), shell.body);
      writeFileSync(join(out, "index.html"), shell.index);
      writeFileSync(join(out, "robots.txt"), "User-agent: *\nAllow: /\n\nSitemap: https://blogs.taramanji.com/sitemap.xml\n");
    },
  };
}
