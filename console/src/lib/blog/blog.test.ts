/// <reference types="node" />
import { existsSync, readFileSync } from "node:fs";
import { describe, expect, it } from "vitest";
import { blockInsert } from "./insert";
import { parseDraft, renderPost, serializeDraft, slugProblem, toMeta, type Draft } from "./markdown";
import { imageName, indexFiles, postFiles } from "./publish";

const draft: Draft = { title: 'k8s: "入門" & <b>', date: "2026-12-30", updated: "", description: "説明", tags: "kubernetes, namespace", markdown: "![図](images/01.png)\n\n本文\n" };

describe("下書きのファイル", () => {
  it("書いて読むと元に戻る", () => {
    expect(parseDraft(serializeDraft(draft))).toEqual(draft);
    const empty = { ...draft, title: "", description: "", tags: "", date: "", markdown: "" };
    expect(parseDraft(serializeDraft(empty))).toEqual(empty);
    expect(parseDraft(serializeDraft({ ...draft, markdown: "---\n区切り\n---\n" })).markdown).toBe("---\n区切り\n---\n");
  });
  it("--- のない .md は全部が本文", () => expect(parseDraft("## a\n").markdown).toBe("## a\n"));
  it("公開できる形か", () => {
    expect(toMeta("k8s", draft)).toEqual({ slug: "k8s", title: draft.title, date: "2026-12-30", description: "説明", tags: ["kubernetes", "namespace"], image: "https://blog-storage-cloud.taramanji.com/k8s/01.png" });
    expect(() => toMeta("k8s", { ...draft, title: " " })).toThrow("題名");
    for (const s of ["index", "posts", "A", "a_b", "../a", ""]) expect(slugProblem(s)).not.toBe("");
  });
});

describe("renderPost", () => {
  it("画像は公開バケット、外部のリンクは別のタブ", () => {
    const { html } = renderPost("k8s", "![図](images/01.png)\n\n[公式](https://kubernetes.io/) [上](#a)");
    expect(html).toContain('src="https://blog-storage-cloud.taramanji.com/k8s/01.png"');
    expect(html).toContain('<a href="https://kubernetes.io/" target="_blank" rel="noopener noreferrer">');
    expect(html).toContain('<a href="#a">');
    expect(() => renderPost("k8s", "![x](../other/01.png)")).toThrow();
  });
  it("ファイル名付きのコード・補足・目次", () => {
    const { html, toc } = renderPost("k8s", "## まとめ\n\n```yaml:a<b>.yaml\nkind: Pod\n```\n\n:::note warn\n- 一つ\n:::\n\n続き\n\n## まとめ");
    expect(html).toContain("<figcaption>a&lt;b&gt;.yaml</figcaption>");
    expect(html).toContain('<span class="hljs-attr">kind:</span>');
    expect(html).toMatch(/<div class="note note-warn">\s*<ul>[\s\S]*<\/ul>\s*<\/div>\s*<p>続き<\/p>/);
    expect(toc.map((t) => t.id)).toEqual(["まとめ", "まとめ-2"]);
    expect(() => renderPost("k8s", "# 題名")).toThrow("##");
  });
  it("生の HTML・スクリプトの URL・SSI の命令は通さない", () => {
    const { html } = renderPost("k8s", '<script>alert(1)</script>\n\n[x](javascript:alert(1))\n\n<!--# include virtual="/etc" -->');
    expect(html).not.toMatch(/<script|href="javascript|<!--/);
  });
});

describe("公開するファイル", () => {
  const meta = toMeta("k8s", { ...draft, title: 'a </title><!--# echo --> "b"', description: "</script><!--# x -->" });
  it("題名や説明はエスケープし、SSI の命令は用意した 2 つだけ", () => {
    const [data, html] = postFiles(meta, renderPost("k8s", draft.markdown));
    expect(JSON.parse(data.body)).toMatchObject({ slug: "k8s", toc: [] });
    expect(html.key).toBe("posts/k8s.html");
    expect(html.body.match(/<!--#/g)).toHaveLength(2);
    expect(html.body).toContain('<link rel="canonical" href="https://blogs.taramanji.com/k8s" />');
    expect(html.body.match(/<\/script>/g)).toHaveLength(1);
  });
  it("一覧は新しい順。サイトマップと RSS も作る", () => {
    const files = Object.fromEntries(indexFiles([{ ...meta, revision: "1" }, { ...meta, slug: "new", date: "2027-01-01", revision: "2" }]).map((f) => [f.key, f.body]));
    expect((JSON.parse(files["posts/index.json"]) as { slug: string }[]).map((p) => p.slug)).toEqual(["new", "k8s"]);
    expect(files["posts/sitemap.xml"]).toContain("<loc>https://blogs.taramanji.com/k8s</loc>");
    expect(files["posts/feed.xml"]).toContain("<pubDate>Tue, 29 Dec 2026 15:00:00 GMT</pubDate>");
  });
});

it("画像の名前は URL に使える文字とハッシュ", async () => {
  expect(await imageName(new File(["a"], "スクリーンショット 2026-12-30 10.00.PNG"))).toMatch(/^2026-12-30-10-00-[0-9a-f]{8}\.png$/);
  expect(await imageName(new File(["a"], "図.png"))).not.toBe(await imageName(new File(["b"], "図.png")));
  await expect(imageName(new File([""], "a.svg"))).rejects.toThrow("a.svg");
});

describe("blockInsert", () => {
  const apply = (doc: string, at: number) => {
    const c = blockInsert(doc, at, ["X"]);
    return doc.slice(0, c.from) + c.insert + doc.slice(c.to);
  };
  it("段落の間に 1 行ずつ空けて入る", () => {
    expect(apply("", 0)).toBe("X\n");
    expect(apply("一二\n\n三", 1)).toBe("一二\n\nX\n\n三");
    expect(apply("一二\n\n三", 3)).toBe("一二\n\nX\n\n三");
    expect(apply("一\n三", 2)).toBe("一\n\nX\n\n三");
    expect(apply("一", 0)).toBe("X\n\n一");
    expect(apply("一", 1)).toBe("一\n\nX\n");
  });
});

// プレビューがブログと同じ見た目になるように、本文の CSS は同じファイルを 2 か所に置いている
it.skipIf(!existsSync("../frontend"))("本文の CSS がブログと同じ", () => {
  expect(readFileSync("src/components/blog/post.css", "utf8")).toBe(readFileSync("../frontend/src/widgets/post-article/ui/post.css", "utf8"));
});
