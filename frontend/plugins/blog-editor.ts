import { execFile } from "node:child_process";
import { createHash } from "node:crypto";
import { existsSync, readFileSync, writeFileSync } from "node:fs";
import type { IncomingMessage } from "node:http";
import { basename, extname, join } from "node:path";
import { promisify } from "node:util";
import type { Plugin } from "vite";
import { parsePost, renderPost, SLUG } from "./markdown.ts";

// 開発サーバーだけの、記事を書くための道具
//  - 記事の画面に画像をドロップすると、公開バケットに置いて、Markdown のその位置に画像の行を足す
//  - Markdown を保存すると、画面を読み直さずに本文だけを入れ替える（読んでいる位置が動かない）

/** taramanji cloud のコンソール。アップロードはここの /_objects/ に送る（Cloudflare Access の後ろ） */
const CONSOLE = process.env.CLOUD_CONSOLE_URL ?? "https://cloud.taramanji.com";
const BUCKET = "blog";
const TYPES = [".png", ".jpg", ".jpeg", ".gif", ".webp"];
const MAX_BYTES = 20 * 1024 * 1024;

export const revisionOf = (source: string) => createHash("sha256").update(source).digest("hex").slice(0, 16);

/** バケットに置く名前。URL に使える文字だけにし、中身のハッシュを付けて、別の画像を上書きしないようにする */
export function imageName(original: string, data: Uint8Array): string {
  const ext = extname(original).toLowerCase();
  if (!TYPES.includes(ext)) throw new Error(`置ける画像は ${TYPES.join("・")} です: ${original}`);
  const stem = original.slice(0, -ext.length).normalize("NFKC").toLowerCase().replace(/[^a-z0-9]+/g, "-").replace(/^-|-$/g, "").slice(0, 60) || "image";
  return `${stem}-${createHash("sha256").update(data).digest("hex").slice(0, 8)}${ext}`;
}

/** line 行目の前に画像を足す（前後は 1 行ずつ空ける）。line がファイルの行数以上なら最後に足す */
export function insertImages(source: string, line: number, images: { name: string; alt: string }[]): string {
  const eol = source.includes("\r\n") ? "\r\n" : "\n";
  const lines = source.split(/\r?\n/);
  const before = lines.slice(0, line);
  const after = lines.slice(line);
  while (before.length && !before[before.length - 1].trim()) before.pop();
  while (after.length && !after[0].trim()) after.shift();
  const added = images.flatMap(({ name, alt }) => ["", `![${alt.replace(/[[\]\\\r\n]/g, " ").trim()}](images/${name})`]);
  return [...before, ...added, "", ...after].join(eol);
}

class HttpError extends Error {
  readonly status: number;
  constructor(status: number, message: string) {
    super(message);
    this.status = status;
  }
}

/** Access のトークン。cloudflared が手元に持っているものを使う（このファイルや環境変数には書かない） */
async function accessToken(): Promise<string> {
  const login = `cloudflared access login ${CONSOLE}`;
  const out = await promisify(execFile)("cloudflared", ["access", "token", `-app=${CONSOLE}`], { timeout: 15_000 }).catch((e: NodeJS.ErrnoException) => {
    throw new HttpError(401, e.code === "ENOENT" ? `cloudflared がありません。brew install cloudflared のあと、${login} を実行してください` : `ログインが要ります。${login} を実行してください`);
  });
  const token = out.stdout.trim();
  if (!/^[\w-]+\.[\w-]+\.[\w-]+$/.test(token)) throw new HttpError(401, `ログインが要ります。${login} を実行してください`);
  return token;
}

async function upload(key: string, data: Uint8Array<ArrayBuffer>): Promise<void> {
  const res = await fetch(`${CONSOLE}/_objects/${BUCKET}/${key}`, {
    method: "PUT",
    body: data,
    headers: { "content-type": "application/octet-stream", "cf-access-token": await accessToken() },
    redirect: "manual",
    signal: AbortSignal.timeout(60_000),
  });
  if (res.status >= 300 && res.status < 400) throw new HttpError(401, `ログインの期限が切れています。cloudflared access login ${CONSOLE} を実行してください`);
  if (!res.ok) throw new HttpError(502, `アップロードできませんでした（HTTP ${res.status}）`);
}

