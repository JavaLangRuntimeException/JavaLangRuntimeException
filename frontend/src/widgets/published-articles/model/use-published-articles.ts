import { useQuery } from "@tanstack/react-query";
import { fetchQiitaProfile, fromPost, mergeByDate, type ArticleOgp } from "@/entities/article";
import { fetchPosts } from "@/entities/post";
import { contentApi } from "@/shared/api/clients";

type Item = { url: string; title: string; tags: string[]; date?: string };

const LATEST = 3;

const toArticles = (items: Item[]): ArticleOgp[] =>
  items
    .map((item) => ({ url: item.url, title: item.title || "", description: "", images: [], tags: item.tags || [], date: item.date, source: "qiita" as const }))
    .filter((a) => a.title && a.title.trim() !== "");

/**
 * トップの記事一覧（旧 page.tsx と同じ組み立て）
 *  - Pickup / スクレイピングの最新記事: Qiita のプロフィールから
 *  - Latest: ブログの記事と、Qiita API の新しい順（上の 2 つと重ならないもの）を混ぜて、新しい 3 件
 */
export function usePublishedArticles() {
  return useQuery({
    queryKey: ["published-articles"],
    staleTime: 5 * 60_000,
    queryFn: async () => {
      // ブログの一覧が取れなくても、Qiita の記事は出す
      const [scrape, api, posts] = await Promise.all([
        fetchQiitaProfile(),
        contentApi.listQiitaItems({ page: 1, includeTags: true, perPage: 10 }),
        fetchPosts().catch(() => []),
      ]);
      const excluded = new Set([...scrape.pickupArticles, ...scrape.latestArticles].map((a) => a.url));
      const latest = api.items
        .filter((item) => !excluded.has(item.url))
        .slice(0, LATEST)
        .map((item) => ({ url: item.url, title: item.title, tags: item.tags.map((t) => t.name), date: item.createdAt.slice(0, 10) }));
      return {
        pickupArticles: toArticles(scrape.pickupArticles),
        latestArticlesFromScrape: toArticles(scrape.latestArticles),
        // 共有の画像はほかの記事に合わせて出さない
        latestArticles: mergeByDate(posts.map((p) => ({ ...fromPost(p), images: [] })), toArticles(latest)).slice(0, LATEST),
      };
    },
  });
}
