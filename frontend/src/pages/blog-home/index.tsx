import { ArticleList } from "@/widgets/article-list";
import { BLOG_NAME, withEnvTitle } from "@/shared/config/site";
import { useT } from "@/shared/lib/i18n";
import { PageContainer } from "@/shared/ui/layout";
import { DecodeText } from "@/shared/ui/motion";

/** ブログのトップ。ブログと Qiita の記事を 1 つの一覧で出す */
export default function BlogHomePage() {
  const t = useT();
  return (
    <PageContainer width="wide">
      <title>{withEnvTitle(BLOG_NAME)}</title>
      <header className="mb-8 flex items-center justify-between gap-6">
        <div className="flex flex-col items-start gap-3">
          <h1 className="text-[2rem] font-semibold leading-[1.15] tracking-[-0.02em] text-text-primary sm:text-[3.25rem]">
            <DecodeText text={BLOG_NAME} delay={80} />
          </h1>
          <p className="prose-ja">{t({ ja: "技術と、好きなことを書くブログ", en: "Notes on tech and the things I love" })}</p>
          <a
            href="https://qiita.com/JavaLangRuntimeException"
            target="_blank"
            rel="noopener noreferrer"
            className="inline-flex h-9 items-center gap-1.5 whitespace-nowrap rounded-2lg border border-border-button-default bg-background-primary-default px-3 text-body-medium text-text-primary shadow-xs press hover:border-border-button-hover hover:bg-background-primary-hover outline-none focus-visible:ring-2 focus-visible:ring-border-focus-ring"
          >
            <span>{t({ ja: "Qiitaプロフィールへ", en: "Qiita profile" })}</span>
            <span>→</span>
          </a>
        </div>
        <img src="/times-leaf.svg" alt={t({ ja: "葉っぱに、手書きの文章とコードの記号とハートが書いてあるイラスト", en: "A leaf with handwriting, a code symbol and a heart on it" })} width={240} height={300} className="h-auto w-24 shrink-0 sm:w-40" />
      </header>
      <ArticleList />
    </PageContainer>
  );
}
