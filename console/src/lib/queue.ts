// キューのフォーム（純粋な関数）。決まりは backend の domain/service/queue.go と同じ

export type QueueForm = {
  name: string;
  visibilitySeconds: string;
  maxReceives: string;
  retentionDays: string;
  /** 呼ぶ関数。空なら、つないだ関数・Web アプリが自分で取り出す */
  function: string;
  path: string;
  concurrency: string;
  sources: { bucket: string; prefix: string; suffix: string; events: string[] }[];
};

export const MAX_SOURCES = 10;

export function emptyQueueForm(): QueueForm {
  return { name: "", visibilitySeconds: "60", maxReceives: "5", retentionDays: "4", function: "", path: "/", concurrency: "1", sources: [] };
}

type Spec = {
  name: string;
  visibilitySeconds: number;
  maxReceives: number;
  retentionDays: number;
  trigger?: { function: string; path: string; concurrency: number };
  sources: readonly { bucket: string; prefix: string; suffix: string; events: readonly string[] }[];
};

export function queueFormOf(s: Spec): QueueForm {
  return {
    name: s.name,
    visibilitySeconds: String(s.visibilitySeconds),
    maxReceives: String(s.maxReceives),
    retentionDays: String(s.retentionDays),
    function: s.trigger?.function ?? "",
    path: s.trigger?.path ?? "/",
    concurrency: String(s.trigger?.concurrency ?? 1),
    sources: s.sources.map((x) => ({ bucket: x.bucket, prefix: x.prefix, suffix: x.suffix, events: [...x.events] })),
  };
}

export function queueSpecOf(f: QueueForm) {
  return {
    name: f.name.trim(),
    visibilitySeconds: Number(f.visibilitySeconds) || 0,
    maxReceives: Number(f.maxReceives) || 0,
    retentionDays: Number(f.retentionDays) || 0,
    trigger: f.function === "" ? undefined : { function: f.function, path: f.path.trim() || "/", concurrency: Number(f.concurrency) || 1 },
    sources: f.sources,
  };
}

export type QueueErrors = Partial<Record<keyof QueueForm, string>>;

const between = (v: string, min: number, max: number) => /^\d+$/.test(v.trim()) && Number(v) >= min && Number(v) <= max;

export function queueFormErrors(f: QueueForm): QueueErrors {
  const e: QueueErrors = {};
  if (!/^[a-z]([a-z0-9-]{0,38}[a-z0-9])?$/.test(f.name.trim())) e.name = "英小文字で始め、英小文字・数字・ハイフンで 40 文字まで";
  const maxWait = f.function === "" ? 3600 : 120;
  if (!between(f.visibilitySeconds, 1, maxWait)) e.visibilitySeconds = `1〜${maxWait} 秒`;
  if (!between(f.maxReceives, 1, 20)) e.maxReceives = "1〜20 回";
  if (!between(f.retentionDays, 1, 14)) e.retentionDays = "1〜14 日";
  if (f.function !== "") {
    const p = f.path.trim();
    if (!/^(\/[A-Za-z0-9._~/-]*)?$/.test(p) || p.includes("//") || p.includes("..")) e.path = "パスは / で始め、英数字と . _ ~ - / にしてください";
    if (!between(f.concurrency, 1, 10)) e.concurrency = "1〜10";
  }
  if (f.sources.some((s) => s.bucket === "")) e.sources = "バケットを選んでください";
  else if (f.sources.some((s) => s.events.length === 0)) e.sources = "「置いた」か「消した」を 1 つ以上選んでください";
  else if (f.sources.length > MAX_SOURCES) e.sources = `バケットは ${MAX_SOURCES} 個までです`;
  return e;
}

/** バケット → キュー → 関数 と進み、その関数が同じバケットにつながっていると、自分が置いたファイルでまた呼ばれうる */
export function loopBuckets(f: QueueForm, functionBuckets: readonly string[]): string[] {
  return [...new Set(f.sources.map((s) => s.bucket))].filter((b) => b !== "" && functionBuckets.includes(b));
}
