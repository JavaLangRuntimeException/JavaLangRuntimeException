import { strToU8, zipSync } from "fflate";
import { describe, expect, it } from "vitest";
import { mapImages, readPost, toDraft, zipName } from "./import";

const TODAY = "2026-12-31";
const zip = (files: Record<string, string>, name = "my-post.zip") => new File([zipSync(Object.fromEntries(Object.entries(files).map(([k, v]) => [k, strToU8(v)]))) as Uint8Array<ArrayBuffer>], name);

describe("mapImages", () => {
  const up = (s: string) => mapImages(s, (src) => `<${src}>`.toUpperCase());
  it("画像の場所だけを変える", () => {
    expect(up('a ![x](b.png "t") [l](c.png)')).toBe('a ![x](<B.PNG> "t") [l](c.png)');
    expect(up("![](a b(1).png)")).toBe("![](<A B(1).PNG>)");
    expect(up("![](<a b.png>)")).toBe("![](<A B.PNG>)");
    expect(up(`<img width="3" alt='y' src="b.png">`)).toBe("![y](<B.PNG>)");
  });
  it("コードの中は変えない", () => {
    const code = "`![x](b.png)`\n\n```md\n![x](b.png)\n~~~\n```\n\n~~~\n<img src=\"b.png\">\n~~~";
    expect(up(code)).toBe(code);
    expect(up(`${code}\n![x](b.png)`)).toBe(`${code}\n![x](<B.PNG>)`);
  });
});

describe("toDraft", () => {
  it("題名がなければ最初の # 見出し", () => {
    expect(toDraft("\uFEFF# 題名\r\n\r\n本文\r\n", TODAY)).toEqual({ title: "題名", date: TODAY, updated: "", description: "", tags: "", markdown: "本文\n" });
    expect(toDraft("## 節\n", TODAY)).toMatchObject({ title: "", markdown: "## 節\n" });
  });
  it("Qiita・Zenn の設定", () => {
    expect(toDraft("---\ntitle: 'a'\ntags:\n  - Go\n  - \"k8s\"\nprivate: false\ndate: 2026-01-02T03:04:05+09:00\n---\n\n本文", TODAY)).toMatchObject({ title: "a", tags: "Go, k8s", date: "2026-01-02", markdown: "本文" });
    expect(toDraft('---\ntitle: "a"\ntopics: ["go", "k8s"]\n---\n本文', TODAY).tags).toBe("go, k8s");
    expect(toDraft("---\ntags: go, k8s\n---\n本文", TODAY).tags).toBe("go, k8s");
  });
});

describe("readPost", () => {
  it("zip の .md と、本文で使っている画像", async () => {
    const post = await readPost(
      zip({
        "k8s-namespace/article.md": "# t\n\n![a](images/01.png) ![b](./images/%E5%9B%B3%201.PNG) ![c](https://example.com/x.png) ![d](images/none.png) ![e](images/v.svg)",
        "k8s-namespace/images/01.png": "1",
        "k8s-namespace/images/図 1.PNG": "2",
        "k8s-namespace/images/02.png": "3",
        "k8s-namespace/images/v.svg": "4",
        "__MACOSX/k8s-namespace/._article.md": "x",
      }),
      TODAY,
    );
    expect(post.slug).toBe("k8s-namespace");
    expect(await Promise.all([...post.images].map(async ([src, f]) => [src, f.name, await f.text()]))).toEqual([
      ["images/01.png", "01.png", "1"],
      ["./images/%E5%9B%B3%201.PNG", "図 1.PNG", "2"],
    ]);
    expect(post.missing).toEqual(["images/none.png", "images/v.svg"]);
    expect(post.unused).toEqual(["k8s-namespace/images/02.png"]);
  });
  it("URL の名前の候補", async () => {
    expect((await readPost(zip({ "article.md": "a" }), TODAY)).slug).toBe("my-post");
    expect((await readPost(new File(["a"], "Hello World.md"), TODAY)).slug).toBe("hello-world");
    expect((await readPost(new File(["a"], "記事.md"), TODAY)).slug).toBe("");
  });
  it("取り込めないもの", async () => {
    await expect(readPost(new File(["a"], "a.txt"), TODAY)).rejects.toThrow(".md か .zip");
    await expect(readPost(new File(["a"], "a.zip"), TODAY)).rejects.toThrow("開けません");
    await expect(readPost(zip({ "a.png": "1" }), TODAY)).rejects.toThrow(".md がありません");
    await expect(readPost(zip({ "a.md": "1", "b.md": "2" }), TODAY)).rejects.toThrow("1 つに");
  });
});

it("UTF-8 の印がない zip の日本語の名前", () => {
  const raw = (bytes: Iterable<number>) => String.fromCharCode(...bytes);
  expect(zipName(raw(new TextEncoder().encode("ガ.png".normalize("NFD"))))).toBe("ガ.png");
  expect(zipName(raw([0x90, 0x7d, 0x2e, 0x70, 0x6e, 0x67]))).toBe("図.png");
  expect(zipName("図.png")).toBe("図.png");
});
