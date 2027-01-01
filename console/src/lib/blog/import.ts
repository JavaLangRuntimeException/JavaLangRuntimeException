import { unzipSync, type UnzipFileFilter } from "fflate";
import { parseDraft, type Draft } from "./markdown";
import { IMAGE_TYPES, MAX_IMAGE_BYTES } from "./publish";

// 手元の .md か、.md と画像をまとめた .zip から、下書きを作る。
// 画像は、本文から指しているものだけを使う（公開バケットに置くので、使っていないものまで上げない）

export type Imported = {
  /** URL の名前の候補（決められなければ空） */
  slug: string;
  draft: Draft;
  /** 本文に書かれた場所 → 画像 */
  images: Map<string, File>;
  /** 本文にあるのに、ファイルが見つからない画像 */
  missing: string[];
  /** zip にあるのに、本文で使っていない画像 */
  unused: string[];
};

const MAX_TOTAL_BYTES = 200 * 1024 * 1024;
const isMarkdown = (path: string) => /\.(md|markdown)$/i.test(path);
const isImage = (path: string) => IMAGE_TYPES.some((ext) => path.toLowerCase().endsWith(ext));
const isRemote = (src: string) => /^(https?:)?\/\/|^data:/i.test(src);

/** コードの外にある画像（![説明](場所) と <img>）を、fn が返す場所に書き換える。null なら場所はそのまま */
export function mapImages(markdown: string, fn: (src: string) => string | null): string {
  const image = /(`+)(?!`)[\s\S]*?[^`]\1(?!`)|!\[([^\]]*)\]\(((?:[^()\n]|\([^()\n]*\))*)\)|<img\s[^>]*>/g;
  const replace = (text: string) =>
    text.replace(image, (all: string, tick?: string, alt?: string, inner?: string) => {
      if (tick) return all;
      if (inner === undefined) {
        // 生の HTML は出せないので、Markdown の書き方にそろえる
        const attr = (name: string) => new RegExp(`\\s${name}\\s*=\\s*(?:"([^"]*)"|'([^']*)')`, "i").exec(all)?.slice(1).find((v) => v !== undefined) ?? "";
        const src = attr("src");
        return src ? `![${attr("alt").replace(/[[\]]/g, " ")}](${fn(src) ?? src})` : all;
      }
      const m = /^\s*(?:<([^>]*)>|(.*?))(\s+(?:"[^"]*"|'[^']*'))?\s*$/.exec(inner);
      const to = m && fn(m[1] ?? m[2]);
      return to ? `![${alt}](${to}${m[3] ?? ""})` : all;
    });
  // ``` か ~~~ で囲んだところは飛ばす
  let fence = "";
  let text: string[] = [];
  const out: string[] = [];
  const flush = () => {
    if (text.length > 0) out.push(replace(text.join("\n")));
    text = [];
  };
  for (const line of markdown.split("\n")) {
    const mark = /^\s*(`{3,}|~{3,})(.*)$/.exec(line);
    if (fence) {
      out.push(line);
      if (mark && mark[1].startsWith(fence) && !mark[2].trim()) fence = "";
    } else if (mark) {
      flush();
      out.push(line);
      fence = mark[1];
    } else text.push(line);
  }
  flush();
  return out.join("\n");
}

/** 先頭の設定（Qiita・Zenn の書き方のタグも読む）と、題名（なければ最初の # 見出し）を取り出す */
export function toDraft(source: string, today: string): Draft {
  const text = source.replace(/^\uFEFF/, "").replace(/\r\n?/g, "\n");
  const draft = parseDraft(text);
  const head = draft.markdown === text ? "" : text.slice(0, text.length - draft.markdown.length);
  const tags = /^(?:tags|topics):[ \t]*(\[[^\]]*\]|(?:\n[ \t]*-[^\n]*)+)/m.exec(head)?.[1];
  if (tags) {
    const items = tags.startsWith("[") ? tags.slice(1, -1).split(",") : tags.trim().split("\n").map((l) => l.replace(/^\s*-/, ""));
    draft.tags = items.map((t) => t.trim().replace(/^(["'])(.*)\1$/, "$2")).filter(Boolean).join(", ");
  }
  const h1 = /^\s*# +(.+?)[ \t#]*(?:\n|$)/.exec(draft.markdown);
  if (h1 && (!draft.title || draft.title === h1[1])) {
    draft.title = h1[1];
    draft.markdown = draft.markdown.slice(h1[0].length);
  }
  const day = (s: string) => /^\d{4}-\d{2}-\d{2}/.exec(s)?.[0] ?? "";
  return { ...draft, date: day(draft.date) || today, updated: day(draft.updated), markdown: draft.markdown.replace(/^\n+/, "") };
}

/** zip の中の名前。UTF-8 の印がない zip（Mac の Finder、日本語の Windows）は 1 バイトずつ読まれているので、読み直す */
export function zipName(name: string): string {
  // eslint-disable-next-line no-control-regex
  if (!/[\x80-\xff]/.test(name) || /[^\x00-\xff]/.test(name)) return name.normalize("NFC");
  const bytes = Uint8Array.from(name, (c) => c.charCodeAt(0));
  for (const encoding of ["utf-8", "shift_jis"]) {
    try {
      return new TextDecoder(encoding, { fatal: true }).decode(bytes).normalize("NFC");
    } catch {
      // 次の文字コードで読む
    }
  }
  return name;
}

async function unzipFiles(file: File): Promise<Map<string, Uint8Array<ArrayBuffer>>> {
  const data = new Uint8Array(await file.arrayBuffer());
  let total = 0;
  let tooLarge = "";
  const filter: UnzipFileFilter = ({ name, originalSize }) => {
    const path = zipName(name);
    // __MACOSX と . で始まるものは、Mac が足す見えないファイル
    if (path.split("/").some((p) => p.startsWith(".") || p === "__MACOSX") || !(isMarkdown(path) || isImage(path))) return false;
    total += originalSize;
    if (originalSize > MAX_IMAGE_BYTES) tooLarge ||= `${path}: 1 つ 20 MB までです`;
    else if (total > MAX_TOTAL_BYTES) tooLarge ||= "zip の中身は、合わせて 200 MB までです";
    return !tooLarge;
  };
  let files: Record<string, Uint8Array>;
  try {
    // 非同期の unzip は大きいファイルで blob: の Worker を使い、CSP に止められるので使わない
    files = unzipSync(data, { filter });
  } catch {
    throw new Error("zip を開けませんでした。壊れているか、パスワードが付いています");
  }
  if (tooLarge) throw new Error(tooLarge);
  return new Map(Object.entries(files).map(([name, bytes]) => [zipName(name), bytes as Uint8Array<ArrayBuffer>]));
}

/** 本文に書かれた場所を、zip の中の場所にする（dir は .md のあるフォルダー） */
function resolve(dir: string, src: string): string {
  const parts = dir ? dir.split("/") : [];
  for (const p of src.split("/")) {
    if (p === "..") parts.pop();
    else if (p && p !== ".") parts.push(p);
  }
  return parts.join("/").normalize("NFC");
}

const decode = (s: string) => {
  try {
    return decodeURIComponent(s);
  } catch {
    return s;
  }
};

/** URL の名前の候補。article.md のような決まった名前は使わず、フォルダーや zip の名前を見る */
function guessSlug(names: string[]): string {
  for (const name of names) {
    const slug = name.replace(/\.[^.]+$/, "").toLowerCase().replace(/[^a-z0-9]+/g, "-").replace(/^-|-$/g, "").slice(0, 80).replace(/-$/, "");
    if (slug && !["article", "index", "readme", "posts", "post", "main"].includes(slug)) return slug;
  }
  return "";
}

export async function readPost(file: File, today: string): Promise<Imported> {
  const zip = /\.zip$/i.test(file.name);
  if (!zip && !isMarkdown(file.name)) throw new Error("取り込めるのは .md か .zip です");
  const files = zip ? await unzipFiles(file) : new Map([[file.name, new Uint8Array(await file.arrayBuffer())]]);
  const posts = [...files.keys()].filter(isMarkdown);
  if (posts.length === 0) throw new Error("zip の中に .md がありません");
  if (posts.length > 1) throw new Error(`zip に入れる .md は 1 つにしてください（${posts.join("、")}）`);
  const [path] = posts;
  const dir = path.split("/").slice(0, -1).join("/");
  const draft = toDraft(new TextDecoder().decode(files.get(path)), today);

  const images = new Map<string, File>();
  const missing = new Set<string>();
  const used = new Set<string>();
  draft.markdown = mapImages(draft.markdown, (src) => {
    if (isRemote(src)) return null;
    const found = [src, decode(src)].map((s) => resolve(dir, s)).find((p) => isImage(p) && files.has(p));
    if (!found) missing.add(src);
    else {
      used.add(found);
      images.set(src, new File([files.get(found)!], found.split("/").pop()!));
    }
    return null;
  });
  return {
    slug: guessSlug([path.split("/").pop()!, dir.split("/").pop()!, ...(zip ? [file.name] : [])]),
    draft,
    images,
    missing: [...missing],
    unused: [...files.keys()].filter((p) => isImage(p) && !used.has(p)),
  };
}
