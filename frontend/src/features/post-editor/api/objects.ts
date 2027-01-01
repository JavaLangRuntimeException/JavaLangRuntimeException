// バケット（taramanji cloud）のファイルの読み書き。content サービスが管理者か確かめてから渡す（/api/blog/objects/）

export type StoredObject = { key: string; size: number; modified: string };

/** この環境にはブログのバケットがない（本番だけにある） */
export class NotConfiguredError extends Error {}
/** バケットがまだない */
export class MissingBucketError extends Error {}

const url = (bucket: string, key?: string) => `/api/blog/objects/${bucket}${key === undefined ? "" : `/${key.split("/").map(encodeURIComponent).join("/")}`}`;

async function call(what: string, bucket: string, key?: string, init?: RequestInit): Promise<Response> {
  const res = await fetch(url(bucket, key), { cache: "no-store", credentials: "same-origin", ...init }).catch(() => {
    throw new Error(`${what}。通信を確かめて、もう一度試してください`);
  });
  if (res.status === 401 || res.status === 403) throw new Error(`${what}。ログインの期限が切れています。別のタブで管理画面を開いてログインし直してから、もう一度試してください`);
  if (res.status === 503) throw new NotConfiguredError(`${what}（HTTP 503）`);
  return res;
}

/** 「ない」と確かめられた 404 か。入れ替え中の古い版などが返した 404 は、ないことにしない（公開中の一覧を空で上書きしないように） */
const isMissing = (res: Response) => res.status === 404 && res.headers.get("X-Blog-Object") === "missing";

/** ないときだけ null。ほかの失敗は throw する */
export async function readObject(bucket: string, key: string): Promise<string | null> {
  const res = await call("読み込めませんでした", bucket, key);
  if (isMissing(res)) return null;
  if (!res.ok) throw new Error(`読み込めませんでした（HTTP ${res.status}）`);
  return res.text();
}

export async function listObjects(bucket: string): Promise<StoredObject[]> {
  const res = await call("読み込めませんでした", bucket);
  if (isMissing(res)) throw new MissingBucketError(bucket);
  if (!res.ok) throw new Error(`読み込めませんでした（HTTP ${res.status}）`);
  return ((await res.json()) as { objects: StoredObject[] }).objects;
}

export async function uploadObject(bucket: string, key: string, body: Blob): Promise<void> {
  const res = await call("保存できませんでした", bucket, key, { method: "PUT", body, headers: { "Content-Type": "application/octet-stream" } });
  if (!res.ok) throw new Error(res.status === 413 ? "ファイルが大きすぎます" : `保存できませんでした（HTTP ${res.status}）`);
}

export async function deleteObject(bucket: string, key: string): Promise<void> {
  const res = await call("消せませんでした", bucket, key, { method: "DELETE" });
  if (!res.ok) throw new Error(`消せませんでした（HTTP ${res.status}）`);
}
