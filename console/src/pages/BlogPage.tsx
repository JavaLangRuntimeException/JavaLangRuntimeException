import { useCallback, useEffect, useRef, useState } from "react";
import { Link, useNavigate, useParams } from "react-router";
import { saveDraft, uploadImage, useBlogMutations, useDraft, usePosts, type PostRow, type PostState } from "@/api/blog";
import { useBuckets, useHostingOptions, useStorageMutations } from "@/api/console";
import { describeMutationError } from "@/api/errors";
import { MarkdownEditor } from "@/components/blog/MarkdownEditor";
import { OgpPreview } from "@/components/blog/OgpPreview";
import { Preview } from "@/components/blog/Preview";
import { btn, btnDanger, btnPrimary, Field, input, Status } from "@/components/Form";
import { EmptyState, Mono, PageHeader, Panel, Skeleton } from "@/components/Page";
import { QueryError } from "@/components/QueryError";
import { DRAFT_BUCKET, parseDraft, PUBLIC_BUCKET, serializeDraft, slugProblem, toMeta, type Draft } from "@/lib/blog/markdown";
import { readPost, type Imported } from "@/lib/blog/import";
import { postUrl, sha256 } from "@/lib/blog/publish";
import { formatDateTime } from "@/lib/format";

const stateLabel: Record<PostState, { level: "ok" | "warn" | "off"; label: string }> = {
  draft: { level: "off", label: "下書き" },
  published: { level: "ok", label: "公開中" },
  changed: { level: "warn", label: "公開中（未反映の変更あり）" },
};

// 自分の API の失敗は Connect のエラー、ファイルの読み書きの失敗は日本語の Error で来る
const messageOf = (e: unknown) => (e instanceof Error && e.name === "Error" ? e.message : describeMutationError(e));
const today = () => new Date().toLocaleDateString("sv-SE", { timeZone: "Asia/Tokyo" });

export function BlogPage() {
  const { slug } = useParams();
  return (
    <>
      <PageHeader title="Blog" description={<>技術ブログ（<Mono>blogs.taramanji.com</Mono>）の記事を書いて、公開します。</>} />
      <Ready>{slug ? <Editor key={slug} slug={slug} /> : <PostList />}</Ready>
    </>
  );
}

/** バケットがそろっているか。下書きのバケットがなければ、ここから作れる */
function Ready({ children }: { children: React.ReactNode }) {
  const options = useHostingOptions();
  const enabled = options.data?.storeEnabled === true && options.data.storageEnabled;
  const buckets = useBuckets(enabled);
  const { createBucket } = useStorageMutations();
  // 一度使えるようになったら、一覧の読み直しで状態が揺れても書いている画面を閉じない
  const opened = useRef(false);
  if (opened.current) return children;
  if (options.isPending || (enabled && buckets.isPending)) return <Skeleton className="h-40" />;
  if (options.isError) return <QueryError error={options.error} onRetry={() => void options.refetch()} />;
  if (!enabled) {
    return (
      <Panel>
        <EmptyState title="この環境では使えません">記事は本番のバケットに置くので、本番のコンソールで書いてください。</EmptyState>
      </Panel>
    );
  }
  if (!buckets.data) return <QueryError error={buckets.error} onRetry={() => void buckets.refetch()} />;
  const published = buckets.data.buckets.find((b) => b.name === PUBLIC_BUCKET);
  const drafts = buckets.data.buckets.find((b) => b.name === DRAFT_BUCKET);
  if (!published?.public) {
    return (
      <Panel>
        <EmptyState title={`公開バケット ${PUBLIC_BUCKET} がありません`}>
          <Link to="/storage" className="text-accent hover:underline">
            Storage
          </Link>
          で <Mono>{PUBLIC_BUCKET}</Mono> を作り、公開をオンにしてください。
        </EmptyState>
      </Panel>
    );
  }
  if (!drafts) {
    return (
      <Panel>
        <EmptyState title="下書きを置くバケットを作ります">
          <p>
            非公開のバケット <Mono>{DRAFT_BUCKET}</Mono> を作ると、書き始められます。
          </p>
          <button type="button" className={`${btnPrimary} mt-4`} disabled={createBucket.isPending} onClick={() => createBucket.mutate({ name: DRAFT_BUCKET, public: false })}>
            {createBucket.isPending ? "作成中…" : "作る"}
          </button>
          {createBucket.isError && (
            <p role="alert" className="mt-3 text-bad">
              {messageOf(createBucket.error)}
            </p>
          )}
        </EmptyState>
      </Panel>
    );
  }
  if (drafts.public) {
    return (
      <Panel>
        <EmptyState title={`${DRAFT_BUCKET} が公開されています`}>下書きが誰でも読める状態です。Storage で公開をオフにすると、ここが使えるようになります。</EmptyState>
      </Panel>
    );
  }
  if (!drafts.ready || !published.ready) {
    return (
      <Panel>
        <EmptyState title="バケットを準備しています">1 分ほどかかります。このまま待っていると、書けるようになります。</EmptyState>
      </Panel>
    );
  }
  opened.current = true;
  return children;
}

