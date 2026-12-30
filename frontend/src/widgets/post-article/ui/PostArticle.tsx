import type { ReactNode } from "react";
import { Link } from "react-router";
import type { PostBody, PostMeta } from "@/entities/post";
import { useT } from "@/shared/lib/i18n";
import { cx } from "@/utils/cx";
import "./post.css";

/** 記事 1 本。広い画面では右に目次が付いてくる */
export function PostArticle({ post, body, fallback }: { post: PostMeta; body: PostBody | null; fallback: ReactNode }) {
  const t = useT();
  return (
    <main className="mx-auto grid w-full max-w-5xl gap-x-12 px-4 pb-20 pt-10 sm:px-6 lg:grid-cols-[minmax(0,1fr)_14rem]">
      <article lang="ja" className="min-w-0">
        <header className="mb-10 flex flex-col gap-3 border-b border-separator-border pb-8">
          <p className="meta">
            <time dateTime={post.date}>{post.date}</time>
            {post.updated && (
              <span className="ms-3">
                {t({ ja: "更新", en: "Updated" })} <time dateTime={post.updated}>{post.updated}</time>
              </span>
            )}
            {post.draft && <span className="ms-3 text-accent-300">{t({ ja: "下書き", en: "Draft" })}</span>}
          </p>
          <h1 className="text-[1.625rem] font-semibold leading-[1.45] text-text-primary sm:text-[2rem]">{post.title}</h1>
          {post.tags.length > 0 && <p className="meta">{post.tags.join(" · ")}</p>}
        </header>
        {/* 中身は自分で書いた Markdown をビルドのときに変換したもの（生の HTML は通さない） */}
        {body ? <div className="post" dangerouslySetInnerHTML={{ __html: body.html }} /> : fallback}
        <p className="mt-14 border-t border-separator-border pt-6">
          <Link to="/" className="rounded text-body-medium text-accent-300 underline-offset-4 outline-none hover:underline focus-visible:ring-2 focus-visible:ring-border-focus-ring">
            {t({ ja: "記事の一覧へ", en: "All posts" })}
          </Link>
        </p>
      </article>
      {body && body.toc.length > 1 && (
        <nav aria-label={t({ ja: "目次", en: "Contents" })} lang="ja" className="sticky top-24 hidden max-h-[calc(100dvh-8rem)] self-start overflow-y-auto border-s border-separator-border ps-4 lg:block">
          <ol className="flex flex-col gap-2">
            {body.toc.map((item) => (
              <li key={item.id} className={cx(item.level === 3 && "ps-3")}>
                <a href={`#${item.id}`} className="block rounded text-[13px] leading-[1.6] text-text-tertiary outline-none hover:text-text-primary focus-visible:ring-2 focus-visible:ring-border-focus-ring">
                  {item.label}
                </a>
              </li>
            ))}
          </ol>
        </nav>
      )}
    </main>
  );
}
