import { Link } from "react-router";
import type { LinkCard } from "@/entities/link";
import { siteOrigins } from "@/shared/config/site";
import { useT } from "@/shared/lib/i18n";
import { cx } from "@/utils/cx";

const cardClass =
  "group flex h-full flex-col overflow-hidden rounded-xl border border-separator-border bg-background-primary-default outline-none lift hover:border-border-button-hover focus-visible:ring-2 focus-visible:ring-border-focus-ring";

function CardBody({ item }: { item: LinkCard }) {
  const t = useT();
  const text = (v: LinkCard["title"]) => (typeof v === "string" ? v : t(v));
  const title = text(item.title);
  // 写真（/image*.png）は面いっぱい。ロゴは同じ大きさで真ん中に置き、普段は控えめ（ホバー・フォーカスで本来の色）
  const photo = item.imgSrc.startsWith("/image") || item.imgSrc.startsWith("/profile_") || item.imgSrc.startsWith("/illust_");
  return (
    <>
      <div className="flex aspect-[16/9] w-full items-center justify-center overflow-hidden border-b border-separator-border bg-background-secondary-default">
        <img
          src={item.imgSrc}
          alt={title}
          loading="lazy"
          className={cx(
            "transition-[scale,filter,opacity] duration-500 ease-out motion-reduce:transition-none",
            photo
              ? "size-full object-cover group-hover:scale-105"
              : "h-20 w-auto max-w-[60%] rounded-lg object-contain opacity-70 grayscale group-hover:opacity-100 group-hover:grayscale-0 group-focus-visible:opacity-100 group-focus-visible:grayscale-0",
          )}
        />
      </div>
      <div className="flex flex-1 flex-col gap-1.5 p-5">
        <h3 className="text-[1.0625rem] font-semibold text-text-primary transition-colors group-hover:text-accent-300">{title}</h3>
        <p className="text-body-2-regular text-text-secondary">{text(item.description)}</p>
        {/* 旧サイトではカードの裏面にあった一言。あるときだけ見せる */}
        {item.backText != null && (
          <p className="mt-auto whitespace-pre-line pt-4 text-[0.875rem] leading-[1.75] text-text-tertiary">{text(item.backText)}</p>
        )}
      </div>
    </>
  );
}

/** リンク集のカード */
export function LinkCardsGrid({ cards }: { cards: LinkCard[] }) {
  const t = useT();
  if (!cards || cards.length === 0) {
    return <p className="text-center text-text-secondary">{t({ ja: "リンクを読み込み中...", en: "Loading links..." })}</p>;
  }
  return (
    <ul className="grid gap-4 sm:grid-cols-2 lg:grid-cols-3">
      {cards.map((item, idx) => {
        const internal = item.href.startsWith("/");
        return (
          <li key={idx}>
            {internal ? (
              <Link to={item.href} className={cardClass}>
                <CardBody item={item} />
              </Link>
            ) : (
              // 自分のブログは同じタブで開く
              <a href={item.href} {...(item.href === siteOrigins().blogs ? {} : { target: "_blank", rel: "noreferrer" })} className={cardClass}>
                <CardBody item={item} />
              </a>
            )}
          </li>
        );
      })}
    </ul>
  );
}
