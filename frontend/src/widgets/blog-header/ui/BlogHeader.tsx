import { Link } from "react-router";
import { AccessLogoutButton } from "@/features/access-logout";
import { LocaleToggle } from "@/features/locale-switch";
import { isAccessProtectedEnv, siteOrigins } from "@/shared/config/site";

const focus = "rounded-lg outline-none focus-visible:ring-2 focus-visible:ring-border-focus-ring";

/** ブログ（blogs.taramanji.com）のヘッダー。左は記事の一覧へ、右はサイト本体へ */
export function BlogHeader() {
  return (
    <header className="sticky top-0 z-50 w-full border-b border-separator-border bg-background-full/80 backdrop-blur-md">
      <div className="mx-auto flex h-14 max-w-5xl items-center justify-between gap-3 px-4 sm:px-6">
        <Link to="/" className={`flex items-center gap-2 text-headline-semibold whitespace-nowrap text-text-primary press ${focus}`}>
          <img src="/logo-mark.svg" alt="" width={45} height={28} className="hidden h-7 w-auto sm:block" />
          taramanji Times
        </Link>
        <div className="flex items-center gap-2">
          <a href={siteOrigins().site} className={`px-2 py-2 text-body-2-medium text-text-secondary press hover:text-text-primary ${focus}`}>
            taramanji.com
          </a>
          <LocaleToggle />
          {isAccessProtectedEnv() && <AccessLogoutButton className="hidden sm:inline-flex" />}
        </div>
      </div>
    </header>
  );
}
