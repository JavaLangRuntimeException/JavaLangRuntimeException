import { NavLink, Link } from "react-router";
import { useAtomValue } from "jotai";
import { AccessLogoutButton } from "@/features/access-logout";
import { LocaleToggle } from "@/features/locale-switch";
import { BLOG_NAME, isAccessProtectedEnv, isBlogHost, siteOrigins } from "@/shared/config/site";
import { useT } from "@/shared/lib/i18n";
import { navLockedAtom } from "@/shared/model/nav-lock";
import { cx } from "@/utils/cx";
import { HeaderMarquee } from "./HeaderMarquee";

// 選択中のページの色（Links 青・Blog 橙・Contact 緑・Ask Me 紫）。ナビの識別色はトークンの例外（CLAUDE.md）
const BLOG = "blog"; // ページではなく、技術ブログのホスト（blogs.taramanji.com）へ
const NAV = [
  { to: "/link", label: "Links", active: "bg-blue-600 shadow-blue-500/30" },
  { to: BLOG, label: "Blog", active: "bg-orange-700 shadow-orange-700/30" },
  { to: "/contact", label: "Contact", active: "bg-emerald-700 shadow-emerald-700/30" },
  { to: "/reserve", label: "Ask Me", active: "bg-violet-600 shadow-violet-500/30" },
] as const;
type NavItem = (typeof NAV)[number];

const PEEK = "pointer-events-none absolute top-1/2 z-10 -translate-y-1/2 opacity-0 transition-transform duration-300 ease-out motion-reduce:transition-none";
const BAR = "sticky top-0 z-50 w-full overflow-x-clip border-b border-separator-border bg-background-full/80 backdrop-blur-md";
const LOGO = "flex shrink-0 items-center gap-2 rounded-lg text-headline-semibold whitespace-nowrap text-text-primary outline-none transition-transform focus-visible:ring-2 focus-visible:ring-border-focus-ring active:scale-[.97]";

const itemClass = (item: NavItem, isActive: boolean) =>
  cx(
    "group relative overflow-hidden rounded-lg px-2 py-2 text-body-2-medium outline-none transition-all duration-200 sm:px-3 sm:text-body-medium",
    "focus-visible:ring-2 focus-visible:ring-border-focus-ring active:scale-[.97]",
    isActive ? cx("text-text-white shadow-lg", item.active) : "text-text-secondary hover:bg-background-secondary-hover hover:text-text-primary",
  );

function NavLabel({ label, isActive }: { label: string; isActive: boolean }) {
  return (
    <>
      <span className="relative z-20">{label}</span>
      {/* 旧サイトと同じ: 選択中は右から Qiitan、それ以外は左から Gopher が顔を出す */}
      {isActive ? (
        <span
          aria-hidden="true"
          className={cx(PEEK, "end-0 translate-x-full group-hover:translate-x-1/2 group-hover:opacity-100 group-active:translate-x-1/2 group-active:opacity-100")}
        >
          <img src="/qiitan.png" alt="" width={30} height={30} className="size-[30px] -rotate-45" />
        </span>
      ) : (
        <span
          aria-hidden="true"
          className={cx(PEEK, "start-0 -translate-x-full group-hover:-translate-x-1/2 group-hover:opacity-100 group-active:-translate-x-1/2 group-active:opacity-100")}
        >
          <img src="/gopher.png" alt="" width={30} height={30} className="size-[30px] rotate-45" />
        </span>
      )}
    </>
  );
}

/** 技術ブログ（blogs.taramanji.com）のヘッダー。左は記事の一覧へ、ナビはサイト本体のページへ。スマホではナビを下の段に置く */
function BlogHeader() {
  const t = useT();
  const { site, blogs } = siteOrigins();
  return (
    <header className={BAR}>
      <div className="mx-auto flex max-w-5xl flex-wrap items-center gap-x-2 px-3 sm:h-14 sm:flex-nowrap sm:gap-x-4 sm:px-4">
        <Link to="/" className={cx(LOGO, "me-auto")}>
          <img src="/logo-mark.svg" alt="" width={45} height={28} className="hidden h-7 w-auto sm:block" />
          {BLOG_NAME}
        </Link>
        <nav
          aria-label={t({ ja: "メイン", en: "Main" })}
          className="order-last flex w-full items-center justify-between gap-0.5 border-t border-separator-border py-1 whitespace-nowrap sm:order-none sm:w-auto sm:gap-1 sm:border-t-0 sm:py-0"
        >
          {NAV.map((item) => {
            const isActive = item.to === BLOG;
            return (
              <a key={item.to} href={isActive ? blogs : site + item.to} aria-current={isActive ? "true" : undefined} className={itemClass(item, isActive)}>
                <NavLabel label={item.label} isActive={isActive} />
              </a>
            );
          })}
        </nav>
        <a href={site} className="rounded-lg px-2 py-2 text-body-2-medium text-text-secondary outline-none press hover:text-text-primary focus-visible:ring-2 focus-visible:ring-border-focus-ring">
          taramanji.com
        </a>
        <div className="flex h-14 items-center gap-2">
          <LocaleToggle />
          {isAccessProtectedEnv() && <AccessLogoutButton className="hidden sm:inline-flex" />}
        </div>
      </div>
    </header>
  );
}

function MainHeader() {
  const locked = useAtomValue(navLockedAtom);
  const t = useT();
  // stg・dev01〜03 は Cloudflare Access の後ろなので、別のアカウントで入り直せるようログアウトを出す
  const accessLogout = isAccessProtectedEnv();
  return (
    <header className={BAR}>
      <div className="mx-auto flex h-14 max-w-5xl items-center justify-between gap-2 px-3 sm:gap-4 sm:px-4">
        <Link to="/" className={LOGO}>
          <img src="/logo-mark.svg" alt="" width={45} height={28} className="h-7 w-auto" />
          taramanji
        </Link>
        <div className="hidden min-w-0 flex-1 overflow-hidden sm:block">
          <HeaderMarquee />
        </div>
        <nav aria-label={t({ ja: "メイン", en: "Main" })} className="flex min-w-0 items-center gap-0.5 whitespace-nowrap sm:gap-1">
          {NAV.map((item) => {
            const lock = { "aria-disabled": locked, tabIndex: locked ? -1 : undefined };
            const lockClass = locked && "pointer-events-none opacity-50";
            return item.to === BLOG ? (
              <a key={item.to} href={siteOrigins().blogs} {...lock} className={cx(itemClass(item, false), lockClass)}>
                <NavLabel label={item.label} isActive={false} />
              </a>
            ) : (
              <NavLink key={item.to} to={item.to} {...lock} className={({ isActive }) => cx(itemClass(item, isActive), lockClass)}>
                {({ isActive }) => <NavLabel label={item.label} isActive={isActive} />}
              </NavLink>
            );
          })}
        </nav>
        {/* スマホではナビで横幅が埋まるので、言語の切り替えは下の段に置く */}
        <LocaleToggle className="hidden sm:inline-flex" />
        {accessLogout && <AccessLogoutButton className="hidden sm:inline-flex" />}
      </div>
      <div className="h-8 overflow-hidden border-t border-separator-border sm:hidden">
        <div className="flex h-full items-center gap-2 pe-3">
          <div className="min-w-0 flex-1 overflow-hidden">
            <HeaderMarquee />
          </div>
          <LocaleToggle />
          {accessLogout && <AccessLogoutButton />}
        </div>
      </div>
    </header>
  );
}

export function SiteHeader() {
  return isBlogHost() ? <BlogHeader /> : <MainHeader />;
}