function PostList() {
  const posts = usePosts(true);
  const [creating, setCreating] = useState(false);
  const [imported, setImported] = useState<Imported | null>(null);
  const [error, setError] = useState("");
  const file = useRef<HTMLInputElement>(null);
  const open = async (files: FileList | null) => {
    if (!files?.length) return;
    setError("");
    setImported(null);
    setCreating(false);
    try {
      if (files.length > 1) throw new Error("ファイルは 1 つずつ取り込みます。.md と画像は 1 つの zip にまとめてください");
      setImported(await readPost(files[0], today()));
    } catch (e) {
      setError(messageOf(e));
    }
  };
  return (
    <div
      className="space-y-4"
      onDragOver={(e) => e.dataTransfer.types.includes("Files") && e.preventDefault()}
      onDrop={(e) => {
        if (!e.dataTransfer.files.length) return;
        e.preventDefault();
        void open(e.dataTransfer.files);
      }}
    >
      <input
        ref={file}
        type="file"
        accept=".md,.markdown,.zip"
        aria-label="取り込むファイル"
        className="hidden"
        onChange={(e) => {
          void open(e.target.files).finally(() => {
            if (file.current) file.current.value = "";
          });
        }}
      />
      {creating && <NewPost onClose={() => setCreating(false)} />}
      {imported && <ImportPost post={imported} onClose={() => setImported(null)} />}
      {error && (
        <p role="alert" className="text-bad">
          {error}
        </p>
      )}
      <Panel
        title="記事"
        aside={
          !creating &&
          !imported && (
            <div className="flex flex-wrap gap-2">
              <button type="button" className={btn} onClick={() => file.current?.click()}>
                .md / .zip を取り込む
              </button>
              <button type="button" className={btnPrimary} onClick={() => setCreating(true)}>
                新しい記事
              </button>
            </div>
          )
        }
      >
        {posts.isPending ? (
          <div className="p-4">
            <Skeleton className="h-24" />
          </div>
        ) : posts.isError ? (
          <p role="alert" className="p-4 text-bad">
            {messageOf(posts.error)}
          </p>
        ) : posts.data.length === 0 ? (
          <EmptyState title="まだ記事がありません">「新しい記事」から書き始めるか、.md か .zip をここにドロップします。</EmptyState>
        ) : (
          <PostTable posts={posts.data} />
        )}
      </Panel>
    </div>
  );
}

function PostTable({ posts }: { posts: PostRow[] }) {
  return (
    <div className="overflow-x-auto">
      <table className="w-full min-w-[640px] text-left">
        <thead className="border-b border-line bg-surface-2 text-[13px] text-ink-2">
          <tr>
            <th className="px-4 py-2 font-semibold">題名</th>
            <th className="px-4 py-2 font-semibold">状態</th>
            <th className="px-4 py-2 font-semibold">日付</th>
            <th className="px-4 py-2 font-semibold">保存</th>
          </tr>
        </thead>
        <tbody className="divide-y divide-line [&>tr:hover]:bg-surface-2">
          {posts.map((p) => (
            <tr key={p.slug}>
              <td className="px-4 py-2">
                <Link to={`/blog/${p.slug}`} className="font-semibold text-accent hover:underline">
                  {p.draft.title || "（題名なし）"}
                </Link>
                <span className="block font-mono text-[13px] text-muted">/{p.slug}</span>
              </td>
              <td className="px-4 py-2">
                <Status {...stateLabel[p.state]} />
              </td>
              <td className="px-4 py-2 whitespace-nowrap text-ink-2">{p.draft.date}</td>
              <td className="px-4 py-2 whitespace-nowrap text-ink-2">{formatDateTime(Number(p.modifiedMs))}</td>
            </tr>
          ))}
        </tbody>
      </table>
    </div>
  );
}

