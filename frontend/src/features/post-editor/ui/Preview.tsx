import { useDeferredValue, useMemo, useRef } from "react";
import { PostContent } from "@/entities/post";
import { renderPost } from "../lib/markdown";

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
    <div className="h-full overflow-y-auto bg-background-full px-6 py-6" lang="ja">
      {error && (
        <p role="alert" className="mb-4 rounded-lg border border-border-error-default px-3 py-2 text-body-2-regular text-text-error-primary">
          {error}
        </p>
      )}
      <h1 className="mb-6 border-b border-separator-border pb-5 text-[1.625rem] leading-[1.45] font-semibold text-text-primary">{title || "（題名なし）"}</h1>
      <PostContent html={last.current} />
    </div>
  );
}
