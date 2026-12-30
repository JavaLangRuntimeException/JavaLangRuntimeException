import { readFileSync } from "node:fs";
import { describe, expect, it } from "vitest";
import { blogHtml, feed, sitemap } from "./blog.ts";
import { imageUrl, parsePost, renderPost } from "./markdown.ts";

const source = (extra = "", body = "本文") => `---\ntitle: "k8s: 入門"\ndate: 2026-12-30\ndescription: 説明\n${extra}---\n${body}`;

describe("parsePost", () => {
  it("設定と本文に分ける", () => {
    const { meta, markdown } = parsePost("k8s", source("tags: kubernetes, namespace\n", "![図](images/01.png)"));
    expect(meta).toEqual({
      slug: "k8s", title: "k8s: 入門", date: "2026-12-30", description: "説明", tags: ["kubernetes", "namespace"],
      image: "https://blog-storage-cloud.taramanji.com/k8s/01.png", draft: false,
    });
    expect(markdown).toBe("![図](images/01.png)");
  });
  it("間違いはビルドを止める", () => {
    expect(() => parsePost("k8s", "本文だけ")).toThrow("---");
    expect(() => parsePost("k8s", "---\ntitle: a\n---\n")).toThrow("date");
    expect(() => parsePost("k8s", source("drfat: true\n"))).toThrow("drfat");
    expect(() => parsePost("k8s", source("draft: yes\n"))).toThrow("draft");
    expect(() => parsePost("K8s_1", source())).toThrow("ファイル名");
  });
});

describe("renderPost", () => {
  it("画像は公開バケット、外部のリンクは別のタブ", () => {
    const { html } = renderPost("k8s", "![図](images/01.png)\n\n[公式](https://kubernetes.io/) [上](#a)");
    expect(html).toContain('src="https://blog-storage-cloud.taramanji.com/k8s/01.png"');
    expect(html).toContain('<a href="https://kubernetes.io/" target="_blank" rel="noopener noreferrer">');
    expect(html).toContain('<a href="#a">');
    expect(() => imageUrl("k8s", "../other/01.png")).toThrow();
  });
  it("ファイル名付きのコードと、補足", () => {
    const { html } = renderPost("k8s", "```yaml:a<b>.yaml\nkind: Pod\n```\n\n:::note warn\n- 一つ\n:::\n\n続き");
    expect(html).toContain("<figcaption>a&lt;b&gt;.yaml</figcaption>");
    expect(html).toContain('<span class="hljs-attr">kind:</span>');
    expect(html).toMatch(/<div class="note note-warn">\s*<ul>[\s\S]*<\/ul>\s*<\/div>\s*<p>続き<\/p>/);
  });
  it("目次。同じ見出しは番号で分け、h1 は使えない", () => {
    const { toc } = renderPost("k8s", "## まとめ\n\n### `cloud-gw` とは？\n\n## まとめ");
    expect(toc).toEqual([
      { id: "まとめ", label: "まとめ", level: 2 },
      { id: "cloud-gw-とは", label: "cloud-gw とは？", level: 3 },
      { id: "まとめ-2", label: "まとめ", level: 2 },
    ]);
    expect(() => renderPost("k8s", "# 題名")).toThrow("##");
  });
  it("生の HTML はタグにしない", () => {
    expect(renderPost("k8s", "<script>alert(1)</script>").html).not.toContain("<script>");
  });
});

describe("記事ごとの HTML", () => {
  const { meta } = parsePost("k8s", source());
  it("index.html の head と noscript を差し替える", () => {
    const template = readFileSync(new URL("../index.html", import.meta.url), "utf8");
    const html = blogHtml(template, { path: "/k8s", title: "a </title> $& b", description: "説明", post: meta, body: "<p>本文</p>" });
    expect(html).toContain("<title>a &lt;/title&gt; $&amp; b</title>");
    expect(html).toContain('<link rel="canonical" href="https://blogs.taramanji.com/k8s" />');
    expect(html).not.toContain("ProfilePage");
    expect(html.match(/og:url/g)).toHaveLength(1);
    expect(html).toContain('<div id="root">');
    expect(html).toContain("fonts.googleapis.com");
  });
  it("サイトマップと RSS", () => {
    expect(sitemap([meta])).toContain("<loc>https://blogs.taramanji.com/k8s</loc>");
    expect(feed([meta])).toContain("<pubDate>Tue, 29 Dec 2026 15:00:00 GMT</pubDate>");
  });
});
