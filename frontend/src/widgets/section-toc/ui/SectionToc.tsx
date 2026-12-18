import { useT } from "@/shared/lib/i18n";

export type SectionTocItem = { id: string; label: string };

/** ページ内の見出しへ飛ぶ目次 */
export function SectionToc({ items }: { items: SectionTocItem[] }) {
  const t = useT();
  return (
    <nav aria-label={t({ ja: "目次", en: "Contents" })} className="border-y border-separator-border py-4">
      <ol className="flex flex-wrap gap-x-6 gap-y-2">
        {items.map((item) => (
          <li key={item.id}>
            <a
              href={`#${item.id}`}
              className="press inline-block rounded text-body-2-semibold text-text-secondary underline-offset-4 outline-none hover:text-text-primary hover:underline focus-visible:ring-2 focus-visible:ring-border-focus-ring"
              lang="en"
            >
              {item.label}
            </a>
          </li>
        ))}
      </ol>
    </nav>
  );
}