async function read(req: IncomingMessage): Promise<Uint8Array<ArrayBuffer>> {
  const chunks: Buffer[] = [];
  let size = 0;
  for await (const chunk of req as AsyncIterable<Buffer>) {
    size += chunk.length;
    if (size > MAX_BYTES) throw new HttpError(413, "画像は 1 枚 20 MB までです");
    chunks.push(chunk);
  }
  return new Uint8Array(Buffer.concat(chunks));
}

export function blogEditor(): Plugin {
  let dir = "";
  return {
    name: "taramanji-blog-editor",
    apply: "serve",
    configResolved(config) {
      dir = join(config.root, "content/blog");
    },
    configureServer(server) {
      server.middlewares.use("/__blog", (req, res) => {
        const handle = async () => {
          // ほかのサイトのページや、LAN のほかの端末から書き込めないようにする
          const host = req.headers.host ?? "";
          if (!/^([a-z0-9-]+\.)?localhost(:\d+)?$/.test(host) || req.headers.origin !== `http://${host}`) throw new HttpError(403, "手元の画面からだけ使えます");
          const url = new URL(req.url ?? "/", "http://localhost");
          const slug = url.searchParams.get("slug") ?? "";
          const file = join(dir, `${slug}.md`);
          if (!SLUG.test(slug) || !existsSync(file)) throw new HttpError(404, "記事がありません");

          if (req.method === "PUT" && url.pathname === "/image") {
            const original = url.searchParams.get("name") ?? "";
            const data = await read(req);
            let name: string;
            try {
              name = imageName(original, data);
            } catch (e) {
              throw new HttpError(400, (e as Error).message);
            }
            await upload(`${slug}/${name}`, data);
            return { name };
          }
          if (req.method === "POST" && url.pathname === "/insert") {
            const body = JSON.parse(Buffer.from(await read(req)).toString("utf8")) as { line: number; revision: string; images: { name: string; alt: string }[] };
            const source = readFileSync(file, "utf8");
            // 画面に出したあとでファイルが変わっていたら、行がずれているので書き込まない
            if (revisionOf(source) !== body.revision) throw new HttpError(409, "記事が変わっています。もう一度ドロップしてください");
            if (!Number.isInteger(body.line) || body.line < 0) throw new HttpError(400, "位置が正しくありません");
            writeFileSync(file, insertImages(source, body.line, body.images));
            return {};
          }
          throw new HttpError(404, "ありません");
        };
        handle().then(
          (value) => res.setHeader("content-type", "application/json").end(JSON.stringify(value)),
          (e: Error) => {
            res.statusCode = e instanceof HttpError ? e.status : 500;
            res.setHeader("content-type", "application/json").end(JSON.stringify({ message: e.message }));
          },
        );
      });
    },
    // 本文だけの変更なら、読み直さずに新しい本文を画面へ送る。題名などの変更・書き間違いは Vite に任せる（読み直し・エラー表示）
    async hotUpdate({ file, type, read: readFile, modules }) {
      if (this.environment.name !== "client" || type !== "update" || !file.startsWith(`${dir}/`) || !file.endsWith(".md")) return;
      const slug = basename(file, ".md");
      const source = await readFile();
      try {
        const { meta, markdown, line } = parsePost(slug, source);
        const metaModule = modules.find((m) => m.id?.endsWith("?meta"));
        if (metaModule?.transformResult && metaModule.transformResult.code !== `export default ${JSON.stringify(meta)};`) return;
        const body = { ...renderPost(slug, markdown, line), revision: revisionOf(source) };
        for (const m of modules) this.environment.moduleGraph.invalidateModule(m);
        this.environment.hot.send("blog:body", { slug, body });
        return [];
      } catch {
        return;
      }
    },
  };
}
