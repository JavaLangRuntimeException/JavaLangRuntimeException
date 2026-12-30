export type PostMeta = {
  slug: string;
  title: string;
  /** YYYY-MM-DD */
  date: string;
  updated?: string;
  description: string;
  tags: string[];
};
export type TocItem = { id: string; label: string; level: 2 | 3 };
export type Post = PostMeta & { html: string; toc: TocItem[] };
