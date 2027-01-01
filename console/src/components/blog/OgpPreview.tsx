import { useEffect, useRef, useState } from "react";
import { drawOgp, OGP_HEIGHT, OGP_WIDTH } from "@/lib/blog/ogp";
import logo from "./logo-mark.svg";
import "./ogp-fonts.css";

/** 共有されたときに出る画像。公開するときに同じものを作って置く */
export function OgpPreview({ title, date, tags }: { title: string; date: string; tags: string }) {
  const canvas = useRef<HTMLCanvasElement>(null);
  const [error, setError] = useState("");
  useEffect(() => {
    // 書いている間は描き直さない。描き終わる順が入れ替わらないように、別の canvas に描いてから写す
    let stale = false;
    const timer = window.setTimeout(() => {
      const next = document.createElement("canvas");
      drawOgp(next, logo, { title: title.trim() || "（題名なし）", date, tags: tags.split(",").map((t) => t.trim()).filter(Boolean) }).then(
        () => {
          if (stale || !canvas.current) return;
          canvas.current.getContext("2d")!.drawImage(next, 0, 0);
          setError("");
        },
        (e: unknown) => !stale && setError(e instanceof Error ? e.message : String(e)),
      );
    }, 300);
    return () => {
      stale = true;
      window.clearTimeout(timer);
    };
  }, [title, date, tags]);
  return (
    <figure className="max-w-md">
      <figcaption className="mb-1 text-[13px] text-ink-2">共有されたときの画像（公開するときに自動で作ります）</figcaption>
      <canvas ref={canvas} width={OGP_WIDTH} height={OGP_HEIGHT} role="img" aria-label={`共有の画像: ${title}`} className="block h-auto w-full rounded border border-line bg-[#0e0e10]" />
      {error && (
        <p role="alert" className="mt-1 text-bad">
          {error}
        </p>
      )}
    </figure>
  );
}
