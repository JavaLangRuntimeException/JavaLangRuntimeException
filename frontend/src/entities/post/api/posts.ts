import type { Post, PostMeta } from "../model/types";

// 記事は管理画面（/admin）のエディタが公開バケットに書き出したもの。/_data/ は nginx（開発では Vite）がバケットの posts/ から取って返す
async function read<T>(name: string): Promise<T | null> {
  const res = await fetch(`/_data/${name}.json`);
  if (res.status === 404) return null;
  if (!res.ok) throw new Error(`HTTP ${res.status}`);
  return (await res.json()) as T;
}

/** 新しい順（エディタが並べて書く）。まだ 1 件も公開していなければ空 */
export const fetchPosts = async () => (await read<PostMeta[]>("index")) ?? [];

/** ない記事は null */
export const fetchPost = (slug: string) => (/^[a-z0-9-]+$/.test(slug) && slug !== "index" ? read<Post>(slug) : Promise.resolve(null));
