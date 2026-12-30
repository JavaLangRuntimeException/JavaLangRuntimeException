export type PostMeta = {
  slug: string;
  title: string;
  /** YYYY-MM-DD */
  date: string;
  updated?: string;
  description: string;
  tags: string[];
  /** 共有されたときに出す画像（なければ記事の最初の画像） */
  image?: string;
  draft: boolean;
};
export type TocItem = { id: string; label: string; level: 2 | 3 };
export type PostBody = {
  html: string;
  toc: TocItem[];
  /** 元のファイルの版（開発サーバーだけ。画像を足すときに、ファイルが変わっていないか確かめる） */
  revision?: string;
};
