import type { ServiceId } from "@/lib/nav";

// ガイドの動く絵のデータ。駅（サービス）を並べ、そのあいだを物が 1 歩ずつ動く。
// 絵の部品は components/Flow.tsx。ここは「何が、どこから、どこへ」だけを書く

export type Station = { icon: ServiceId | "user" | "github" | "clock"; label: string };
/** from === to は、その場で何かが起きること。mark は着いたときの印（できた・断られた） */
export type Move = { from: number; to: number; item: string; text: string; mark?: "ok" | "no" };
export type Flow = { title: string; stations: Station[]; moves: Move[] };

const user: Station = { icon: "user", label: "利用者" };
const fn: Station = { icon: "functions", label: "関数" };

export const flows = {
  request: {
    title: "リクエストが関数に届くまで",
    stations: [user, { icon: "cdn", label: "CDN" }, { icon: "apis", label: "API Gateway" }, fn, { icon: "rds", label: "RDS" }],
    moves: [
      { from: 0, to: 1, item: "GET /", text: "近くの Cloudflare が受け取ります。キャッシュがあれば、ここで返して終わりです" },
      { from: 1, to: 2, item: "GET /", text: "なければ、API Gateway がパスを見て、渡す関数を決めます" },
      { from: 2, to: 3, item: "GET /", text: "関数が 0 台なら、ここで 1 台起こしてから渡します", mark: "ok" },
      { from: 3, to: 4, item: "SQL", text: "関数は、許されたデータベースにだけ届きます" },
      { from: 4, to: 0, item: "200 OK", text: "来た道を戻って、利用者に返ります", mark: "ok" },
    ],
  },
  staticSite: {
    title: "バケットのファイルが届くまで",
    stations: [user, { icon: "cdn", label: "CDN" }, { icon: "storage", label: "バケット" }],
    moves: [
      { from: 0, to: 1, item: "GET", text: "はじめての人が開きます。キャッシュはまだありません" },
      { from: 1, to: 2, item: "GET", text: "CDN が、バケットまで取りに行きます" },
      { from: 2, to: 1, item: "index.html", text: "CDN が、写しを手元に残します" },
      { from: 1, to: 0, item: "index.html", text: "利用者に返します", mark: "ok" },
      { from: 0, to: 1, item: "GET", text: "次の人からは…" },
      { from: 1, to: 0, item: "index.html", text: "CDN がすぐに返します。バケットは何もしません", mark: "ok" },
    ],
  },
  webApp: {
    title: "push してから公開されるまで",
    stations: [{ icon: "github", label: "GitHub" }, { icon: "webapps", label: "Web Apps" }, { icon: "storage", label: "置き場" }, { icon: "cdn", label: "CDN" }, user],
    moves: [
      { from: 0, to: 1, item: "push", text: "新しいコミットを、30 秒ごとの見回りで見つけます" },
      { from: 1, to: 1, item: "ビルド", text: "その場だけのコンテナで、npm run build などを動かします" },
      { from: 1, to: 2, item: "dist", text: "できたファイルを、コミットごとの場所に置きます" },
      { from: 2, to: 3, item: "切り替え", text: "全部そろってから、見せる版を一度に切り替えます", mark: "ok" },
      { from: 3, to: 4, item: "新しい版", text: "ビルドに失敗したときは切り替えないので、前の版が出続けます" },
    ],
  },
  queue: {
    title: "ファイルを置いてから、関数がつながるまで",
    stations: [{ icon: "storage", label: "バケット" }, { icon: "queues", label: "uploads" }, { ...fn, label: "縮小の関数" }, { icon: "queues", label: "results" }, { ...fn, label: "知らせる関数" }],
    moves: [
      { from: 0, to: 1, item: "a.png", text: "ファイルを置くと、知らせがキューに入ります。置いた側は、もう待ちません" },
      { from: 1, to: 2, item: "a.png", text: "キューが関数を呼びます。今回は失敗しました", mark: "no" },
      { from: 2, to: 1, item: "a.png", text: "メッセージは消えずに残り、少し待ちます" },
      { from: 1, to: 2, item: "a.png", text: "もう一度呼んで、今度はできました", mark: "ok" },
      { from: 2, to: 3, item: "できた", text: "結果を、次のキューに入れます" },
      { from: 3, to: 4, item: "できた", text: "次の関数が受け取ります", mark: "ok" },
    ],
  },
  role: {
    title: "鍵を渡さずに、テーブルを使う",
    stations: [fn, { icon: "roles", label: "IAM" }, { icon: "tables", label: "orders" }, { icon: "storage", label: "photos" }],
    moves: [
      { from: 0, to: 1, item: "名札", text: "関数は、自分がだれかを示す名札（短い期限のトークン）だけを持っています" },
      { from: 1, to: 0, item: "1 時間の鍵", text: "ロールの鍵に替えてもらいます。SDK が自分でします" },
      { from: 0, to: 2, item: "PutItem", text: "orders は許可があるので、書けます", mark: "ok" },
      { from: 0, to: 3, item: "GetObject", text: "photos は許可に書いていないので、断られます", mark: "no" },
    ],
  },
  rdsIam: {
    title: "パスワードなしで、データベースにつなぐ",
    stations: [fn, { icon: "roles", label: "入口（IAM 認証）" }, { icon: "rds", label: "RDS" }],
    moves: [
      { from: 0, to: 0, item: "署名", text: "SDK が、15 分だけ使えるトークンを作ります" },
      { from: 0, to: 1, item: "トークン", text: "それをパスワードの代わりに渡します。ロールの許可を確かめます", mark: "ok" },
      { from: 1, to: 2, item: "接続", text: "通ったら、そのデータベースにつなぎます。関数は、本当のパスワードを知りません", mark: "ok" },
    ],
  },
  logs: {
    title: "出力が、ログになってファイルに残るまで",
    stations: [fn, { icon: "logs", label: "Logs" }, { icon: "streams", label: "Firehose" }, { icon: "storage", label: "バケット" }],
    moves: [
      { from: 0, to: 1, item: "console.log", text: "標準出力に書くだけで、集まります" },
      { from: 1, to: 1, item: "14 日", text: "画面でさがせます。14 日たつと消えます" },
      { from: 1, to: 2, item: "1 行", text: "残しておきたいログは、Firehose に流します" },
      { from: 2, to: 2, item: "たまる", text: "5 分たつか 5 MiB たまるまで、ためておきます" },
      { from: 2, to: 3, item: "1 つの .gz", text: "まとめて、1 つのファイルで置きます", mark: "ok" },
    ],
  },
  schedule: {
    title: "毎朝 9 時に、集計を動かす",
    stations: [{ icon: "clock", label: "9:00" }, { icon: "schedules", label: "Scheduler" }, { ...fn, label: "集計の関数" }, { icon: "storage", label: "バケット" }],
    moves: [
      { from: 0, to: 1, item: "9:00", text: "決めた時刻になりました" },
      { from: 1, to: 2, item: "POST", text: "0 台の関数を起こして呼びます。今回は失敗しました", mark: "no" },
      { from: 1, to: 2, item: "POST", text: "間をあけて、もう一度呼びます", mark: "ok" },
      { from: 2, to: 3, item: "report.csv", text: "結果を置いたら、関数はまた 0 台に戻ります", mark: "ok" },
    ],
  },
  cognito: {
    title: "ログインしてから、API を呼ぶまで",
    stations: [user, { icon: "userpools", label: "Cognito" }, { icon: "apis", label: "API Gateway" }, fn],
    moves: [
      { from: 0, to: 2, item: "GET /api", text: "トークンなしで呼ぶと、関数に届く前に 401 で断られます", mark: "no" },
      { from: 0, to: 1, item: "ログイン", text: "用意してある画面で、メールアドレスとパスワードを入れます", mark: "ok" },
      { from: 1, to: 0, item: "トークン", text: "1 時間使えるトークンをもらって、アプリに戻ります" },
      { from: 0, to: 2, item: "トークン", text: "今度は付けて呼びます。API Gateway が署名を確かめます", mark: "ok" },
      { from: 2, to: 3, item: "だれか", text: "関数には、だれなのかだけが届きます。トークンを読む処理は要りません", mark: "ok" },
    ],
  },
  snapshot: {
    title: "間違えて消しても、戻せる",
    stations: [{ icon: "rds", label: "main" }, { icon: "storage", label: "スナップショット" }, { icon: "rds", label: "main-copy" }, fn],
    moves: [
      { from: 0, to: 1, item: "3:00 の中身", text: "毎日 3 時に、その時の中身を取っておきます", mark: "ok" },
      { from: 0, to: 0, item: "DELETE", text: "昼に、大事な行を消してしまいました", mark: "no" },
      { from: 1, to: 2, item: "3:00 の中身", text: "新しいデータベースに戻します。今のものは上書きしません", mark: "ok" },
      { from: 3, to: 2, item: "つなぐ", text: "中を確かめてから、関数のつなぎ先を変えます", mark: "ok" },
    ],
  },
} satisfies Record<string, Flow>;

export type FlowName = keyof typeof flows;

/** i 歩目が終わったあと、駅に付いている印。同じ駅に 2 回着いたら、あとのほう */
export function marksAt(flow: Flow, step: number): ("ok" | "no" | undefined)[] {
  const marks: ("ok" | "no" | undefined)[] = flow.stations.map(() => undefined);
  flow.moves.slice(0, step).forEach((m) => (marks[m.to] = m.mark));
  return marks;
}
