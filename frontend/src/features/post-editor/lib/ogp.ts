// 記事が共有されたときに出る画像（OGP）。taramanji.com の画像（frontend/public/ogp.png）と同じ見た目で、題名を入れて描く。
// 公開するときにブラウザの canvas で作り、公開バケットに置く。色は frontend/src/app/theme.css と同じ値

export const OGP_WIDTH = 1200;
export const OGP_HEIGHT = 630;
export type OgpText = { title: string; date: string; tags: string[] };

const SANS = '"IBM Plex Sans JP"';
const MONO = '"IBM Plex Mono"';
const MAX_LINES = 3;
const TITLE_X = 87;
const TITLE_WIDTH = OGP_WIDTH - TITLE_X - 72;

/** 行の頭に来てはいけない文字・行の終わりに来てはいけない文字 */
const NO_START = /^[、。，．・：；？！)\]）」』】〉》’”ー〜…ぁぃぅぇぉっゃゅょゎァィゥェォッャュョヮ,.!?:;%]/;
const NO_END = /[(（「『【〈《‘“[]$/;

/** 改行してよい単位に分ける。日本語は単語、英数字は空白まで */
export function breakable(title: string): string[] {
  const words = [...new Intl.Segmenter("ja", { granularity: "word" }).segment(title)].map((s) => s.segment);
  const out: string[] = [];
  for (const w of words) {
    const prev = out.at(-1);
    const joined = prev !== undefined && (NO_START.test(w) || NO_END.test(prev) || (/[!-~]$/.test(prev) && /^[!-~]/.test(w)));
    if (joined) out[out.length - 1] += w;
    else out.push(w);
  }
  return out;
}

/** 幅に入るように改行する。1 語が幅を超えるときは、文字で切る */
export function wrap(title: string, width: number, measure: (s: string) => number): string[] {
  const lines: string[] = [];
  let line = "";
  for (const unit of breakable(title)) {
    if (measure((line + unit).trimEnd()) <= width) {
      line += unit;
      continue;
    }
    if (line.trim()) lines.push(line.trimEnd());
    line = "";
    for (const c of unit.trimStart()) {
      if (line && measure(line + c) > width) {
        lines.push(line);
        line = "";
      }
      line += c;
    }
  }
  if (line.trim()) lines.push(line.trimEnd());
  return lines;
}

/** 3 行に収まる、なるべく大きい文字。文の途中で切れるより、少し小さくしても句読点や空白で切れるほうを選ぶ */
export function fitTitle(title: string, measure: (s: string, size: number) => number): { size: number; lines: string[] } {
  let best: { size: number; lines: string[]; score: number } | undefined;
  let lines: string[] = [];
  let size = 80;
  for (; size >= 48; size -= 2) {
    lines = wrap(title, TITLE_WIDTH, (s) => measure(s, size));
    if (lines.length > MAX_LINES) continue;
    let end = 0;
    const midway = lines.slice(0, -1).filter((l) => {
      end = title.indexOf(l, end) + l.length;
      return !/[、。！？!?)）」』】:：]$/.test(l) && title[end] !== " ";
    }).length;
    const score = size - midway * 14;
    if (!best || score > best.score) best = { size, lines, score };
  }
  if (best) return { size: best.size, lines: best.lines };
  size = 48;
  let last = lines[MAX_LINES - 1];
  while (measure(`${last}…`, size) > TITLE_WIDTH) last = last.slice(0, -1);
  return { size, lines: [...lines.slice(0, MAX_LINES - 1), `${last}…`] };
}

const COMMANDS = ["$ npm run build", "Creating an optimized production build...", "✓ Compiled successfully", "Route (app)              Size      First Load JS", "├ ○ /                    5.2 kB         92 kB", "└ ○ /api/health          0 B             0 B", "$ git push origin main", "Enumerating objects: 42, done.", "$ kubectl get pods", "web-7d9c5b6f4-x2k8p      1/1     Running"];

export async function drawOgp(canvas: HTMLCanvasElement, logo: string, { title, date, tags }: OgpText): Promise<void> {
  const mark = new Image();
  mark.src = logo;
  const meta = [date, ...tags].filter(Boolean).join("  ·  ");
  // フォントは使う文字の分だけ読まれる。読めなければ、別の書体で作らずに失敗させる
  const wanted: [string, string][] = [
    [`600 80px ${SANS}`, `${title}…taramanji Times`],
    [`400 26px ${SANS}`, meta || "a"],
    [`400 26px ${MONO}`, `${COMMANDS.join("")}blogs.taramanji.com`],
  ];
  const loaded = await Promise.all([mark.decode(), ...wanted.map(([font, text]) => document.fonts.load(font, text))]);
  if (loaded.slice(1).some((faces) => (faces as FontFace[]).length === 0)) throw new Error("共有の画像に使うフォントを読み込めませんでした");

  canvas.width = OGP_WIDTH;
  canvas.height = OGP_HEIGHT;
  const g = canvas.getContext("2d")!;
  g.fillStyle = "#0e0e10";
  g.fillRect(0, 0, OGP_WIDTH, OGP_HEIGHT);
  g.textBaseline = "alphabetic";

  g.font = `400 28px ${MONO}`;
  g.fillStyle = "rgb(255 255 255 / 0.06)";
  COMMANDS.forEach((c, i) => g.fillText(c, 105, 78 + i * 57));

  g.drawImage(mark, 44, 52, 90, 56);
  g.font = `600 38px ${SANS}`;
  g.fillStyle = "#f3f2ee";
  g.fillText("taramanji Times", 148, 93);

  const { size, lines } = fitTitle(title, (s, px) => {
    g.font = `600 ${px}px ${SANS}`;
    return g.measureText(s).width;
  });
  const lineHeight = size * 1.4;
  const height = lines.length * lineHeight;
  const top = 326 - height / 2;
  g.fillStyle = "#5194ff";
  g.fillRect(46, top, 5, height);
  g.font = `600 ${size}px ${SANS}`;
  g.fillStyle = "#f3f2ee";
  lines.forEach((l, i) => g.fillText(l, TITLE_X, top + lineHeight * i + lineHeight / 2 + size * 0.36));

  g.font = `400 26px ${MONO}`;
  g.fillStyle = "#9a9993";
  const site = "blogs.taramanji.com";
  const siteWidth = g.measureText(site).width;
  g.fillText(site, OGP_WIDTH - 72 - siteWidth, 572);
  g.font = `400 26px ${SANS}`;
  g.fillStyle = "#bdbcb6";
  let text = meta;
  while (g.measureText(text).width > OGP_WIDTH - 72 - siteWidth - 46 - 48) text = `${text.replace(/…$/, "").slice(0, -1)}…`;
  g.fillText(text, 46, 572);
}

export async function ogpFile(logo: string, text: OgpText): Promise<File> {
  const canvas = document.createElement("canvas");
  await drawOgp(canvas, logo, text);
  const blob = await new Promise<Blob | null>((resolve) => canvas.toBlob(resolve, "image/png"));
  if (!blob) throw new Error("共有の画像を作れませんでした");
  return new File([blob], "ogp.png", { type: "image/png" });
}