function NewPost({ onClose }: { onClose: () => void }) {
  const [slug, setSlug] = useState("");
  const navigate = useNavigate();
  const { create } = useBlogMutations();
  const problem = slug ? slugProblem(slug) : "";
  return (
    <Panel title="新しい記事">
      <form
        className="space-y-4 px-4 py-4"
        onSubmit={(e) => {
          e.preventDefault();
          const source = serializeDraft({ title: "", date: today(), updated: "", description: "", tags: "", markdown: "" });
          create.mutate({ slug, source }, { onSuccess: () => void navigate(`/blog/${slug}`) });
        }}
      >
        <div className="max-w-sm">
          <Field label="URL の名前" hint={`${postUrl(slug || "<名前>")}（あとから変えられません）`} error={problem}>
            <input className={input} value={slug} onChange={(e) => setSlug(e.target.value.trim())} placeholder="k8s-namespace" autoComplete="off" spellCheck={false} />
          </Field>
        </div>
        <div className="flex items-center gap-3">
          <button type="submit" className={btnPrimary} disabled={!slug || problem !== "" || create.isPending}>
            {create.isPending ? "作成中…" : "書き始める"}
          </button>
          <button type="button" className={btn} onClick={onClose}>
            やめる
          </button>
        </div>
        {create.isError && (
          <p role="alert" className="text-bad">
            {messageOf(create.error)}
          </p>
        )}
      </form>
    </Panel>
  );
}

/** 取り込む前に、何が入るかと、足りない画像を見せる */
function ImportPost({ post, onClose }: { post: Imported; onClose: () => void }) {
  const [slug, setSlug] = useState(post.slug);
  const navigate = useNavigate();
  const { importPost } = useBlogMutations();
  const problem = slug ? slugProblem(slug) : "";
  return (
    <Panel title="ファイルから取り込む">
      <form
        className="space-y-4 px-4 py-4"
        onSubmit={(e) => {
          e.preventDefault();
          importPost.mutate({ slug, post }, { onSuccess: () => void navigate(`/blog/${slug}`) });
        }}
      >
        <dl className="grid grid-cols-[auto_1fr] gap-x-6 gap-y-1">
          <dt className="text-ink-2">題名</dt>
          <dd>{post.draft.title || "（なし。取り込んだあとに書けます）"}</dd>
          <dt className="text-ink-2">画像</dt>
          <dd>{post.images.size} 枚{post.images.size > 0 && "（公開バケットに置き、本文の画像のパスをその URL に書き換えます）"}</dd>
        </dl>
        {post.missing.length > 0 && (
          <div className="text-bad">
            <p>本文にある次の画像が見つかりません（png・jpg・gif・webp だけ使えます）。取り込んだあとに、エディタでドロップして入れ直せます。</p>
            <ul className="mt-1 list-disc pl-5 break-all">
              {post.missing.map((m) => (
                <li key={m}>
                  <Mono>{m}</Mono>
                </li>
              ))}
            </ul>
          </div>
        )}
        {post.unused.length > 0 && <p className="text-[13px] break-all text-muted">本文で使っていないので、置かない画像: {post.unused.join("、")}</p>}
        <div className="max-w-sm">
          <Field label="URL の名前" hint={`${postUrl(slug || "<名前>")}（あとから変えられません）`} error={problem}>
            <input className={input} value={slug} onChange={(e) => setSlug(e.target.value.trim())} placeholder="k8s-namespace" autoComplete="off" spellCheck={false} />
          </Field>
        </div>
        <div className="flex items-center gap-3">
          <button type="submit" className={btnPrimary} disabled={!slug || problem !== "" || importPost.isPending}>
            {importPost.isPending ? "取り込んでいます…" : "下書きとして取り込む"}
          </button>
          <button type="button" className={btn} disabled={importPost.isPending} onClick={onClose}>
            やめる
          </button>
        </div>
        {importPost.isError && (
          <p role="alert" className="text-bad">
            {messageOf(importPost.error)}
          </p>
        )}
      </form>
    </Panel>
  );
}

function Editor({ slug }: { slug: string }) {
  const draft = useDraft(slug);
  if (draft.isPending) return <Skeleton className="h-96" />;
  if (draft.isError) {
    return (
      <p role="alert" className="text-bad">
        {messageOf(draft.error)}
      </p>
    );
  }
  if (!draft.data) {
    return (
      <Panel>
        <EmptyState title="この記事はありません">
          <Link to="/blog" className="text-accent hover:underline">
            記事の一覧へ
          </Link>
        </EmptyState>
      </Panel>
    );
  }
  return <EditorForm slug={slug} source={draft.data.source} publishedRevision={draft.data.publishedRevision} />;
}

const AUTOSAVE_MS = 1500;

