import hljs from "highlight.js";
import MarkdownIt, { type Token } from "markdown-it";
import type { PostBody, PostMeta, TocItem } from "../src/entities/post/model/types.ts";

// 記事（content/blog/<スラッグ>.md）を、ビルドのときに HTML にする。書き方は Qiita に合わせる
//  - 先頭の --- で囲んだところに title・date・description・tags・draft
//  - コードは ```yaml:ファイル名、補足は :::note info / warn / alert
//  - 画像は ![説明](images/01.png) と書くと、公開バケットの <スラッグ>/01.png を指す

/** 画像を置く公開バケット（taramanji cloud の本番の `blog`） */
export const IMAGE_ORIGIN = "https://blog-storage-cloud.taramanji.com";

export const SLUG = /^[a-z0-9]+(-[a-z0-9]+)*$/;
const DATE = /^\d{4}-\d{2}-\d{2}$/;
const KEYS = new Set(["title", "date", "updated", "description", "tags", "image", "draft"]);

const unquote = (s: string) => (/^(".*"|'.*')$/.test(s) ? s.slice(1, -1) : s);

/** 画像の書き方（images/01.png・01.png）を、公開バケットの URL にする。https:// で始まるものはそのまま */
export function imageUrl(slug: string, src: string): string {
  if (/^https?:\/\//.test(src)) return src;
  const path = src.replace(/^\.\//, "").replace(/^images\//, "");
  if (path.startsWith("/") || path.split("/").includes("..")) throw new Error(`画像は images/<ファイル名> か https:// の URL で書いてください: ${src}`);
  return `${IMAGE_ORIGIN}/${slug}/${path}`;
}

/** 先頭の設定と本文に分ける。足りない・間違っているときはビルドを止める（壊れた記事を出さない） */
export function parsePost(slug: string, source: string): { meta: PostMeta; markdown: string; /** 本文が始まる行（0 から） */ line: number } {
  const fail = (message: string): never => {
    throw new Error(`content/blog/${slug}.md: ${message}`);
  };
  if (!SLUG.test(slug)) fail("ファイル名は英小文字・数字・ハイフンにしてください（URL になる）");
  const m = /^---\r?\n([\s\S]*?)\r?\n---(?:\r?\n|$)/.exec(source);
  if (!m) return fail("先頭に --- で囲んだ設定（title・date・description）が要ります");
  const values: Record<string, string> = {};
  for (const line of m[1].split(/\r?\n/)) {
    if (!line.trim()) continue;
    const at = line.indexOf(":");
    const key = line.slice(0, at).trim();
    if (at < 0 || !KEYS.has(key)) fail(`設定に使えない行です: ${line}`);
    values[key] = unquote(line.slice(at + 1).trim());
  }
  for (const key of ["title", "date", "description"]) if (!values[key]) fail(`${key} がありません`);
  for (const key of ["date", "updated"]) if (values[key] && !DATE.test(values[key])) fail(`${key} は YYYY-MM-DD で書いてください`);
  if (values.draft && !["true", "false"].includes(values.draft)) fail("draft は true か false にしてください");
  const markdown = source.slice(m[0].length);
  const first = /!\[[^\]]*\]\(([^)\s]+)/.exec(markdown)?.[1];
  const image = values.image || first;
  return {
    meta: {
      slug,
      title: values.title,
      date: values.date,
      ...(values.updated && { updated: values.updated }),
      description: values.description,
      tags: (values.tags ?? "").replace(/^\[|\]$/g, "").split(",").map((t) => unquote(t.trim())).filter(Boolean),
      ...(image && { image: imageUrl(slug, image) }),
      draft: values.draft === "true",
    },
    markdown,
    line: m[0].split("\n").length - 1,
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
    const note = state.push("note_open", "div", 1);
    note.attrSet("class", `note note-${kind}`);
    note.map = [startLine, Math.min(next + 1, endLine)];
    state.md.block.tokenize(state, startLine + 1, next);
    state.push("note_close", "div", -1);
    state.line = Math.min(next + 1, endLine);
    return true;
  }, { alt: ["paragraph", "blockquote", "list"] });
}

const textOf = (token: Token) => (token.children ?? []).filter((t) => t.type === "text" || t.type === "code_inline").map((t) => t.content).join("");

/** firstLine を渡すと、いちばん外側の要素に、元のファイルの行（data-start・data-end）を付ける（画像を落とす位置に使う。開発だけ） */
export function renderPost(slug: string, markdown: string, firstLine?: number): PostBody {
  // html: false なので、記事の中の生の HTML はタグにならず文字として出る
  const md = new MarkdownIt({ html: false, linkify: true, breaks: true });
  md.use(notes);
  const esc = md.utils.escapeHtml;

  const toc: TocItem[] = [];
  const used = new Map<string, number>();
  md.core.ruler.push("post", (state) => {
    state.tokens.forEach((token, i) => {
      if (firstLine !== undefined && token.level === 0 && token.nesting >= 0 && token.map) {
        token.attrSet("data-start", String(firstLine + token.map[0]));
        token.attrSet("data-end", String(firstLine + token.map[1]));
      }
      if (token.type === "heading_open") {
        const level = Number(token.tag.slice(1));
        // 記事の題名が h1 なので、本文の見出しは h2 から
        if (level === 1) throw new Error(`content/blog/${slug}.md: 本文の見出しは ## から始めてください`);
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

  // ```yaml:networkpolicy.yaml → 上にファイル名、中は色分け（ビルドのときに済ませ、ブラウザでは何もしない）
  md.renderer.rules.fence = (tokens, idx, _options, _env, self) => {
    const [lang = "", ...name] = tokens[idx].info.trim().split(":");
    const code = tokens[idx].content;
    const body = hljs.getLanguage(lang) ? hljs.highlight(code, { language: lang }).value : esc(code);
    const caption = name.length ? `<figcaption>${esc(name.join(":"))}</figcaption>` : "";
    return `<figure class="code"${self.renderAttrs(tokens[idx])}>${caption}<pre tabindex="0"><code>${body}</code></pre></figure>\n`;
  };
  // 横に長い表は、ページではなく表だけを横に送る
  md.renderer.rules.table_open = (tokens, idx, _options, _env, self) => `<div class="table" tabindex="0"${self.renderAttrs(tokens[idx])}><table>\n`;
  md.renderer.rules.table_close = () => "</table></div>\n";

  return { html: md.render(markdown), toc };
}
