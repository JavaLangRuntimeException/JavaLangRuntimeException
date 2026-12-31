import { useState } from "react";
import { useNavigate } from "react-router";
import { Button } from "@/components/base/buttons/button";
import { Input } from "@/components/base/input/input";
import { useT } from "@/shared/lib/i18n";
import { AdminPanel } from "@/shared/ui/admin";
import { usePostMutations } from "../api/posts";
import { serializeDraft, slugProblem } from "../lib/markdown";
import { postUrl } from "../lib/publish";
import { editPath, ErrorText, messageOf, today } from "./shared";

/** 記事の URL の名前。間違いはその場で出す */
export function SlugInput({ slug, onChange }: { slug: string; onChange: (slug: string) => void }) {
  const t = useT();
  const problem = slug ? slugProblem(slug) : "";
  return (
    <Input
      className="max-w-md"
      label={t({ ja: "URL の名前", en: "URL name" })}
      hint={problem || t({ ja: `${postUrl(slug || "<名前>")}（あとから変えられません）`, en: `${postUrl(slug || "<name>")} (cannot be changed later)` })}
      isInvalid={problem !== ""}
      value={slug}
      onChange={(v) => onChange(v.trim())}
      placeholder="k8s-namespace"
      autoComplete="off"
      spellCheck="false"
    />
  );
}

export function NewPost({ onClose }: { onClose: () => void }) {
  const t = useT();
  const [slug, setSlug] = useState("");
  const navigate = useNavigate();
  const { create } = usePostMutations();
  return (
    <AdminPanel title={t({ ja: "新しい記事", en: "New post" })}>
      <form
        className="space-y-4"
        onSubmit={(e) => {
          e.preventDefault();
          const source = serializeDraft({ title: "", date: today(), updated: "", description: "", tags: "", markdown: "" });
          create.mutate({ slug, source }, { onSuccess: () => void navigate(editPath(slug)) });
        }}
      >
        <SlugInput slug={slug} onChange={setSlug} />
        <div className="flex flex-wrap gap-2">
          <Button type="submit" disabled={slugProblem(slug) !== "" || create.isPending}>
            {create.isPending ? t({ ja: "作成中…", en: "Creating…" }) : t({ ja: "書き始める", en: "Start writing" })}
          </Button>
          <Button variant="secondary" onClick={onClose}>
            {t({ ja: "やめる", en: "Cancel" })}
          </Button>
        </div>
        {create.isError && <ErrorText>{messageOf(create.error)}</ErrorText>}
      </form>
    </AdminPanel>
  );
}
