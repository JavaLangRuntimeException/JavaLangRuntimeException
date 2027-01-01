// 外形監視と Datadog の通知を、予約のメールと同じ SES（FROM_EMAIL）から NOTIFY_EMAIL に送る。
// DISCORD_WEBHOOK_ALERT_URL（secret）があれば、同じ内容を Discord にも送る。
// kind（Mac の OrbStack）の外で動くので、クラスターごと落ちても知らせられる
import { AwsClient } from "aws4fetch";

const TIMEOUT_MS = 10_000;

export default {
  async scheduled(_event, env, ctx) {
    ctx.waitUntil(checkAll(env));
  },
  async fetch(req, env) {
    const url = new URL(req.url);
    if (req.method === "POST" && url.pathname === "/datadog") return datadog(req, env, url.searchParams.get("to"));
    return new Response("not found", { status: 404 });
  },
};

// 1 つの URL を見る。5xx・つながらない・時間切れを失敗とする
export async function probe(target, fetcher = fetch) {
  try {
    const res = await fetcher(target, { redirect: "manual", signal: AbortSignal.timeout(TIMEOUT_MS), cf: { cacheTtl: 0 } });
    return res.status < 500 ? { ok: true, detail: `HTTP ${res.status}` } : { ok: false, detail: `HTTP ${res.status}` };
  } catch (e) {
    return { ok: false, detail: e?.name === "TimeoutError" ? `${TIMEOUT_MS / 1000} 秒で返らない` : String(e?.message || e) };
  }
}

// 前の状態と今回の結果から、次の状態と送るメール（なければ null）を決める。
// 状態 { down: bool, fails: 数, since: ISO } は変わったときだけ保存する（writes を減らすため null なら保存しない）
export function next(prev, result, threshold, now) {
  const s = prev || { down: false, fails: 0, since: now };
  if (result.ok) {
    if (s.down) return { state: { down: false, fails: 0, since: now }, mail: "recovered" };
    return { state: s.fails ? { down: false, fails: 0, since: s.since } : null, mail: null };
  }
  if (s.down) return { state: null, mail: null };
  const fails = s.fails + 1;
  const since = s.fails ? s.since : now;
  if (fails >= threshold) return { state: { down: true, fails, since }, mail: "down" };
  return { state: { down: false, fails, since }, mail: null };
}

async function checkAll(env) {
  const threshold = Number(env.FAIL_THRESHOLD || 2);
  const now = new Date().toISOString();
  for (const target of env.TARGETS.split(",").map((t) => t.trim()).filter(Boolean)) {
    // 1 つの失敗（SES のエラーなど）で、ほかの URL を見るのを止めない
    await checkOne(env, target, threshold, now).catch((e) => console.error(target, e));
  }
}

async function checkOne(env, target, threshold, now) {
  {
    const result = await probe(target);
    const key = `target:${target}`;
    const prev = await env.STATE.get(key, "json");
    const { state, mail } = next(prev, result, threshold, now);
    if (mail === "down") {
      await notify(env, `【taramanji】${host(target)} が落ちています`,
        `${target} に ${state.fails} 分続けてつながりません（${result.detail}）。\n落ち始め: ${jst(state.since)}\n\n` +
        `確認: kubectl get pods -A / OrbStack のメモリ / cloudflared\n手順: deploy/k8s/README.md`);
    } else if (mail === "recovered") {
      await notify(env, `【taramanji】${host(target)} が戻りました`,
        `${target} が応答しています（${result.detail}）。\n落ちていた時間: ${jst(prev.since)} 〜 ${jst(now)}`);
    }
    // どこにも送れなかったときは状態を進めない（次の分にもう一度送る）
    if (state) await env.STATE.put(key, JSON.stringify(state));
  }
}

// Datadog の webhook（本文はモニターの $EVENT_TITLE と $EVENT_MSG などを JSON にしたもの）。
// ?to=mail / ?to=discord が付いていれば、その送り先だけに送る（taramanji cloud のアプリごとの通知先）。なければ両方
async function datadog(req, env, to) {
  if (!env.WEBHOOK_TOKEN || req.headers.get("X-Webhook-Token") !== env.WEBHOOK_TOKEN) {
    return new Response("forbidden", { status: 403 });
  }
  const body = await req.json().catch(() => ({}));
  const title = String(body.title || "Datadog のアラート").slice(0, 200);
  const text = [body.message, body.link && `[Datadog で開く](${body.link})`].filter(Boolean).join("\n\n");
  if (to && !CHANNELS.includes(to)) return new Response("unknown channel", { status: 400 });
  await notify(env, `【taramanji】${title}`, text || title, undefined, to);
  return new Response("ok");
}

const CHANNELS = ["mail", "discord"];

// Datadog の $EVENT_MSG は %%% で囲んだ Markdown で、末尾に「- - -」と [[Monitor Status](url)] · [[Edit Monitor](url)] … が付く。
// メール（text/plain）と Discord ではそのままだと崩れる（「- - -」は Discord では箇条書きになる）ので、送り先ごとに直す
const HR = "────────────";
const lines = (md, f) => md.split(/\r?\n/).filter((l) => l.trim() !== "%%%").map(f).join("\n").trim();
const isHr = (l) => /^\s*([-*_]\s*){3,}$/.test(l);

