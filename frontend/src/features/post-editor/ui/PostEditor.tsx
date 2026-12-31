import { useCallback, useEffect, useRef, useState } from "react";
import { Link, useNavigate } from "react-router";
import { Button, ButtonLink } from "@/components/base/buttons/button";
import { Input } from "@/components/base/input/input";
import { useT } from "@/shared/lib/i18n";
import { AdminPanel } from "@/shared/ui/admin";
import { Skeleton } from "@/shared/ui/layout";
import { cx } from "@/utils/cx";
import { saveDraft, uploadImage, useDraft, usePostMutations, type PostState } from "../api/posts";
import { parseDraft, serializeDraft, toMeta, type Draft } from "../lib/markdown";
import { postUrl, sha256 } from "../lib/publish";
import { MarkdownEditor } from "./MarkdownEditor";
import { OgpPreview } from "./OgpPreview";
import { Preview } from "./Preview";
import { ErrorText, LIST_PATH, linkClass, messageOf, StateLabel } from "./shared";

/** 記事を書いて公開する画面 */
export function PostEditor({ slug }: { slug: string }) {
  const t = useT();
  const draft = useDraft(slug);
  if (draft.isPending) return <Skeleton className="h-96" />;
  if (draft.isError) return <ErrorText>{messageOf(draft.error)}</ErrorText>;
  if (!draft.data) {
    return (
      <AdminPanel title={t({ ja: "この記事はありません", en: "This post does not exist" })}>
        <Link to={LIST_PATH} className={`text-body-medium ${linkClass}`}>
          {t({ ja: "記事の一覧へ", en: "All posts" })}
        </Link>
      </AdminPanel>
    );
  }
  return <EditorForm slug={slug} source={draft.data.source} publishedRevision={draft.data.publishedRevision} />;
}

const AUTOSAVE_MS = 1500;