function EditorForm({ slug, source, publishedRevision }: { slug: string; source: string; publishedRevision: string }) {
  const navigate = useNavigate();
  const [draft, setDraft] = useState<Draft>(() => parseDraft(source));
  const [published, setPublished] = useState(publishedRevision);
  const [savedRevision, setSavedRevision] = useState("");
  const [saving, setSaving] = useState<"saved" | "dirty" | "error">("saved");
  const [error, setError] = useState("");
  const [tab, setTab] = useState<"edit" | "preview">("edit");
  const { publish, unpublish, remove } = useBlogMutations();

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
    problem = e instanceof Error ? e.message : String(e);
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
    if (!window.confirm("公開をやめます。下書きと画像は残ります。")) return;
    try {
      await unpublish.mutateAsync(slug);
      setPublished("");
    } catch (e) {
      setError(messageOf(e));
    }
  };
  const onRemove = async () => {
    if (!window.confirm(`「${draft.title || slug}」を消します。公開中なら公開もやめます。元に戻せません（画像はバケットに残ります）。`)) return;
    removed.current = true;
    try {
      await queue.current;
      await remove.mutateAsync(slug);
      latest.current = saved.current;
      void navigate("/blog");
    } catch (e) {
      removed.current = false;
      setError(messageOf(e));
    }
  };

  return (
    <div className="space-y-4">
      <div className="flex flex-wrap items-center gap-x-4 gap-y-2">
        <Link to="/blog" className="text-accent hover:underline">
          記事の一覧へ
        </Link>
        <Status {...stateLabel[state]} />
        <span role="status" className="text-[13px] text-muted">
          {saving === "saved" ? "保存しました" : saving === "dirty" ? "保存しています…" : "保存できていません"}
        </span>
        <div className="ml-auto flex flex-wrap items-center gap-2">
          {published && (
            <a href={postUrl(slug)} target="_blank" rel="noopener noreferrer" className={btn}>
              記事を開く
            </a>
          )}
          {saving === "error" && (
            <button type="button" className={btn} onClick={() => void save().catch(() => {})}>
              もう一度保存
            </button>
          )}
          <button type="button" className={btnPrimary} disabled={busy || problem !== "" || state === "published"} onClick={() => void onPublish()}>
            {publish.isPending ? "公開しています…" : published ? "公開中の記事を更新" : "公開する"}
          </button>
        </div>
      </div>
      {error && (
        <p role="alert" className="text-bad">
          {error}
        </p>
      )}
      {problem && !error && <p className="text-[13px] text-muted">公開するには: {problem}</p>}

      <Panel>
        <div className="grid gap-4 px-4 py-4 md:grid-cols-4">
          <div className="md:col-span-3">
            <Field label="題名">
              <input className={input} value={draft.title} onChange={(e) => set({ title: e.target.value })} />
            </Field>
          </div>
          <Field label="日付">
            <input type="date" className={input} value={draft.date} onChange={(e) => set({ date: e.target.value })} />
          </Field>
          <div className="md:col-span-2">
            <Field label="説明" hint="一覧と、共有されたときに出ます">
              <input className={input} value={draft.description} onChange={(e) => set({ description: e.target.value })} />
            </Field>
          </div>
          <Field label="タグ" hint="コンマで区切ります">
            <input className={input} value={draft.tags} onChange={(e) => set({ tags: e.target.value })} placeholder="kubernetes, go" />
          </Field>
          <Field label="更新日" hint="書き直したときだけ">
            <input type="date" className={input} value={draft.updated} onChange={(e) => set({ updated: e.target.value })} />
          </Field>
        </div>
        <div className="px-4 pb-4">
          <OgpPreview title={draft.title} date={draft.date} tags={draft.tags} />
        </div>
      </Panel>

      <div className="flex gap-2 lg:hidden">
        {(["edit", "preview"] as const).map((t) => (
          <button key={t} type="button" aria-pressed={tab === t} className={tab === t ? `${btn} border-accent text-accent` : btn} onClick={() => setTab(t)}>
            {t === "edit" ? "書く" : "プレビュー"}
          </button>
        ))}
      </div>
      <div className="grid h-[max(28rem,calc(100dvh-12rem))] overflow-hidden rounded-xl border border-line bg-surface lg:grid-cols-2">
        <div className={`min-h-0 min-w-0 lg:block lg:border-r lg:border-line ${tab === "edit" ? "" : "hidden"}`}>
          <MarkdownEditor value={draft.markdown} onChange={(markdown) => set({ markdown })} onUpload={(file) => uploadImage(slug, file)} onError={setError} />
        </div>
        <div className={`min-h-0 min-w-0 lg:block ${tab === "preview" ? "" : "hidden"}`}>
          <Preview slug={slug} title={draft.title} markdown={draft.markdown} />
        </div>
      </div>
      <p className="text-[13px] text-muted">
        画像は、入れたい場所にドラッグ&ドロップするか貼り付けます。置いた画像は、記事を公開する前でも、URL を知っている人なら見られます。コードは <Mono>```yaml:ファイル名</Mono>、補足は <Mono>:::note info</Mono> と <Mono>:::</Mono> で囲みます。
      </p>

      <div className="flex flex-wrap gap-2 border-t border-line pt-4">
        {published && (
          <button type="button" className={btn} disabled={busy} onClick={() => void onUnpublish()}>
            公開をやめる
          </button>
        )}
        <button type="button" className={btnDanger} disabled={busy} onClick={() => void onRemove()}>
          記事を消す
        </button>
      </div>
    </div>
  );
}
