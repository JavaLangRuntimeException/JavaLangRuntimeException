export type PostMeta = {
  slug: string;
  title: string;
  /** YYYY-MM-DD */
  date: string;
  updated?: string;
  description: string;
  tags: string[];
  /** 共有されたときに出す画像（公開するときに題名から作る） */
  image?: string;
};
export type TocItem = { id: string; label: string; level: 2 | 3 };
export type PostBody = { html: string; toc: TocItem[] };
export type Post = PostMeta & PostBody;
