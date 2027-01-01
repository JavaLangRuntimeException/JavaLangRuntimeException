// README の動く図（docs/images/flow-*.svg）を作る。
// 中身はコンソールのガイドと同じデータ（console/src/lib/flow.ts）なので、説明を直すときは 1 か所でよい。
//   node docs/diagrams/flows.mjs
// GitHub は README の中の SVG のスクリプトを動かさないので、動きは CSS の transform と opacity だけで作る（1 枚 10 KB ほど）
import { readFileSync, writeFileSync } from "node:fs";
import { fileURLToPath } from "node:url";
import { flows, marksAt } from "../../console/src/lib/flow.ts";

const at = (p) => fileURLToPath(new URL(p, import.meta.url));
const esc = (s) => s.replace(/&/g, "&amp;").replace(/</g, "&lt;").replace(/>/g, "&gt;");
const kebab = (s) => s.replace(/[A-Z]/g, (c) => `-${c.toLowerCase()}`);

const W = 800, STEP = 2.6, END = 1.6, RIDE = 0.9;
const plain = {
  user: "M12 11a3.5 3.5 0 1 0 0-7 3.5 3.5 0 0 0 0 7ZM5 20c0-4 3-6.5 7-6.5s7 2.5 7 6.5",
  github: "M7 7.5v9M7 7.5a2 2 0 1 0 0-4 2 2 0 0 0 0 4ZM7 20.5a2 2 0 1 0 0-4 2 2 0 0 0 0 4ZM17 9.5a2 2 0 1 0 0-4 2 2 0 0 0 0 4ZM17 9.5c0 4-10 2.5-10 7",
  clock: "M12 20a8 8 0 1 0 0-16 8 8 0 0 0 0 16ZM12 7.5V12H8.5",
};

function icon(id) {
  if (plain[id]) return `<rect width="24" height="24" rx="3" class="box"/><path d="${plain[id]}" class="line"/>`;
  return readFileSync(at(`icons/cloud/${id}.svg`), "utf8").replace(/^<svg[^>]*>|<\/svg>\s*$/g, "");
}
/** 全角は 1、半角は 0.58 として、物の札の幅を見積もる */
const widthOf = (s, size) => [...s].reduce((w, c) => w + (c.charCodeAt(0) > 255 ? 1 : 0.58), 0) * size;
const mark = (kind) => `<circle r="9" class="bg"/><circle r="8" class="${kind}"/><path d="${kind === "ok" ? "m-3.6.2 2.6 2.6L3.7-2.4" : "m-3-3 6 6m0-6-6 6"}" class="tick"/>`;

