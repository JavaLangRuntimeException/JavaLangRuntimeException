import { useQuery } from "@tanstack/react-query";
import { Link } from "react-router";
import { fetchPosts } from "@/entities/post";
import { withEnvTitle } from "@/shared/config/site";
import { useT } from "@/shared/lib/i18n";
import { PageContainer, Skeleton } from "@/shared/ui/layout";
import { DecodeText } from "@/shared/ui/motion";

export default function BlogHomePage() {
  const t = useT();
  const { data: posts, isError } = useQuery({ queryKey: ["posts"], queryFn: fetchPosts });
  return (
    <PageContainer width="narrow">
      <title>{withEnvTitle("taramanji Times")}</title>
      <header className="mb-8 flex items-center justify-between gap-6">
        <div className="flex flex-col gap-3">
          <h1 className="text-[2rem] font-semibold leading-[1.15] tracking-[-0.02em] text-text-primary sm:text-[3.25rem]">
            <DecodeText text="taramanji Times" delay={80} />
          </h1>
          <p className="prose-ja">{t({ ja: "技術と、好きなことを書くブログ", en: "Notes on tech and the things I love" })}</p>
        </div>
        <img src="/times-leaf.svg" alt={t({ ja: "葉っぱに、手書きの文章とコードの記号とハートが書いてあるイラスト", en: "A leaf with handwriting, a code symbol and a heart on it" })} width={240} height={300} className="h-auto w-24 shrink-0 sm:w-40" />
      </header>
      {!posts ? (
        isError ? <p role="alert" className="prose-ja">{t({ ja: "記事を読み込めませんでした。", en: "Could not load posts." })}</p> : <Skeleton className="h-40" />
      ) : posts.length === 0 ? (
        <p className="prose-ja">{t({ ja: "記事はまだありません。", en: "No posts yet." })}</p>
      ) : (
        <ul className="border-t border-separator-border">
          {posts.map((post) => (
            <li key={post.slug} className="border-b border-separator-border">
              <Link to={`/${post.slug}`} className="group flex flex-col gap-2 rounded-lg py-6 outline-none focus-visible:ring-2 focus-visible:ring-border-focus-ring">
                <p className="meta">
                  <time dateTime={post.date}>{post.date}</time>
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
