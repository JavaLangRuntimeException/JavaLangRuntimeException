import { useDeferredValue, useMemo, useRef } from "react";
import { renderPost } from "@/lib/blog/markdown";
import "./post.css";
import "./preview.css";

/** 公開したときと同じ変換・同じ見た目で出す。書き間違いがある間は、最後に変換できたものを出したままにする */
export function Preview({ slug, title, markdown }: { slug: string; title: string; markdown: string }) {
  const source = useDeferredValue(markdown);
  const last = useRef("");
  const { html, error } = useMemo(() => {
    try {
      return { html: renderPost(slug, source).html, error: "" };
    } catch (e) {
      return { html: null, error: e instanceof Error ? e.message : String(e) };
    }
  }, [slug, source]);
  if (html !== null) last.current = html;
  return (
    <div className="post-preview h-full overflow-y-auto px-6 py-6" lang="ja">
      {error && (
        <p role="alert" className="mb-4 rounded border border-line-strong bg-surface px-3 py-2 text-bad">
          {error}
        </p>
      )}
      <h1 className="mb-6 border-b border-[#2a2a2e] pb-5 text-[1.625rem] leading-[1.45] font-semibold text-[#f3f2ee]">{title || "（題名なし）"}</h1>
      {/* 自分で書いた Markdown を変換したもの（生の HTML は通さない） */}
      <div className="post" dangerouslySetInnerHTML={{ __html: last.current }} />
    </div>
  );
}
