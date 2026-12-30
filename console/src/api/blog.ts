import { useMutation, useQuery, useQueryClient } from "@tanstack/react-query";
import { DRAFT_BUCKET, imageUrl, parseDraft, PUBLIC_BUCKET, renderPost, serializeDraft, toMeta, type Draft } from "@/lib/blog/markdown";
import { mapImages, type Imported } from "@/lib/blog/import";
import logo from "@/components/blog/logo-mark.svg";
import { ogpFile } from "@/lib/blog/ogp";
import { imageName, indexFiles, postFiles, sha256, type IndexEntry, type PublishedFile } from "@/lib/blog/publish";
import { consoleApi, objectUrl, uploadObject } from "./console";

// ブログの記事。下書きは非公開のバケット（blog-drafts/<スラッグ>.md）が正で、公開すると、
// 読む人に返すファイル（HTML・JSON・一覧・サイトマップ・RSS）を公開バケット（blog/posts/）に書き出す

/** ないときだけ null。ほかの失敗は throw する（読めなかっただけの一覧を「空」とみなして上書きしないように） */
async function readObject(bucket: string, key: string): Promise<string | null> {
  const res = await fetch(objectUrl(bucket, key), { cache: "no-store" }).catch(() => {
    throw new Error("読み込めませんでした。ログインの期限が切れているかもしれません。ページを読み直してください");
  });
  if (res.status === 404) return null;
  if (!res.ok) throw new Error(`読み込めませんでした（HTTP ${res.status}）`);
  return res.text();
}

async function write(bucket: string, { key, type, body }: PublishedFile): Promise<void> {
  await uploadObject(bucket, key, new File([body], key.split("/").pop()!, { type }));
}

async function readIndex(): Promise<IndexEntry[]> {
  const text = await readObject(PUBLIC_BUCKET, "posts/index.json");
  return text === null ? [] : (JSON.parse(text) as IndexEntry[]);
}

const writeIndex = async (posts: IndexEntry[]) => void (await Promise.all(indexFiles(posts).map((f) => write(PUBLIC_BUCKET, f))));

export type PostState = "draft" | "published" | "changed";
export type PostRow = { slug: string; draft: Draft; state: PostState; modifiedMs: bigint };

const listKey = ["console", "blog", "list"] as const;
const draftKey = (slug: string) => ["console", "blog", "draft", slug] as const;

const stateOf = (entry: IndexEntry | undefined, revision: string): PostState => (!entry ? "draft" : entry.revision === revision ? "published" : "changed");

/** 下書きの一覧と、公開しているか */
export function usePosts(enabled: boolean) {
  return useQuery({
    queryKey: listKey,
    enabled,
    queryFn: async (): Promise<PostRow[]> => {
      const [{ objects }, index] = await Promise.all([consoleApi.listObjects({ bucket: DRAFT_BUCKET, prefix: "" }), readIndex()]);
      const files = objects.filter((o) => /^[^/]+\.md$/.test(o.key));
      const rows = await Promise.all(
        files.map(async (o) => {
          const slug = o.key.slice(0, -3);
          const source = (await readObject(DRAFT_BUCKET, o.key)) ?? "";
          return { slug, draft: parseDraft(source), state: stateOf(index.find((p) => p.slug === slug), await sha256(source)), modifiedMs: o.modifiedMs };
        }),
      );
      return rows.sort((a, b) => b.draft.date.localeCompare(a.draft.date) || a.slug.localeCompare(b.slug));
    },
  });
}

/** 編集する下書き。開いている間に読み直して、書いている途中のものを上書きしないようにする */
export function useDraft(slug: string) {
  return useQuery({
    queryKey: draftKey(slug),
    queryFn: async () => {
      const [source, index] = await Promise.all([readObject(DRAFT_BUCKET, `${slug}.md`), readIndex()]);
      return source === null ? null : { source, publishedRevision: index.find((p) => p.slug === slug)?.revision ?? "" };
    },
    staleTime: Infinity,
    gcTime: 0,
    refetchOnWindowFocus: false,
    refetchOnReconnect: false,
  });
}

