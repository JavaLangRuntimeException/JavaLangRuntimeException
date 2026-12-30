import type { PostBody, PostMeta } from "../model/types";

// 記事はビルドに含める（content/blog/*.md を plugins/blog.ts が変換する）。一覧は題名などだけ、本文は開いたときに読む
const metas = import.meta.glob<PostMeta | null>(["/content/blog/*.md", "!/content/blog/README.md"], { eager: true, query: "?meta", import: "default" });
const bodies = import.meta.glob<PostBody | null>(["/content/blog/*.md", "!/content/blog/README.md"], { import: "default" });

/** 新しい順。下書きは開発サーバーでだけ入る */
export const posts: PostMeta[] = Object.values(metas)
  .filter((p): p is PostMeta => p !== null)
  .sort((a, b) => b.date.localeCompare(a.date) || a.slug.localeCompare(b.slug));

export const findPost = (slug: string | undefined) => posts.find((p) => p.slug === slug);

export async function loadPostBody(slug: string): Promise<PostBody | null> {
  return (await bodies[`/content/blog/${slug}.md`]?.()) ?? null;
}