// メール用: リンクは「文字: URL」、太字の ** は外す
export function plainText(md) {
  return lines(md, (l) => isHr(l) ? HR : l
    .replace(/\[!\[([^\]]*)\]\([^)]*\)\]\(([^)]+)\)/g, "$1: $2")
    .replace(/\[\[([^\]]+)\]\(([^)]+)\)\]/g, "$1: $2")
    .replace(/\[([^\]]+)\]\(([^)]+)\)/g, "$1: $2")
    .replace(/\*\*(.+?)\*\*/g, "$1"));
}

// Discord 用: 画像はリンクにし、リンクは <url> でプレビューを出さない
export function discordText(md) {
  return lines(md, (l) => isHr(l) ? HR : l
    .replace(/\[!\[([^\]]*)\]\([^)]*\)\]\(([^)]+)\)/g, "[$1](<$2>)")
    .replace(/\[\[([^\]]+)\]\(([^)]+)\)\]/g, "[$1](<$2>)")
    .replace(/\[([^\]]+)\]\((?!<)([^)]+)\)/g, "[$1](<$2>)"));
}

// メールと Discord に送る。どちらかに届けば成功とする（失敗した側のために送り直すと、届いた側に同じ通知が重なる）。
// only（"mail" / "discord"）があれば、その送り先だけに送る
export async function notify(env, subject, text, senders = { mail: sendMail, discord: sendDiscord }, only = null) {
  let channels = [["mail", senders.mail, plainText]];
  if (env.DISCORD_WEBHOOK_ALERT_URL) channels.push(["discord", senders.discord, discordText]);
  if (only) channels = channels.filter(([name]) => name === only);
  if (channels.length === 0) throw new Error(`${only} の送り先が設定されていない`);
  const results = await Promise.allSettled(channels.map(([, send, format]) => send(env, subject, format(text))));
  const failed = results.flatMap((r, i) => (r.status === "rejected" ? [`${channels[i][0]}: ${r.reason?.message || r.reason}`] : []));
  if (failed.length === channels.length) throw new Error(failed.join(" / "));
  for (const f of failed) console.error(f);
}

const DISCORD_PREFIX = "https://discord.com/api/webhooks/";
const DISCORD_MAX = 2000;

// Discord の 1 メッセージ（2,000 文字まで）。先頭で mentionUserId の人だけを呼び出す。
// 本文に @everyone などがあっても、ほかの誰も呼び出さない
export function discordMessage(subject, text, mentionUserId) {
  const id = /^\d+$/.test(mentionUserId || "") ? mentionUserId : "";
  const content = `${id ? `<@${id}> ` : ""}**${subject}**\n${text}`;
  return {
    content: content.length > DISCORD_MAX ? `${content.slice(0, DISCORD_MAX - 1)}…` : content,
    allowed_mentions: { parse: [], users: id ? [id] : [] },
  };
}

async function sendDiscord(env, subject, text) {
  // URL にトークンが入っているので、エラーにも URL は出さない
  if (!env.DISCORD_WEBHOOK_ALERT_URL.startsWith(DISCORD_PREFIX)) throw new Error("DISCORD_WEBHOOK_ALERT_URL が Discord の Webhook ではない");
  const res = await fetch(env.DISCORD_WEBHOOK_ALERT_URL, {
    method: "POST", headers: { "Content-Type": "application/json" }, body: JSON.stringify(discordMessage(subject, text, env.DISCORD_MENTION_USER_ID)),
  });
  if (!res.ok) throw new Error(`Discord ${res.status}: ${(await res.text()).slice(0, 300)}`);
}

// SES の SendRawEmail（notification サービスと同じ API・同じ権限）で送る
export function rawMessage(from, to, subject, text) {
  const b64 = (s) => btoa(String.fromCharCode(...new TextEncoder().encode(s)));
  const body = b64(text).replace(/.{76}/g, "$&\r\n");
  return [
    `From: ${from}`,
    `To: ${to}`,
    `Subject: =?UTF-8?B?${b64(subject)}?=`,
    "MIME-Version: 1.0",
    "Content-Type: text/plain; charset=UTF-8",
    "Content-Transfer-Encoding: base64",
    "",
    body,
    "",
  ].join("\r\n");
}

async function sendMail(env, subject, text) {
  const aws = new AwsClient({
    accessKeyId: env.AWS_ACCESS_KEY_ID, secretAccessKey: env.AWS_SECRET_ACCESS_KEY,
    service: "ses", region: env.AWS_REGION,
  });
  const raw = rawMessage(env.FROM_EMAIL, env.NOTIFY_EMAIL, subject, text);
  const form = new URLSearchParams({
    Action: "SendRawEmail", Version: "2010-12-01", Source: env.FROM_EMAIL,
    "Destinations.member.1": env.NOTIFY_EMAIL,
    "RawMessage.Data": btoa(String.fromCharCode(...new TextEncoder().encode(raw))),
  });
  // aws4fetch は URLSearchParams を署名できない（文字列・バイト列だけ）。toString() しないと Worker が 500 になる
  const res = await aws.fetch(`https://email.${env.AWS_REGION}.amazonaws.com/`, {
    method: "POST", body: form.toString(), headers: { "Content-Type": "application/x-www-form-urlencoded" },
  });
  if (!res.ok) throw new Error(`SES ${res.status}: ${(await res.text()).slice(0, 300)}`);
}

const host = (u) => new URL(u).host;
const jst = (iso) => new Date(iso).toLocaleString("ja-JP", { timeZone: "Asia/Tokyo" });
