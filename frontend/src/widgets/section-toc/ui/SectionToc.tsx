import { useEffect, useRef, useState } from "react";
import { useT } from "@/shared/lib/i18n";
import { cx } from "@/utils/cx";

export type SectionTocItem = { id: string; label: string };

/** 見出しが目次の下端からこれだけ下に入ったら、その見出しを「今いる」とみなす */
const ACTIVE_SLACK = 24;
/** Section の scroll-mt-14（px） */
const SECTION_SCROLL_MARGIN = 56;

/**
 * ページ内の見出しへ飛ぶ目次。スクロールで目次の位置を越えると、ヘッダーのすぐ下に貼り付いてついてくる。
 * 今いる見出しをハイライトする（目次より上にいる間はどれも光らせない）。
 */
export function SectionToc({ items }: { items: SectionTocItem[] }) {
  const t = useT();
  const navRef = useRef<HTMLElement>(null);
  const listRef = useRef<HTMLOListElement>(null);
  const [active, setActive] = useState<string | null>(null);
  const [stuck, setStuck] = useState(false);

  // 今いる見出しと、目次が貼り付いているかをスクロールのたびに求める（項目は数個なので毎回測る）
  useEffect(() => {
    const nav = navRef.current;
    if (!nav) return;
    let frame = 0;
    const update = () => {
      frame = 0;
      const navRect = nav.getBoundingClientRect();
      const stickyTop = parseFloat(getComputedStyle(nav).top) || 0;
      const isStuck = navRect.top <= stickyTop + 0.5 && window.scrollY > 0;
      setStuck(isStuck);
      // 貼り付く前（目次より上を読んでいる間）はどれも光らせない
      if (!isStuck) {
        setActive(null);
        return;
      }
      const line = navRect.bottom + ACTIVE_SLACK;
      let current: string | null = null;
      for (const item of items) {
        const el = document.getElementById(item.id);
        if (el && el.getBoundingClientRect().top <= line) current = item.id;
      }
      // 最後の見出しが短くて上まで来られないときは、ページの一番下で最後を光らせる
      const atBottom = window.innerHeight + window.scrollY >= document.documentElement.scrollHeight - 2;
      if (atBottom && current) current = items[items.length - 1]?.id ?? current;
      setActive(current);
    };
    const schedule = () => {
      if (!frame) frame = requestAnimationFrame(update);
    };
    update();
    window.addEventListener("scroll", schedule, { passive: true });
    window.addEventListener("resize", schedule);
    // 中身（イベント・記事など）が後から読み込まれて見出しの位置が動くのにも追従する
    const ro = new ResizeObserver(schedule);
    ro.observe(document.body);
    return () => {
      if (frame) cancelAnimationFrame(frame);
      window.removeEventListener("scroll", schedule);
      window.removeEventListener("resize", schedule);
      ro.disconnect();
    };
  }, [items]);

  // 見出しへ飛んだとき、貼り付いた目次の下に見出しが隠れないよう、スクロールの上端をずらす。
  // Section の scroll-mt-14（ヘッダーの高さ）と足し算になるので、その分は引く
  useEffect(() => {
    const nav = navRef.current;
    if (!nav) return;
    const root = document.documentElement;
    const prev = root.style.scrollPaddingTop;
    const apply = () => {
      const stickyTop = parseFloat(getComputedStyle(nav).top) || 0;
      root.style.scrollPaddingTop = `${Math.max(0, stickyTop + nav.offsetHeight - SECTION_SCROLL_MARGIN)}px`;
    };
    apply();
    const ro = new ResizeObserver(apply);
    ro.observe(nav);
    window.addEventListener("resize", apply);
    return () => {
      ro.disconnect();
      window.removeEventListener("resize", apply);
      root.style.scrollPaddingTop = prev;
    };
  }, []);

  // 狭い画面で目次が横にあふれるときは、今いる項目が見えるよう目次だけを横に送る（ページは動かさない）
  useEffect(() => {
    const list = listRef.current;
    if (!list || !active) return;
    const link = list.querySelector<HTMLElement>(`[data-toc-id="${CSS.escape(active)}"]`);
    if (!link) return;
    const left = link.offsetLeft - list.offsetLeft;
    const right = left + link.offsetWidth;
    if (left < list.scrollLeft || right > list.scrollLeft + list.clientWidth) {
      list.scrollTo({ left: Math.max(0, left - 16), behavior: "smooth" });
    }
  }, [active]);

  return (
    <nav
      ref={navRef}
      aria-label={t({ ja: "目次", en: "Contents" })}
      className={cx(
        // ヘッダーの高さ: スマホは h-14 + 流れる文字の段 h-8 + 線 1px、sm 以上は h-14
        "sticky top-[calc(5.5rem+1px)] z-40 sm:top-14 -mx-4 border-y px-4 backdrop-blur-md transition-colors duration-200 sm:-mx-6 sm:px-6",
        stuck ? "border-t-transparent border-b-separator-border bg-background-full/80" : "border-separator-border bg-transparent",
      )}
    >
      <ol ref={listRef} className="flex gap-x-6 overflow-x-auto py-4 [scrollbar-width:none] [&::-webkit-scrollbar]:hidden">
        {items.map((item) => {
          const isActive = item.id === active;
          return (
            <li key={item.id} className="shrink-0">
              <a
                href={`#${item.id}`}
                data-toc-id={item.id}
                aria-current={isActive ? "location" : undefined}
                className={cx(
                  "press inline-block rounded text-body-2-semibold whitespace-nowrap underline-offset-4 outline-none hover:text-text-primary hover:underline focus-visible:ring-2 focus-visible:ring-border-focus-ring",
                  isActive ? "text-accent-300 underline decoration-accent-400 decoration-2" : "text-text-secondary",
                )}
                lang="en"
              >
                {item.label}
              </a>
            </li>
          );
        })}
      </ol>
    </nav>
  );
}
