import { useEffect, useEffectEvent, useState } from "react";
import { useQueryClient } from "@tanstack/react-query";
import type { PostBody } from "@/entities/post";

type Place = { line: number; top: number; left: number; width: number };

/** 落とす位置にいちばん近い、段落などの切れ目（.post の直下の要素の上か下） */
function placeAt(y: number): Place | null {
  const root = document.querySelector<HTMLElement>(".post");
  if (!root) return null;
  const { left, width, top } = root.getBoundingClientRect();
  let best: Place = { line: Number.MAX_SAFE_INTEGER, top, left, width };
  let distance = Infinity;
  for (const el of root.querySelectorAll<HTMLElement>(":scope > [data-start]")) {
    const r = el.getBoundingClientRect();
    for (const [edge, line] of [[r.top - 8, el.dataset.start], [r.bottom + 8, el.dataset.end]] as const) {
      const d = Math.abs(edge - y);
      if (d < distance) {
        distance = d;
        best = { line: Number(line), top: edge, left, width };
      }
    }
  }
  return best;
}

async function call<T>(path: string, init: RequestInit): Promise<T> {
  const res = await fetch(`/__blog${path}`, init);
  const body = (await res.json()) as T & { message?: string };
  if (!res.ok) throw new Error(body.message ?? `HTTP ${res.status}`);
  return body;
}

/** 記事に画像をドロップすると、バケットに置いて、落とした位置に入れる（開発サーバーだけ。受け口は plugins/blog-editor.ts） */
export function PostImageDrop({ slug, revision }: { slug: string; revision: string }) {
  const queryClient = useQueryClient();
  const [place, setPlace] = useState<Place | null>(null);
  const [status, setStatus] = useState<{ text: string; error: boolean } | null>(null);
  const [busy, setBusy] = useState(false);

  const drop = useEffectEvent(async (files: File[], at: Place) => {
    if (busy) return;
    setBusy(true);
    try {
      const images: { name: string; alt: string }[] = [];
      for (const [i, file] of files.entries()) {
        setStatus({ text: `アップロードしています（${i + 1} / ${files.length}）`, error: false });
        const { name } = await call<{ name: string }>(`/image?${new URLSearchParams({ slug, name: file.name })}`, { method: "PUT", body: file });
        images.push({ name, alt: file.name.replace(/\.[^.]+$/, "") });
      }
      await call(`/insert?${new URLSearchParams({ slug })}`, { method: "POST", body: JSON.stringify({ line: at.line, revision, images }) });
      setStatus(null);
    } catch (e) {
      setStatus({ text: e instanceof Error ? e.message : String(e), error: true });
    } finally {
      setBusy(false);
    }
  });

  useEffect(() => {
    const hasFiles = (e: DragEvent) => e.dataTransfer?.types.includes("Files") ?? false;
    const over = (e: DragEvent) => {
      if (!hasFiles(e)) return;
      e.preventDefault();
      setPlace(placeAt(e.clientY));
    };
    const leave = (e: DragEvent) => {
      if (!e.relatedTarget) setPlace(null);
    };
    const onDrop = (e: DragEvent) => {
      if (!hasFiles(e)) return;
      e.preventDefault();
      setPlace(null);
      const at = placeAt(e.clientY);
      const files = [...(e.dataTransfer?.files ?? [])];
      if (at && files.length) void drop(files, at);
    };
    document.addEventListener("dragover", over);
    document.addEventListener("dragleave", leave);
    document.addEventListener("drop", onDrop);
    return () => {
      document.removeEventListener("dragover", over);
      document.removeEventListener("dragleave", leave);
      document.removeEventListener("drop", onDrop);
    };
  }, []);

  // Markdown が変わったら、画面を読み直さずに本文だけを入れ替える
  useEffect(() => {
    const hot = import.meta.hot;
    if (!hot) return;
    const update = (data: { slug: string; body: PostBody }) => queryClient.setQueryData(["post", data.slug], data.body);
    hot.on("blog:body", update);
    return () => hot.off("blog:body", update);
  }, [queryClient]);

  return (
    <>
      {place && <div aria-hidden="true" className="pointer-events-none fixed z-40 h-0.5 bg-accent-400" style={{ top: place.top, left: place.left, width: place.width }} />}
      {status && (
        <p role={status.error ? "alert" : "status"} className="fixed bottom-4 start-4 z-50 max-w-[calc(100vw-2rem)] rounded-lg border border-separator-border-strong bg-background-tertiary-default px-4 py-3 text-body-2-regular text-text-primary">
          {status.text}
          {status.error && (
            <button type="button" onClick={() => setStatus(null)} className="ms-3 rounded text-accent-300 underline-offset-4 outline-none hover:underline focus-visible:ring-2 focus-visible:ring-border-focus-ring">
              閉じる
            </button>
          )}
        </p>
      )}
    </>
  );
}
