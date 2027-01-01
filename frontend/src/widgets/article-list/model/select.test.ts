import { describe, expect, it, vi } from "vitest";

// API クライアントは window.location を使うので、純粋な関数のテストでは差し替える
vi.mock("@/shared/api/clients", () => ({ contentApi: {} }));
import type { ArticleOgp } from "@/entities/article";
import { descriptionFromBody } from "@/entities/article";
import { selectArticles, visibleArticles, withPosts, type LoadedPages } from "./select";

const a = (n: number, title = `記事 ${n}`): ArticleOgp => ({ title, description: "", url: `https://qiita.com/x/items/${n}` });
const page = (from: number, count: number, title?: (n: number) => string) => Array.from({ length: count }, (_, i) => a(from + i, title?.(from + i)));
const base = { cheatSheet: [] as ArticleOgp[], series: "", search: "", currentPage: 1, perPage: 6 };

describe("selectArticles", () => {
  it("未選択: そのページの記事、次ページ未取得なら 1 つ先まで", () => {
    const pages: LoadedPages = new Map([[1, page(1, 6)]]);
    const v = selectArticles({ ...base, pages });
    expect(v.items.map((x) => x.url)).toHaveLength(6);
    expect(v.totalPages).toBe(2);
    expect(v.nextDisabled).toBe(false);
  });

  it("未選択: 6 件未満のページで終わり", () => {
    const pages: LoadedPages = new Map([[1, page(1, 6)], [2, page(7, 6)], [3, page(13, 2)]]);
    expect(selectArticles({ ...base, pages, currentPage: 3 })).toMatchObject({ totalPages: 3, nextDisabled: true });
    expect(selectArticles({ ...base, pages, currentPage: 1 })).toMatchObject({ totalPages: 3, nextDisabled: false });
  });

  it("未選択: 0 件のページで終わり", () => {
    const pages: LoadedPages = new Map([[1, page(1, 6)], [2, []]]);
    expect(selectArticles({ ...base, pages })).toMatchObject({ totalPages: 1, nextDisabled: true });
  });

  it("シリーズ: 取得済みの全記事をタイトルで絞って 6 件ずつ（Project Gopher は短い語で）", () => {
    const gopher = (n: number) => (n % 2 ? `Project Gopher #${n}` : `その他 ${n}`);
    const pages: LoadedPages = new Map([[1, page(1, 6, gopher)], [2, page(7, 6, gopher)], [3, page(13, 6, gopher)]]);
    const v = selectArticles({ ...base, pages, series: "Project Gopher: Unlocking Go's Secrets" });
    expect(v.items).toHaveLength(6);
    expect(v.totalPages).toBe(2);
    expect(selectArticles({ ...base, pages, series: "Project Gopher: Unlocking Go's Secrets", currentPage: 2 }).items).toHaveLength(3);
  });

  it("検索: 大文字小文字を無視、全件表示（シリーズ内・チートシート内でも）", () => {
    const pages: LoadedPages = new Map([[1, [a(1, "Go入門"), a(2, "TypeScript"), a(3, "golang tips")]]]);
    expect(selectArticles({ ...base, pages, search: "GO" }).items.map((x) => x.title)).toEqual(["Go入門", "golang tips"]);
    const cheat = [a(10, "Vim"), a(11, "SQL")];
    expect(selectArticles({ ...base, pages, cheatSheet: cheat, series: "チートシート", search: "vi" }).items.map((x) => x.title)).toEqual(["Vim"]);
  });

  it("チートシート: 全件・ページ送りなし", () => {
    const cheat = page(1, 17);
    expect(selectArticles({ ...base, pages: new Map(), cheatSheet: cheat, series: "チートシート" })).toMatchObject({ paginated: false, totalPages: 1 });
  });
});

describe("visibleArticles / descriptionFromBody", () => {
  it("タイトルなしと重複 URL は出さない", () => {
    expect(visibleArticles([a(1), { ...a(2), title: " " }, a(1)]).map((x) => x.url)).toEqual([a(1).url]);
  });
  it("Markdown を除いて 200 文字", () => {
    expect(descriptionFromBody("# 見出し\n**太字** と `code` と [リンク](https://x)\n```\nblock\n```")).toBe("見出し 太字 と  と リンク");
    expect(descriptionFromBody("あ".repeat(250))).toBe("あ".repeat(200) + "...");
  });
});

describe("withPosts（ブログの記事を混ぜる）", () => {
  const q = (n: number, date: string): ArticleOgp => ({ ...a(n), date, source: "qiita" });
  const post = (slug: string, date: string): ArticleOgp => ({ title: slug, description: "", url: `https://blogs.taramanji.com/${slug}`, date, source: "blog" });
  const titles = (items?: ArticleOgp[]) => items?.map((x) => x.title);
  const p1 = [q(1, "2026-12-20"), q(2, "2026-12-10")];

  it("日付順に混ぜて切り直す。同じ日はブログが先", () => {
    const { pages } = withPosts(new Map([[1, p1], [2, [q(3, "2026-11-01")]]]), [post("new", "2026-12-31"), post("same", "2026-12-10"), post("old", "2026-01-01")], 2);
    expect([...pages.values()].map(titles)).toEqual([["new", "記事 1"], ["same", "記事 2"], ["記事 3", "old"], []]);
  });

  it("Qiita の続きがあるうちは、取得済みより古いブログの記事をページに出さない（検索の対象には入れる）", () => {
    const { pages, all } = withPosts(new Map([[1, p1]]), [post("old", "2026-01-01")], 2);
    expect(titles(pages.get(1))).toEqual(["記事 1", "記事 2"]);
    expect(pages.has(2)).toBe(false);
    expect(titles(all)).toEqual(["記事 1", "記事 2", "old"]);
  });

  it("Qiita が 0 件でもブログの記事を出す", () => {
    expect(selectArticles({ ...base, pages: new Map([[1, []]]), posts: [post("new", "2026-12-31")] })).toMatchObject({ totalPages: 1, nextDisabled: true, items: [{ title: "new" }] });
  });

  it("日付が取れない Qiita の記事は、ブログの後", () => {
    expect(titles(withPosts(new Map([[1, [a(1)]]]), [post("new", "2026-12-31")], 2).all)).toEqual(["new", "記事 1"]);
  });
});