function EditorForm({ slug, source, publishedRevision }: { slug: string; source: string; publishedRevision: string }) {
  const t = useT();
  const navigate = useNavigate();
  const [draft, setDraft] = useState<Draft>(() => parseDraft(source));
  const [published, setPublished] = useState(publishedRevision);
  const [savedRevision, setSavedRevision] = useState("");
  const [saving, setSaving] = useState<"saved" | "dirty" | "error">("saved");
  const [error, setError] = useState("");
  const [tab, setTab] = useState<"edit" | "preview">("edit");
  const { publish, unpublish, remove } = usePostMutations();

  // 保存は 1 つずつ順に行う。前の保存が終わる前に次を始めると、古い内容で上書きすることがあるため
  const latest = useRef(source);
  const saved = useRef(source);
  const queue = useRef<Promise<void>>(Promise.resolve());
  const removed = useRef(false);

  const save = useCallback((): Promise<void> => {
    const run = queue.current.then(async () => {
      if (removed.current || latest.current === saved.current) return;
      const next = latest.current;
      await saveDraft(slug, next, saved.current);
      saved.current = next;
      setSavedRevision(await sha256(next));
      setSaving(latest.current === next ? "saved" : "dirty");
      setError("");
    });
    queue.current = run.catch((e: unknown) => {
      setSaving("error");
      setError(messageOf(e));
    });
    return run;
  }, [slug]);

  useEffect(() => {
    void sha256(source).then(setSavedRevision);
  }, [source]);

  // 書くのをやめて 1.5 秒で保存する
  useEffect(() => {
    const next = serializeDraft(draft);
    // 開いただけ（書き方の揺れをそろえただけ）では保存しない
    if (JSON.stringify(parseDraft(latest.current)) === JSON.stringify(draft)) return;
    latest.current = next;
    setSaving("dirty");
    const timer = window.setTimeout(() => void save().catch(() => {}), AUTOSAVE_MS);
    return () => window.clearTimeout(timer);
  }, [draft, save]);

  // ほかの画面へ移るときは残りを保存し、タブを閉じるときは止める
  useEffect(() => {
    const guard = (e: BeforeUnloadEvent) => latest.current !== saved.current && e.preventDefault();
    window.addEventListener("beforeunload", guard);
    return () => {
      window.removeEventListener("beforeunload", guard);
      void save().catch(() => {});
    };
  }, [save]);

  const set = (patch: Partial<Draft>) => setDraft((d) => ({ ...d, ...patch }));
  let problem = "";
  try {
    toMeta(slug, draft);
  } catch (e) {
    problem = messageOf(e);
  }
  if (draft.markdown.includes("![アップロード中 ")) problem = "画像をアップロードしています";
  const state: PostState = !published ? "draft" : saving === "saved" && published === savedRevision ? "published" : "changed";
  const busy = publish.isPending || unpublish.isPending || remove.isPending;

  const onPublish = async () => {
    setError("");
    try {
      await save();
      setPublished(await publish.mutateAsync({ slug, source: saved.current }));
    } catch (e) {
      setError(messageOf(e));
    }
  };
  const onUnpublish = async () => {
    if (!window.confirm(t({ ja: "公開をやめます。下書きと画像は残ります。", en: "Unpublish this post? The draft and images stay." }))) return;
    try {
      await unpublish.mutateAsync(slug);
      setPublished("");
    } catch (e) {
      setError(messageOf(e));
    }
  };
  const onRemove = async () => {
    const name = draft.title || slug;
    const question = t({
      ja: `「${name}」を消します。公開中なら公開もやめます。元に戻せません（画像はバケットに残ります）。`,
      en: `Delete “${name}”? It is also unpublished. This cannot be undone (images stay in the bucket).`,
    });
    if (!window.confirm(question)) return;
    removed.current = true;
    try {
      await queue.current;
      await remove.mutateAsync(slug);
      latest.current = saved.current;
      void navigate(LIST_PATH);
    } catch (e) {
      removed.current = false;
      setError(messageOf(e));
    }
  };

  return (
    <div className="space-y-5">
      <div className="flex flex-wrap items-center gap-x-4 gap-y-2">
        <Link to={LIST_PATH} className={`text-body-medium ${linkClass}`}>
          {t({ ja: "記事の一覧へ", en: "All posts" })}
        </Link>
        <StateLabel state={state} />
        <span role="status" className="text-body-2-regular text-text-secondary">
          {saving === "saved" ? t({ ja: "保存しました", en: "Saved" }) : saving === "dirty" ? t({ ja: "保存しています…", en: "Saving…" }) : t({ ja: "保存できていません", en: "Not saved" })}
        </span>
        <div className="ms-auto flex flex-wrap items-center gap-2">
          {published && (
            <ButtonLink variant="secondary" href={postUrl(slug)} target="_blank" rel="noopener noreferrer">
              {t({ ja: "記事を開く", en: "Open post" })}
            </ButtonLink>
          )}
          {saving === "error" && (
            <Button variant="secondary" onClick={() => void save().catch(() => {})}>
              {t({ ja: "もう一度保存", en: "Save again" })}
            </Button>
          )}
          <Button disabled={busy || problem !== "" || state === "published"} onClick={() => void onPublish()}>
            {publish.isPending
              ? t({ ja: "公開しています…", en: "Publishing…" })
              : published
                ? t({ ja: "公開中の記事を更新", en: "Update published post" })
                : t({ ja: "公開する", en: "Publish" })}
          </Button>
        </div>
      </div>
      {error && <ErrorText>{error}</ErrorText>}
      {problem && !error && (
        <p className="text-body-2-regular text-text-secondary">
          {t({ ja: "公開するには: ", en: "To publish: " })}
          {problem}
        </p>
      )}

      <AdminPanel>
        <div className="grid gap-4 md:grid-cols-4">
          <Input className="md:col-span-3" label={t({ ja: "題名", en: "Title" })} value={draft.title} onChange={(title) => set({ title })} />
          <Input type="date" label={t({ ja: "日付", en: "Date" })} value={draft.date} onChange={(date) => set({ date })} />
          <Input
            className="md:col-span-2"
            label={t({ ja: "説明", en: "Description" })}
            hint={t({ ja: "一覧と、共有されたときに出ます", en: "Shown in the list and when shared" })}
            value={draft.description}
            onChange={(description) => set({ description })}
          />
          <Input label={t({ ja: "タグ", en: "Tags" })} hint={t({ ja: "コンマで区切ります", en: "Separated by commas" })} value={draft.tags} onChange={(tags) => set({ tags })} placeholder="kubernetes, go" />
          <Input type="date" label={t({ ja: "更新日", en: "Updated" })} hint={t({ ja: "書き直したときだけ", en: "Only after a rewrite" })} value={draft.updated} onChange={(updated) => set({ updated })} />
        </div>
        <div className="mt-5">
          <OgpPreview title={draft.title} date={draft.date} tags={draft.tags} />
        </div>
      </AdminPanel>

      <div className="flex gap-2 lg:hidden">
        {(["edit", "preview"] as const).map((k) => (
          <Button key={k} variant={tab === k ? "primary" : "secondary"} aria-pressed={tab === k} onClick={() => setTab(k)}>
            {k === "edit" ? t({ ja: "書く", en: "Write" }) : t({ ja: "プレビュー", en: "Preview" })}
          </Button>
        ))}
      </div>
      <div className="grid h-[max(28rem,calc(100dvh-12rem))] overflow-hidden rounded-xl border border-separator-border lg:grid-cols-2">
        <div className={cx("min-h-0 min-w-0 lg:block lg:border-e lg:border-separator-border", tab !== "edit" && "hidden")}>
          <MarkdownEditor value={draft.markdown} onChange={(markdown) => set({ markdown })} onUpload={(file) => uploadImage(slug, file)} onError={setError} />
        </div>
        <div className={cx("min-h-0 min-w-0 lg:block", tab !== "preview" && "hidden")}>
          <Preview slug={slug} title={draft.title} markdown={draft.markdown} />
        </div>
      </div>
      <p className="text-body-2-regular text-text-secondary">
        {t({
          ja: "画像は、入れたい場所にドラッグ&ドロップするか貼り付けます。置いた画像は、記事を公開する前でも、URL を知っている人なら見られます。コードは ```yaml:ファイル名、補足は :::note info と ::: で囲みます。",
          en: "Drag and drop or paste images where you want them. Anyone with the URL can see an uploaded image, even before you publish. Code starts with ```yaml:filename; notes go between :::note info and :::.",
        })}
      </p>

      <div className="flex flex-wrap gap-2 border-t border-separator-border pt-5">
        {published && (
          <Button variant="secondary" disabled={busy} onClick={() => void onUnpublish()}>
            {t({ ja: "公開をやめる", en: "Unpublish" })}
          </Button>
        )}
        <Button variant="secondary" className="text-text-error-primary" disabled={busy} onClick={() => void onRemove()}>
          {t({ ja: "記事を消す", en: "Delete post" })}
        </Button>
      </div>
    </div>
  );
}
