import { Link } from "react-router";
import { posts } from "@/entities/post";
import { withEnvTitle } from "@/shared/config/site";
import { useT } from "@/shared/lib/i18n";
import { PageContainer, PageHeader } from "@/shared/ui/layout";

export default function BlogHomePage() {
  const t = useT();
  return (
    <PageContainer width="narrow">
      <title>{withEnvTitle("taramanji blog")}</title>
      <PageHeader title="Blog" />
      {posts.length === 0 ? (
        <p className="prose-ja">{t({ ja: "記事はまだありません。", en: "No posts yet." })}</p>
      ) : (
        <ul className="border-t border-separator-border">
          {posts.map((post) => (
            <li key={post.slug} className="border-b border-separator-border">
              <Link to={`/${post.slug}`} className="group flex flex-col gap-2 rounded-lg py-6 outline-none focus-visible:ring-2 focus-visible:ring-border-focus-ring">
                <p className="meta">
                  <time dateTime={post.date}>{post.date}</time>
                  {post.draft && <span className="ms-3 text-accent-300">{t({ ja: "下書き", en: "Draft" })}</span>}
                </p>
                <h2 className="text-[1.25rem] font-semibold leading-normal text-text-primary group-hover:text-accent-300">{post.title}</h2>
                <p className="prose-ja">{post.description}</p>
                {post.tags.length > 0 && <p className="meta">{post.tags.join(" · ")}</p>}
              </Link>
            </li>
          ))}
        </ul>
      )}
    </PageContainer>
  );
}
