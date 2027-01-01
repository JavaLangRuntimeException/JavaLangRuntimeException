/** 記事の OGP（旧 src/feature/articles/types.ts と同じ形） */
export interface ArticleOgp {
  title: string;
  description: string;
  url: string;
  images?: string[];
  tags?: string[];
  /** 公開した日（YYYY-MM-DD） */
  date?: string;
  /** 置いてある場所。Qiita の記事は別のタブで開く */
  source?: "blog" | "qiita";
}
