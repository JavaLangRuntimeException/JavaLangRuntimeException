import hljs from "highlight.js";
import MarkdownIt, { type Token } from "markdown-it";

// ブログ（blogs.taramanji.com）の記事。Markdown を、プレビューでも公開でも同じ HTML にする。書き方は Qiita に合わせる
//  - コードは ```yaml:ファイル名、補足は :::note info / warn / alert
//  - 画像は ![説明](images/01.png) と書くと、公開バケットの <スラッグ>/01.png を指す
// 保存するときは、先頭に題名などを付けた 1 つの .md にする

export type PostMeta = {
  slug: string;
  title: string;
  /** YYYY-MM-DD */
  date: string;
  updated?: string;
  description: string;
  tags: string[];
  /** 共有されたときに出す画像（記事の最初の画像） */
  image?: string;
};
export type TocItem = { id: string; label: string; level: 2 | 3 };
export type PostBody = { html: string; toc: TocItem[] };

/** 編集中の記事（題名などは空のこともある） */
export type Draft = { title: string; date: string; updated: string; description: string; tags: string; markdown: string };

/** 画像と公開した記事を置くバケット（公開）と、下書きを置くバケット（非公開） */
export const PUBLIC_BUCKET = "blog";
export const DRAFT_BUCKET = "blog-drafts";
export const IMAGE_ORIGIN = `https://${PUBLIC_BUCKET}-storage-cloud.taramanji.com`;

const SLUG = /^[a-z0-9]+(-[a-z0-9]+)*$/;
const DATE = /^\d{4}-\d{2}-\d{2}$/;

/** スラッグの間違い（なければ空）。index と posts は、公開したファイルの置き場所とぶつかるので使えない */
export function slugProblem(slug: string): string {
  if (!SLUG.test(slug) || slug.length > 80) return "英小文字・数字・ハイフンで、80 文字までにしてください";
  return slug === "index" || slug === "posts" ? "この名前は使えません" : "";
}

