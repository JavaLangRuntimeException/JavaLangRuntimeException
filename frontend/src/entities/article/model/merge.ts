import { isBlogHost, siteOrigins } from "@/shared/config/site";
import type { ArticleOgp } from "./types";

type BlogPost = { slug: string; title: string; description: string; tags: string[]; date: string; image?: string };

/** 技術ブログの記事を、Qiita の記事と同じ形にする */
export const fromPost = (post: BlogPost): ArticleOgp => ({
  title: post.title,
  description: post.description,
  url: `${isBlogHost() ? "" : siteOrigins().blogs}/${post.slug}`,
  images: post.image ? [post.image] : [],
  tags: post.tags,
  date: post.date,
  source: "blog",
});

/** ブログと Qiita の記事を、新しい順に混ぜる（どちらも新しい順に並んでいる前提。同じ日はブログが先。日付が取れない Qiita の記事は、ブログより後） */
export function mergeByDate(posts: ArticleOgp[], qiita: ArticleOgp[]): ArticleOgp[] {
  const out: ArticleOgp[] = [];
  let i = 0;
  for (const q of qiita) {
    while (i < posts.length && (posts[i].date ?? "") >= (q.date ?? "")) out.push(posts[i++]);
    out.push(q);
  }
  return [...out, ...posts.slice(i)];
}
