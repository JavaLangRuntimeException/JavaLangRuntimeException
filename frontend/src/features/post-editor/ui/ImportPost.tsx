import { useState } from "react";
import { useNavigate } from "react-router";
import { Button } from "@/components/base/buttons/button";
import { useT } from "@/shared/lib/i18n";
import { AdminPanel } from "@/shared/ui/admin";
import { usePostMutations } from "../api/posts";
import type { Imported } from "../lib/import";
import { slugProblem } from "../lib/markdown";
import { SlugInput } from "./NewPost";
import { editPath, ErrorText, messageOf } from "./shared";

/** 取り込む前に、何が入るかと、足りない画像を見せる */
export function ImportPost({ post, onClose }: { post: Imported; onClose: () => void }) {
  const t = useT();
  const [slug, setSlug] = useState(post.slug);
  const navigate = useNavigate();
  const { importPost } = usePostMutations();
  return (
    <AdminPanel title={t({ ja: "ファイルから取り込む", en: "Import from a file" })}>
      <form
        className="space-y-4"
        onSubmit={(e) => {
          e.preventDefault();
          importPost.mutate({ slug, post }, { onSuccess: () => void navigate(editPath(slug)) });
        }}
      >
        <dl className="grid grid-cols-[auto_1fr] gap-x-6 gap-y-1 text-body-regular">
          <dt className="text-text-secondary">{t({ ja: "題名", en: "Title" })}</dt>
          <dd className="text-text-primary">{post.draft.title || t({ ja: "（なし。取り込んだあとに書けます）", en: "(None. You can add it after importing.)" })}</dd>
          <dt className="text-text-secondary">{t({ ja: "画像", en: "Images" })}</dt>
          <dd className="text-text-primary">
            {t({ ja: `${post.images.size} 枚`, en: String(post.images.size) })}
            {post.images.size > 0 && t({ ja: "（公開バケットに置き、本文の画像のパスをその URL に書き換えます）", en: " (uploaded to the public bucket, and the paths in the text are replaced with their URLs)" })}
          </dd>
        </dl>
        {post.missing.length > 0 && (
          <div className="text-body-2-regular text-text-error-primary">
            <p>
              {t({
                ja: "本文にある次の画像が見つかりません（png・jpg・gif・webp だけ使えます）。取り込んだあとに、エディタでドロップして入れ直せます。",
                en: "These images in the text were not found (only png, jpg, gif and webp work). You can drop them into the editor after importing.",
              })}
            </p>
            <ul className="mt-1 list-disc ps-5 font-mono break-all">
              {post.missing.map((m) => (
                <li key={m}>{m}</li>
              ))}
            </ul>
          </div>
        )}
        {post.unused.length > 0 && (
          <p className="text-body-2-regular break-all text-text-secondary">
            {t({ ja: "本文で使っていないので、置かない画像: ", en: "Images not used in the text, so not uploaded: " })}
            {post.unused.join(t({ ja: "、", en: ", " }))}
          </p>
        )}
        <SlugInput slug={slug} onChange={setSlug} />
        <div className="flex flex-wrap gap-2">
          <Button type="submit" disabled={slugProblem(slug) !== "" || importPost.isPending}>
            {importPost.isPending ? t({ ja: "取り込んでいます…", en: "Importing…" }) : t({ ja: "下書きとして取り込む", en: "Import as a draft" })}
          </Button>
          <Button variant="secondary" disabled={importPost.isPending} onClick={onClose}>
            {t({ ja: "やめる", en: "Cancel" })}
          </Button>
        </div>
        {importPost.isError && <ErrorText>{messageOf(importPost.error)}</ErrorText>}
      </form>
    </AdminPanel>
  );
}