/** 画像の書き方（images/01.png・01.png）を、公開バケットの URL にする。https:// で始まるものはそのまま */
export function imageUrl(slug: string, src: string): string {
  if (/^https?:\/\//.test(src)) return src;
  const path = src.replace(/^\.\//, "").replace(/^images\//, "");
  if (path.startsWith("/") || path.split("/").includes("..")) throw new Error(`画像は images/<ファイル名> か https:// の URL で書いてください: ${src}`);
  return `${IMAGE_ORIGIN}/${slug}/${path}`;
}

const FIELDS = ["title", "date", "updated", "description", "tags"] as const;

/** 下書きのファイル（先頭に --- で囲んだ題名など、続けて本文） */
export function serializeDraft(draft: Draft): string {
  const oneLine = (s: string) => s.replace(/\s*[\r\n]+\s*/g, " ").trim();
  const head = FIELDS.filter((k) => draft[k]).map((k) => `${k}: "${oneLine(draft[k])}"`);
  return `---\n${head.join("\n")}\n---\n${draft.markdown}`;
}

/** --- がなければ全部を本文とみなす（手で置いた .md も開けるように） */
export function parseDraft(source: string): Draft {
  const draft: Draft = { title: "", date: "", updated: "", description: "", tags: "", markdown: source };
  const m = /^---\r?\n([\s\S]*?)\r?\n?---(?:\r?\n|$)/.exec(source);
  if (!m) return draft;
  draft.markdown = source.slice(m[0].length);
  for (const line of m[1].split(/\r?\n/)) {
    const at = line.indexOf(":");
    const key = FIELDS.find((k) => k === line.slice(0, at).trim());
    const value = line.slice(at + 1).trim();
    if (key) draft[key] = /^(".*"|'.*')$/.test(value) ? value.slice(1, -1) : value;
  }
  return draft;
}

/** 公開する形。足りない・間違っているところがあれば throw する */
export function toMeta(slug: string, draft: Draft): PostMeta {
  const problem = slugProblem(slug);
  if (problem) throw new Error(problem);
  if (!draft.title.trim()) throw new Error("題名を入れてください");
  if (!DATE.test(draft.date)) throw new Error("日付を入れてください");
  if (!draft.description.trim()) throw new Error("説明を入れてください（一覧と、共有されたときに出ます）");
  if (!draft.markdown.trim()) throw new Error("本文がありません");
  const first = /!\[[^\]]*\]\(([^)\s]+)/.exec(draft.markdown)?.[1];
  return {
    slug,
    title: draft.title.trim(),
    date: draft.date,
    ...(DATE.test(draft.updated) && { updated: draft.updated }),
    description: draft.description.trim(),
    tags: draft.tags.split(",").map((t) => t.trim()).filter(Boolean),
    ...(first && { image: imageUrl(slug, first) }),
  };
}

const NOTES = ["info", "warn", "alert"];

/** :::note info 〜 ::: */
function notes(md: InstanceType<typeof MarkdownIt>) {
  md.block.ruler.before("fence", "note", (state, startLine, endLine, silent) => {
    const lineAt = (n: number) => state.src.slice(state.bMarks[n] + state.tShift[n], state.eMarks[n]).trim();
    const open = /^:::note(?:\s+(\w+))?$/.exec(lineAt(startLine));
    if (!open) return false;
    if (silent) return true;
    let next = startLine + 1;
    while (next < endLine && lineAt(next) !== ":::") next++;
    const kind = NOTES.includes(open[1]) ? open[1] : "info";
    state.push("note_open", "div", 1).attrSet("class", `note note-${kind}`);
    state.md.block.tokenize(state, startLine + 1, next);
    state.push("note_close", "div", -1);
    state.line = Math.min(next + 1, endLine);
    return true;
  }, { alt: ["paragraph", "blockquote", "list"] });
}

const textOf = (token: Token) => (token.children ?? []).filter((t) => t.type === "text" || t.type === "code_inline").map((t) => t.content).join("");

export function renderPost(slug: string, markdown: string): PostBody {
  // html: false なので、記事の中の生の HTML はタグにならず文字として出る
  const md = new MarkdownIt({ html: false, linkify: true, breaks: true });
  md.use(notes);
  const esc = md.utils.escapeHtml;

  const toc: TocItem[] = [];
  const used = new Map<string, number>();
  md.core.ruler.push("post", (state) => {
    state.tokens.forEach((token, i) => {
      if (token.type === "heading_open") {
        const level = Number(token.tag.slice(1));
        // 記事の題名が h1 なので、本文の見出しは h2 から
        if (level === 1) throw new Error("本文の見出しは ## から始めてください（# は題名に使います）");
        const label = textOf(state.tokens[i + 1]);
        const base = label.trim().toLowerCase().replace(/[^\p{L}\p{N}]+/gu, "-").replace(/^-|-$/g, "") || "section";
        const n = used.get(base) ?? 0;
        used.set(base, n + 1);
        const id = n ? `${base}-${n + 1}` : base;
        token.attrSet("id", id);
        if (level === 2 || level === 3) toc.push({ id, label, level });
      }
      for (const child of token.children ?? []) {
        if (child.type === "image") {
          child.attrSet("src", imageUrl(slug, String(child.attrGet("src") ?? "")));
          child.attrSet("loading", "lazy");
          child.attrSet("decoding", "async");
        }
        if (child.type === "link_open" && /^https?:/.test(String(child.attrGet("href") ?? ""))) {
          child.attrSet("target", "_blank");
          child.attrSet("rel", "noopener noreferrer");
        }
      }
    });
  });

  // ```yaml:networkpolicy.yaml → 上にファイル名、中は色分け（公開のときに済ませ、読む人のブラウザでは何もしない）
  md.renderer.rules.fence = (tokens, idx) => {
    const [lang = "", ...name] = tokens[idx].info.trim().split(":");
    const code = tokens[idx].content;
    const body = hljs.getLanguage(lang) ? hljs.highlight(code, { language: lang }).value : esc(code);
    const caption = name.length ? `<figcaption>${esc(name.join(":"))}</figcaption>` : "";
    return `<figure class="code">${caption}<pre tabindex="0"><code>${body}</code></pre></figure>\n`;
  };
  // 横に長い表は、ページではなく表だけを横に送る
  md.renderer.rules.table_open = () => '<div class="table" tabindex="0"><table>\n';
  md.renderer.rules.table_close = () => "</table></div>\n";

  return { html: md.render(markdown), toc };
}