/** 新しい下書き。同じ名前があれば作らない */
export async function createDraft(slug: string, source: string): Promise<void> {
  if ((await readObject(DRAFT_BUCKET, `${slug}.md`)) !== null) throw new Error("この URL の記事はもうあります");
  await write(DRAFT_BUCKET, { key: `${slug}.md`, type: "text/markdown", body: source });
}

/** 保存。base（最後に読んだ・保存した内容）と違っていたら、別のタブなどで変わっているので上書きしない */
export async function saveDraft(slug: string, source: string, base: string): Promise<void> {
  if (source === base) return;
  if ((await readObject(DRAFT_BUCKET, `${slug}.md`)) !== base) throw new Error("別の画面でこの記事が変わっています。書いた分をコピーしてから、ページを読み直してください");
  await write(DRAFT_BUCKET, { key: `${slug}.md`, type: "text/markdown", body: source });
}

/** 画像を公開バケットに置き、記事に書く名前（images/<名前>）を返す */
export async function uploadImage(slug: string, file: File): Promise<string> {
  const name = await imageName(file);
  await uploadObject(PUBLIC_BUCKET, `${slug}/${name}`, file);
  return `images/${name}`;
}

/** 取り込み。本文の画像の場所は、置いた先の URL（https://blog-storage-cloud.taramanji.com/...）に書き換える。画像を置き終えてから下書きを作る（途中で失敗したら記事はできず、やり直しても画像は増えない） */
export async function importPost(slug: string, { draft, images }: Imported): Promise<void> {
  if ((await readObject(DRAFT_BUCKET, `${slug}.md`)) !== null) throw new Error("この URL の記事はもうあります");
  const placed = new Map<string, string>();
  for (const [src, file] of images) placed.set(src, imageUrl(slug, await uploadImage(slug, file)));
  await createDraft(slug, serializeDraft({ ...draft, markdown: mapImages(draft.markdown, (src) => placed.get(src) ?? null) }));
}

/** 記事のファイル → 一覧の順に書く（一覧にあるのに記事がない、とならないように）。返り値は公開した版 */
export async function publish(slug: string, source: string): Promise<string> {
  const draft = parseDraft(source);
  const base = toMeta(slug, draft);
  const body = renderPost(slug, draft.markdown);
  // 名前に中身のハッシュが付くので、題名を変えると URL も変わり、SNS に古い画像が残らない
  const meta = { ...base, image: imageUrl(slug, await uploadImage(slug, await ogpFile(logo, base))) };
  const files = postFiles(meta, body);
  const revision = await sha256(source);
  const index = await readIndex();
  await Promise.all(files.map((f) => write(PUBLIC_BUCKET, f)));
  await writeIndex([...index.filter((p) => p.slug !== slug), { ...meta, revision }]);
  return revision;
}

/** 一覧から外してから、記事のファイルを消す。下書きと画像は残る */
export async function unpublish(slug: string): Promise<void> {
  const index = await readIndex();
  if (index.some((p) => p.slug === slug)) await writeIndex(index.filter((p) => p.slug !== slug));
  for (const ext of ["html", "json"]) {
    const key = `posts/${slug}.${ext}`;
    if ((await readObject(PUBLIC_BUCKET, key)) !== null) await consoleApi.deleteObject({ bucket: PUBLIC_BUCKET, key });
  }
}

export function useBlogMutations() {
  const qc = useQueryClient();
  const onSettled = () => void qc.invalidateQueries({ queryKey: listKey });
  return {
    create: useMutation({ mutationFn: ({ slug, source }: { slug: string; source: string }) => createDraft(slug, source), onSettled }),
    importPost: useMutation({ mutationFn: ({ slug, post }: { slug: string; post: Imported }) => importPost(slug, post), onSettled }),
    publish: useMutation({ mutationFn: ({ slug, source }: { slug: string; source: string }) => publish(slug, source), onSettled }),
    unpublish: useMutation({ mutationFn: (slug: string) => unpublish(slug), onSettled }),
    remove: useMutation({
      mutationFn: async (slug: string) => {
        await unpublish(slug);
        await consoleApi.deleteObject({ bucket: DRAFT_BUCKET, key: `${slug}.md` });
      },
      onSettled,
    }),
  };
}
