import { useEffect, useRef, useState } from "react";
import { useT } from "@/shared/lib/i18n";
import { drawOgp, OGP_HEIGHT, OGP_WIDTH } from "../lib/ogp";

/** 共有されたときに出る画像。公開するときに同じものを作って置く */
export function OgpPreview({ title, date, tags }: { title: string; date: string; tags: string }) {
  const t = useT();
  const canvas = useRef<HTMLCanvasElement>(null);
  const [error, setError] = useState("");
  useEffect(() => {
    // 書いている間は描き直さない。描き終わる順が入れ替わらないように、別の canvas に描いてから写す
    let stale = false;
    const timer = window.setTimeout(() => {
      const next = document.createElement("canvas");
      drawOgp(next, "/logo-mark.svg", { title: title.trim() || "（題名なし）", date, tags: tags.split(",").map((s) => s.trim()).filter(Boolean) }).then(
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
      <figcaption className="mb-2 text-body-2-regular text-text-secondary">
        {t({ ja: "共有されたときの画像（公開するときに自動で作ります）", en: "Share image (created when you publish)" })}
      </figcaption>
      <canvas ref={canvas} width={OGP_WIDTH} height={OGP_HEIGHT} role="img" aria-label={`${t({ ja: "共有の画像", en: "Share image" })}: ${title}`} className="block h-auto w-full rounded-lg border border-separator-border" />
      {error && (
        <p role="alert" className="mt-2 text-body-2-regular text-text-error-primary">
          {error}
        </p>
      )}
    </figure>
  );
}
