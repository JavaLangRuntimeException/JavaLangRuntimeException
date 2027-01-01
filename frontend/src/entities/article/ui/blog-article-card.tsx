import { useT } from "@/shared/lib/i18n";
import { cx } from "@/utils/cx";
import type { ArticleOgp } from "../model/types";
import { ArticleMeta, linkTarget } from "./ArticleMeta";

export interface BlogArticleCardProps {
  title: string;
  description?: string;
  url: string;
  image?: string;
  tags?: string[];
  date?: string;
  source?: ArticleOgp["source"];
}

/** 記事のカード。画像・置き場所と日付・タイトル・説明・タグ（最大 8 個）・「記事を読む →」 */
export function BlogArticleCard({ title, description, url, image, tags = [], date, source }: BlogArticleCardProps) {
  const t = useT();
  return (
    <a
      href={url}
      {...linkTarget(source)}
      className={cx(
        "group flex flex-col overflow-hidden rounded-xl border border-border-button-default bg-background-primary-default",
        "lift hover:bg-background-primary-hover",
        "outline-none focus-visible:ring-2 focus-visible:ring-border-focus-ring",
      )}
    >
      {image && (
        <div className="aspect-[1200/630] w-full overflow-hidden border-b border-separator-border bg-background-secondary-default">
          <img src={image} alt={title || t({ ja: "Qiita 記事一覧", en: "Qiita articles" })} loading="lazy" className="size-full object-cover brightness-[0.82] transition-[filter] duration-300 group-hover:brightness-100 group-focus-visible:brightness-100 motion-reduce:transition-none" />
        </div>
      )}
      <div className="flex flex-1 flex-col gap-3 p-5">
        <ArticleMeta source={source} date={date} />
        <h2 className="line-clamp-2 text-headline-semibold text-text-primary group-hover:text-accent-300">{title}</h2>
        {description && <p className="line-clamp-4 text-body-2-regular text-text-secondary">{description}</p>}
        {tags.length > 0 && (
          <ul className="flex flex-wrap gap-1.5" aria-label={t({ ja: "タグ", en: "Tags" })}>
            {tags.slice(0, 8).map((tag) => (
              <li key={tag} className="rounded-md bg-background-secondary-default px-2 py-0.5 text-caption-1-medium text-text-secondary">
                {tag}
              </li>
            ))}
          </ul>
        )}
        <span className="mt-auto pt-1 text-body-2-semibold text-accent-300">
          {t({ ja: "記事を読む", en: "Read article" })} <span aria-hidden="true">→</span>
        </span>
      </div>
    </a>
  );
}