function svg(flow) {
  const n = flow.stations.length, total = flow.moves.length * STEP + END;
  const x = (i) => (W / n) * (i + 0.5);
  const pct = (t) => `${+((t / total) * 100).toFixed(2)}%`;
  const css = [], body = [];
  // 見えている間だけ opacity を 1 にする。前後を 0.01 秒ずらして、ぱっと切り替える
  const show = (from, to, a = "", b = a) => {
    const end = to >= total ? `100%{opacity:1;${b}}` : `${pct(to)}{opacity:1;${b}}${pct(to + 0.01)},100%{opacity:0;${b}}`;
    return `${from <= 0 ? "" : `0%,${pct(from - 0.01)}{opacity:0;${a}}`}${pct(Math.max(from, 0))}{opacity:1;${a}}${end}`;
  };
  flow.stations.forEach((s, i) => {
    body.push(`<g transform="translate(${x(i) - 26} 96)"><g transform="scale(2.1667)">${icon(s.icon)}</g></g><text x="${x(i)}" y="170" class="name">${esc(s.label)}</text>`);
  });
  flow.moves.forEach((m, k) => {
    const t = k * STEP, end = k === flow.moves.length - 1 ? total : t + STEP, w = widthOf(m.item, 14) + 24;
    const pos = (i) => `transform:translate(${x(i)}px,64px)`;
    // 物: 着いたら、次の場面まで止まっている
    const stop = `${pct(t + RIDE)}{opacity:1;${pos(m.to)}}`;
    css.push(`@keyframes i${k}{${show(t, end, pos(m.from), pos(m.to)).replace(/(?=\d[\d.]*%\{opacity:1;[^}]*\}(?:[\d.]+%,100%\{opacity:0;[^}]*\})?$)/, stop)}}.i${k}{animation-name:i${k};${pos(m.to)}}`);
    css.push(`@keyframes c${k}{${show(t, end)}}.c${k}{animation-name:c${k}}`);
    body.push(`<g class="a i${k}"><rect x="${-w / 2}" y="-14" width="${w}" height="28" rx="14" class="${m.mark === "no" ? "item bad" : "item"}"/><text y="5" class="${m.mark === "no" ? "on badt" : "on"}">${esc(m.item)}</text></g>`);
    body.push(`<text x="${W / 2}" y="216" class="a cap c${k}">${k + 1}. ${esc(m.text)}</text>`);
  });
  // 駅の印: 着いてから、同じ駅に次のものが着くまで
  flow.moves.forEach((m, k) => {
    if (!m.mark) return;
    const next = flow.moves.findIndex((o, j) => j > k && o.to === m.to);
    const until = next < 0 ? total : next * STEP + RIDE;
    css.push(`@keyframes m${k}{${show(k * STEP + RIDE, until)}}.m${k}{animation-name:m${k}}`);
    body.push(`<g transform="translate(${x(m.to) + 24} 146)"><g class="a m${k}${marksAt(flow, flow.moves.length)[m.to] === m.mark && next < 0 ? " last" : ""}">${mark(m.mark)}</g></g>`);
  });
  const last = flow.moves.length - 1;
  return `<svg xmlns="http://www.w3.org/2000/svg" viewBox="0 0 ${W} 240" width="${W}" height="240" role="img" aria-labelledby="t d">
<title id="t">${esc(flow.title)}</title><desc id="d">${esc(flow.moves.map((m, i) => `${i + 1}. ${m.text}`).join("。"))}</desc>
<style>
svg{--bg:#fff;--line:#d5dae1;--ink:#16191f;--sub:#414b57}
@media (prefers-color-scheme:dark){svg{--bg:#171d25;--line:#3a4757;--ink:#e6eaee;--sub:#b1bac4}}
text{font-family:system-ui,-apple-system,"Hiragino Sans","Noto Sans JP","Yu Gothic UI",sans-serif;text-anchor:middle;fill:var(--ink)}
.title{font-size:16px;font-weight:700;text-anchor:start}.name{font-size:13px;fill:var(--sub)}.cap{font-size:15px}.on{font-size:14px;font-weight:600;fill:#16191f}.badt{fill:#c62828}
.frame{fill:var(--bg);stroke:var(--line)}.road{stroke:var(--line);stroke-width:3;stroke-dasharray:1 8;stroke-linecap:round}
.box{fill:var(--bg);stroke:var(--line)}.line{fill:none;stroke:var(--sub);stroke-width:1.4}
.item{fill:#f59a3c}.bad{fill:#fff;stroke:#c62828;stroke-width:1.5}.bg{fill:var(--bg)}.ok{fill:#1a7f37}.no{fill:#c62828}.tick{fill:none;stroke:#fff;stroke-width:2}
.a{opacity:0;animation:${total}s infinite both cubic-bezier(.45,0,.3,1)}
${css.join("\n")}
@media (prefers-reduced-motion:reduce){.a{animation:none}.i${last},.c${last},.last{opacity:1}}
</style>
<rect x=".5" y=".5" width="${W - 1}" height="239" rx="12" class="frame"/>
<text x="20" y="30" class="title">${esc(flow.title)}</text>
<path d="M${x(0)} 122H${x(n - 1)}" class="road"/>
${body.join("\n")}
</svg>
`;
}

for (const [name, flow] of Object.entries(flows)) {
  const out = svg(flow);
  writeFileSync(at(`../images/flow-${kebab(name)}.svg`), out);
  console.log(`flow-${kebab(name)}.svg`, `${(out.length / 1024).toFixed(1)} KB`);
}
