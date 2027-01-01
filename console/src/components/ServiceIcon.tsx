import type { ReactNode } from "react";
import type { ServiceId } from "@/lib/nav";

// サービスのアイコン。色の付いた角丸の四角に、白い線画を 1 つ置く（分類ごとに色を決める）。
// 線は全部同じ太さ・同じ端の形にして、手で引いた図面のようにそろえる。グラデーションや飾りは使わない。
// 色は分類を示すだけで、状態は示さない（ライト / ダークで同じ色を使う）

type Glyph = { color: string; paths: ReactNode };

const orange = "#d45b07"; // コンピューティング
const purple = "#7b3fe4"; // ネットワーキング
const green = "#3f8624"; // ストレージ
const blue = "#2e5fd0"; // データベース
const red = "#c7262c"; // セキュリティ
const pink = "#c7305f"; // 管理
const navy = "#232f3e";

const glyphs: Record<ServiceId, Glyph> = {
  // ホーム: 家
  home: { color: navy, paths: <path d="M5 11.5 12 5l7 6.5M7 10v8.5h10V10M10.5 18.5V14h3v4.5" /> },
  // 関数: 入力 → 処理（箱）→ 出力。来たときだけ動く「1 つの処理」
  functions: {
    color: orange,
    paths: (
      <>
        <rect x="8.5" y="7" width="7" height="10" />
        <path d="M3.5 12h5M15.5 12h5M18 9.5l2.5 2.5-2.5 2.5M11 10l2 2-2 2" />
      </>
    ),
  },
  // API Gateway: 門（2 本の柱）を、矢印が通り抜ける
  apis: {
    color: purple,
    paths: <path d="M8 5v14M16 5v14M5.5 5h5M13.5 5h5M5.5 19h5M13.5 19h5M3 12h18M18.5 9.5 21 12l-2.5 2.5" />,
  },
  // CDN: 地球（中心）から、端の点に配る
  cdn: {
    color: purple,
    paths: (
      <>
        <circle cx="12" cy="12" r="5" />
        <path d="M7 12h10M12 7c-2.4 2.8-2.4 7.2 0 10M12 7c2.4 2.8 2.4 7.2 0 10M12 3.5V7M12 17v3.5M3.5 12H7M17 12h3.5" />
      </>
    ),
  },
  // Web アプリ: ブラウザの窓に、枝分かれ（git のブランチ）
  webapps: {
    color: purple,
    paths: <path d="M4 5h16v14H4zM4 8.5h16M9 11.5v4.5M9 14.5h3.5L15 12" />,
  },
  // サブドメイン: 道しるべ（名前から、向き先へ）
  domains: {
    color: purple,
    paths: <path d="M12 4v16M8.5 20h7M6 6h10l2.5 2.25L16 10.5H6zM18 12.5H8.5L6.5 14.5l2 2H18z" />,
  },
  // キュー: 並んだメッセージが、順番に出ていく
  queues: {
    color: pink,
    paths: <path d="M4 8h3.5v8H4zM9.5 8H13v8H9.5zM15 12h5.5M18 9.5l2.5 2.5-2.5 2.5" />,
  },
  // ストレージ: バケツ
  storage: {
    color: green,
    paths: (
      <>
        <ellipse cx="12" cy="7" rx="7" ry="2.5" />
        <path d="M5 7l1.8 11c.2 1.2 2.5 2 5.2 2s5-.8 5.2-2L19 7M5.7 11.5c1.3 1 3.6 1.5 6.3 1.5s5-.5 6.3-1.5" />
      </>
    ),
  },
  // データベース: 円筒（3 段）
  rds: {
    color: blue,
    paths: (
      <>
        <ellipse cx="12" cy="6.5" rx="6.5" ry="2.5" />
        <path d="M5.5 6.5v11c0 1.4 2.9 2.5 6.5 2.5s6.5-1.1 6.5-2.5v-11M5.5 12c0 1.4 2.9 2.5 6.5 2.5s6.5-1.1 6.5-2.5" />
      </>
    ),
  },
  // ElastiCache: 稲妻（速い）の入った器
  elasticache: {
    color: blue,
    paths: <path d="M5 5h14v14H5zM13 7.5l-4 5h6l-4 5" />,
  },
  // DynamoDB: 表から、キーで 1 行を引く
  tables: {
    color: blue,
    paths: <path d="M4.5 5h10v14h-10zM4.5 9.5h10M4.5 14h10M8 5v14M14.5 11.8h6M18 9.5l2.5 2.3-2.5 2.3" />,
  },
  // ロール: 名札（人の形と、許可の印）
  roles: {
    color: red,
    paths: (
      <>
        <circle cx="10" cy="8.5" r="3" />
        <path d="M4.5 19c0-3.5 2.4-5.5 5.5-5.5 1.2 0 2.3.3 3.2.9M14 17.5l2 2 4-4.5" />
      </>
    ),
  },
  // ユーザープール: 何人かの利用者
  userpools: {
    color: red,
    paths: (
      <>
        <circle cx="9" cy="9" r="2.8" />
        <path d="M4 18.5c0-3.2 2.1-5 5-5s5 1.8 5 5M14.5 6.6a2.8 2.8 0 0 1 0 4.8M16.5 13.9c2 .6 3.5 2.1 3.5 4.6" />
      </>
    ),
  },
  // スケジュール: 時計
  schedules: {
    color: pink,
    paths: (
      <>
        <circle cx="12" cy="12" r="7.5" />
        <path d="M12 7.5V12l3.2 2.2" />
      </>
    ),
  },
  // 配信ストリーム: 流れてきたものが、じょうごで 1 つのファイルになる
  streams: {
    color: purple,
    paths: <path d="M5 4.5h14l-5 6v3h-4v-3zM12 13.5v2M8.5 15.5h7v4h-7z" />,
  },
  // ログ: 行の並びと、虫めがね
  logs: {
    color: pink,
    paths: (
      <>
        <path d="M4.5 6h15M4.5 10h7M4.5 14h5M4.5 18h5M17.6 16.6l2.4 2.4" />
        <circle cx="15.2" cy="14.2" r="3.2" />
      </>
    ),
  },
  // シークレット: 錠前（鍵穴つき）
  secrets: {
    color: red,
    paths: (
      <>
        <rect x="6" y="10.5" width="12" height="9" />
        <path d="M8.5 10.5V8a3.5 3.5 0 0 1 7 0v2.5M12 14v2.5" />
      </>
    ),
  },
  // 容量: 目盛りの付いた器（どこまで入っているか）
  capacity: {
    color: pink,
    paths: <path d="M6 4.5v15h12v-15M6 13h12M9 16.5h6M13.5 7H18M13.5 10H18" />,
  },
  // ガイド: 開いた本
  guide: {
    color: navy,
    paths: <path d="M12 7c-1.8-1.3-4.3-2-7-2v12c2.7 0 5.2.7 7 2M12 7c1.8-1.3 4.3-2 7-2v12c-2.7 0-5.2.7-7 2M12 7v12" />,
  },
  // メトリクス: 軸と折れ線
  metrics: {
    color: pink,
    paths: <path d="M4.5 4.5v15h15M7.5 15l3.5-4 3 2.5 4.5-6" />,
  },
};

export function ServiceIcon({ id, size = 24 }: { id: ServiceId; size?: number }) {
  const g = glyphs[id];
  return (
    <svg aria-hidden viewBox="0 0 24 24" width={size} height={size} className="shrink-0">
      <rect width="24" height="24" rx="3" fill={g.color} />
      <g fill="none" stroke="#fff" strokeWidth="1.4" strokeLinecap="square" strokeLinejoin="miter">
        {g.paths}
      </g>
    </svg>
  );
}
