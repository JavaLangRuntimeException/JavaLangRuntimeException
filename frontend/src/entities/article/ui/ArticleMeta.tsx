import { BLOG_NAME } from "@/shared/config/site";
import type { ArticleOgp } from "../model/types";

/** 記事の置き場所と日付（「Qiita · 2026-12-31」） */
export function ArticleMeta({ source, date }: Pick<ArticleOgp, "source" | "date">) {
  if (!source) return null;
  return (
    <p className="meta">
      {source === "blog" ? BLOG_NAME : "Qiita"}
      {date && (
        <>
          {" · "}
          <time dateTime={date}>{date}</time>
        </>
      )}
    </p>
  );
}

/** ブログは同じタブ、Qiita（外部）は別のタブで開く */
export const linkTarget = (source: ArticleOgp["source"]) => (source === "blog" ? {} : { target: "_blank", rel: "noopener noreferrer" });
