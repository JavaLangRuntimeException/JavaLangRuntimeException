import { useRef, useState } from "react";
import { Link } from "react-router";
import { Button } from "@/components/base/buttons/button";
import { intlLocale, useLocale, useT } from "@/shared/lib/i18n";
import { AdminPanel } from "@/shared/ui/admin";
import { Skeleton } from "@/shared/ui/layout";
import { MissingBucketError, NotConfiguredError } from "../api/objects";
import { usePosts, type PostRow } from "../api/posts";
import { readPost, type Imported } from "../lib/import";
import { ImportPost } from "./ImportPost";
import { NewPost } from "./NewPost";
import { editPath, ErrorText, linkClass, messageOf, StateLabel, today } from "./shared";

/** 記事の一覧。ここから新しく書くか、.md / .zip を取り込む（ドロップでもよい） */
export function PostList() {
  const t = useT();
  const posts = usePosts();
  const [creating, setCreating] = useState(false);
  const [imported, setImported] = useState<Imported | null>(null);
  const [error, setError] = useState("");
  const file = useRef<HTMLInputElement>(null);

  if (posts.error instanceof NotConfiguredError) {
    return (
      <AdminPanel title={t({ ja: "この環境では使えません", en: "Not available in this environment" })}>
        <p className="prose-ja">
          {t({ ja: "記事は本番のバケットに置くので、https://blogs.taramanji.com/admin で書いてください。", en: "Posts live in the production bucket, so write them at https://blogs.taramanji.com/admin." })}
        </p>
      </AdminPanel>
    );
  }
  if (posts.error instanceof MissingBucketError) {
    return (
      <AdminPanel title={t({ ja: "下書きを置くバケットがありません", en: "The bucket for drafts does not exist" })}>
        <p className="prose-ja mb-4">
          {t({
            ja: "taramanji cloud の Storage で、バケット blog-drafts を非公開のまま作ってください。1 分ほどで使えるようになります。",
            en: "Create a private bucket named blog-drafts in Storage on taramanji cloud. It is ready in about a minute.",
          })}
        </p>
        <Button variant="secondary" onClick={() => void posts.refetch()}>
          {t({ ja: "もう一度読み込む", en: "Reload" })}
        </Button>
      </AdminPanel>
    );
  }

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
      className="min-h-[60dvh] space-y-6"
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
        aria-label={t({ ja: "取り込むファイル", en: "File to import" })}
        className="hidden"
        onChange={(e) => {
          void open(e.target.files).finally(() => {
            if (file.current) file.current.value = "";
          });
        }}
      />
      {creating && <NewPost onClose={() => setCreating(false)} />}
      {imported && <ImportPost post={imported} onClose={() => setImported(null)} />}
      {error && <ErrorText>{error}</ErrorText>}
      <AdminPanel
        title={t({ ja: "記事", en: "Posts" })}
        actions={
          !creating &&
          !imported && (
            <>
              <Button variant="secondary" onClick={() => file.current?.click()}>
                {t({ ja: ".md / .zip を取り込む", en: "Import .md / .zip" })}
              </Button>
              <Button onClick={() => setCreating(true)}>{t({ ja: "新しい記事", en: "New post" })}</Button>
            </>
          )
        }
      >
        {posts.isPending ? (
          <Skeleton className="h-24" />
        ) : posts.isError ? (
          <ErrorText>{messageOf(posts.error)}</ErrorText>
        ) : posts.data.length === 0 ? (
          <p className="prose-ja">
            {t({ ja: "まだ記事がありません。「新しい記事」から書き始めるか、.md か .zip をここにドロップします。", en: "No posts yet. Start with “New post”, or drop a .md or .zip file here." })}
          </p>
        ) : (
          <PostTable posts={posts.data} />
        )}
      </AdminPanel>
    </div>
  );
}

function PostTable({ posts }: { posts: PostRow[] }) {
  const t = useT();
  const locale = intlLocale(useLocale());
  const cell = "px-3 py-3 align-top first:ps-0 last:pe-0";
  return (
    <div className="overflow-x-auto">
      <table className="w-full min-w-[640px] text-start text-body-regular">
        <thead className="border-b border-separator-border text-body-2-medium text-text-secondary">
          <tr>
            {[t({ ja: "題名", en: "Title" }), t({ ja: "状態", en: "Status" }), t({ ja: "日付", en: "Date" }), t({ ja: "保存", en: "Saved" })].map((h) => (
              <th key={h} className={`${cell} text-start font-medium`}>
                {h}
              </th>
            ))}
          </tr>
        </thead>
        <tbody className="divide-y divide-separator-border">
          {posts.map((p) => (
            <tr key={p.slug}>
              <td className={cell}>
                <Link to={editPath(p.slug)} className={`text-body-medium ${linkClass}`}>
                  {p.draft.title || t({ ja: "（題名なし）", en: "(Untitled)" })}
                </Link>
                <span className="meta block">/{p.slug}</span>
              </td>
              <td className={cell}>
                <StateLabel state={p.state} />
              </td>
              <td className={`${cell} meta whitespace-nowrap`}>{p.draft.date}</td>
              <td className={`${cell} meta whitespace-nowrap`}>{new Date(p.modifiedMs).toLocaleString(locale, { dateStyle: "medium", timeStyle: "short", timeZone: "Asia/Tokyo" })}</td>
            </tr>
          ))}
        </tbody>
      </table>
    </div>
  );
}
