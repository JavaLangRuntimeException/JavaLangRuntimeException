import { ArticleList } from "@/widgets/article-list";
import { BLOG_NAME, withEnvTitle } from "@/shared/config/site";
import { useT } from "@/shared/lib/i18n";
import { PageContainer, PageHeader } from "@/shared/ui/layout";

/** 技術ブログのトップ。ブログと Qiita の記事を 1 つの一覧で出す */
export default function BlogHomePage() {
  const t = useT();
  return (
    <PageContainer width="wide">
      <title>{withEnvTitle(BLOG_NAME)}</title>
      <PageHeader
        title="Blog"
        actions={
          <a
            href="https://qiita.com/JavaLangRuntimeException"
            target="_blank"
            rel="noopener noreferrer"
            className="inline-flex h-9 items-center gap-1.5 whitespace-nowrap rounded-2lg border border-border-button-default bg-background-primary-default px-3 text-body-medium text-text-primary shadow-xs press hover:border-border-button-hover hover:bg-background-primary-hover outline-none focus-visible:ring-2 focus-visible:ring-border-focus-ring"
          >
            <span>{t({ ja: "Qiitaプロフィールへ", en: "Qiita profile" })}</span>
            <span>→</span>
          </a>
        }
      />
      <ArticleList />
    </PageContainer>
  );
}
