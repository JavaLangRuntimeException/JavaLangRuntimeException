// 定義が CRD 1 つのリソース（配信ストリーム・スケジュール・ユーザープール・スナップショットの決まり）の形と、フォーム。
// 決まりの正は API（backend/internal/cloud/domain/service）。ここは入力の助けだけ

export type ResourceKind = "streams" | "schedules" | "userpools" | "snapshots";

export type StreamSpec = { bucket: string; prefix: string; bufferSeconds: number; bufferMiB: number; gzip: boolean; logGroup: string };
export type ScheduleSpec = { expression: string; timeZone: string; function: string; path: string; queue: string; input: string; maxRetries: number; paused: boolean };
export type PoolClient = { id: string; callbackUrls: string[]; logoutUrls: string[] };
export type UserPoolSpec = { selfSignUp: boolean; passwordMinLength: number; accessMinutes: number; refreshDays: number; groups: string[]; clients: PoolClient[] };
export type SnapshotSpec = { hour: number; retentionDays: number };

// API は空の項目を省くので、読むときに埋める
export const emptyStream: StreamSpec = { bucket: "", prefix: "", bufferSeconds: 300, bufferMiB: 5, gzip: true, logGroup: "" };
export const emptySchedule: ScheduleSpec = { expression: "cron(0 9 * * ? *)", timeZone: "Asia/Tokyo", function: "", path: "/", queue: "", input: "", maxRetries: 3, paused: false };
export const emptyPool: UserPoolSpec = { selfSignUp: true, passwordMinLength: 10, accessMinutes: 60, refreshDays: 30, groups: [], clients: [] };
export const emptySnapshot: SnapshotSpec = { hour: 3, retentionDays: 7 };

/** 1 行に 1 つの入力を並びにする */
export function linesOf(text: string): string[] {
  return [...new Set(text.split(/[\n,]/).map((v) => v.trim()).filter((v) => v !== ""))];
}

// ---- スケジュールの「いつ」。よく使うものは選ぶだけにし、ほかは式を書く ----

export type When =
  | { mode: "every"; count: number; unit: "minutes" | "hours" | "days" }
  | { mode: "daily"; time: string }
  | { mode: "weekly"; day: string; time: string }
  | { mode: "custom"; expression: string };

export const weekdays = [
  { id: "MON", label: "月" },
  { id: "TUE", label: "火" },
  { id: "WED", label: "水" },
  { id: "THU", label: "木" },
  { id: "FRI", label: "金" },
  { id: "SAT", label: "土" },
  { id: "SUN", label: "日" },
] as const;

export const everyUnits = [
  { id: "minutes", label: "分" },
  { id: "hours", label: "時間" },
  { id: "days", label: "日" },
] as const;

const pad = (v: string) => v.padStart(2, "0");

export function whenOf(expression: string): When {
  const e = expression.trim();
  const rate = /^rate\((\d+) (minute|hour|day)s?\)$/.exec(e);
  if (rate) return { mode: "every", count: Number(rate[1]), unit: `${rate[2]}s` as "minutes" };
  const daily = /^cron\((\d{1,2}) (\d{1,2}) \* \* \? \*\)$/.exec(e);
  if (daily) return { mode: "daily", time: `${pad(daily[2]!)}:${pad(daily[1]!)}` };
  const weekly = /^cron\((\d{1,2}) (\d{1,2}) \? \* ([A-Z]{3}) \*\)$/.exec(e);
  if (weekly) return { mode: "weekly", day: weekly[3]!, time: `${pad(weekly[2]!)}:${pad(weekly[1]!)}` };
  return { mode: "custom", expression: e };
}

export function expressionOf(w: When): string {
  if (w.mode === "every") return `rate(${w.count} ${w.unit})`;
  if (w.mode === "custom") return w.expression.trim();
  const [h = "0", m = "0"] = w.time.split(":");
  const at = `${Number(m)} ${Number(h)}`;
  return w.mode === "daily" ? `cron(${at} * * ? *)` : `cron(${at} ? * ${w.day} *)`;
}

/** 一覧に出す「いつ」 */
export function whenText(expression: string): string {
  const w = whenOf(expression);
  if (w.mode === "every") return `${w.count} ${everyUnits.find((u) => u.id === w.unit)?.label}ごと`;
  if (w.mode === "daily") return `毎日 ${w.time}`;
  if (w.mode === "weekly") return `毎週${weekdays.find((d) => d.id === w.day)?.label ?? w.day}曜 ${w.time}`;
  return w.expression;
}

// ---- ログ ----

export type LogEntry = { id: number; group: string; stream: string; atMs: number; message: string };

/** JSON の 1 行は、開いたときに読みやすく並べる */
export function prettyLog(message: string): string {
  const t = message.trim();
  if (!t.startsWith("{") && !t.startsWith("[")) return message;
  try {
    return JSON.stringify(JSON.parse(t), null, 2);
  } catch {
    return message;
  }
}
