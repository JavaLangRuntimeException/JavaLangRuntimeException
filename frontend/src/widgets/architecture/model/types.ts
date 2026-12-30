import type { FlowEdge, FlowLayout, FlowScenario } from "@/shared/ui/flow";

/** 箱の中の行（光らせる対象。Cloudflare の機能、参照先のドメインなど） */
export type ArchRow = { id: string; label: string };

/**
 * 構成図の箱。
 *  card: ふつうの箱（押すと詳細を出す）
 *  panel: 背の高い板（Envoy）。線が板の上を通って行き先へ分かれる（板の面は図の側で線の下に描く）
 */
export type ArchNode = {
  id: string;
  name: string;
  /** 名前の下の 1 行（版・パッケージなど） */
  meta?: string;
  /** public/architecture/ のファイル名 */
  logo?: string;
  variant?: "card" | "panel";
  /** クラスターの外（インターネットの先）。枠を破線にする */
  external?: boolean;
  rows?: ArchRow[];
  /** 値（図が渡す --flow-value。0〜100）を割合の帯で出す。[左の名前, 右の名前] */
  meter?: [string, string];
  /** 値（--flow-value）を数で出す（関数の台数など）。名前 */
  gauge?: string;
  /** 詳細（項目と値） */
  details?: [string, string][];
};

export type ArchScene = {
  id: string;
  nodes: ArchNode[];
  edges: FlowEdge[];
  layouts: FlowLayout[];
  scenarios: FlowScenario[];
  /** 背景の流れ（線をずっと行き来する小さなパケット）の多さ。既定 1、0 で出さない */
  traffic?: number;
};
