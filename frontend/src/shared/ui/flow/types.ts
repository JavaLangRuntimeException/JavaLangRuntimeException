// 構成図（箱と線）と、その上を流れるパケットの型。中身（どのサービスか）は持たない

export type Point = { x: number; y: number };
export type Rect = { x: number; y: number; w: number; h: number };
export type Side = "top" | "right" | "bottom" | "left";

/**
 * 線の端。node の辺（side）のどこから出るか。
 *  at: 辺に沿った位置（0〜1。既定 0.5）。px: 辺の始まり（上・左）からの距離（負なら終わりから）
 *  align: その要素の中心にそろえる（左右の辺なら高さ、上下の辺なら横の位置）
 */
export type Anchor = { node: string; side: Side; at?: number; px?: number; align?: string };

/**
 * 線の引き方（すべて縦横の折れ線）。
 *  auto: 箱の位置関係から決める（縦か横に重なりがあればまっすぐ、なければ L 字や Z 字）
 *  straight・h・v・hv・vh・hvh・vhv: from と to の点をつなぐ形。mid は hvh・vhv の折り返しの位置（0〜1）
 *  bracket: from の辺から offset だけ外へ出て、to の辺へ戻る（縦に並んだ箱を横からつなぐ）
 */
export type RouteSpec =
  | { shape: "auto" }
  | { shape: "straight" | "h" | "v" | "hv" | "vh"; from: Anchor; to: Anchor }
  | { shape: "hvh" | "vhv"; from: Anchor; to: Anchor; mid?: number }
  | { shape: "bracket"; from: Anchor; to: Anchor; offset: number };

/** 線に添える文字（プロトコル名など）。seg は何番目の区間に置くか（既定はいちばん長い区間） */
export type WireLabel = { text: string; seg?: number; at?: number; side?: "above" | "below" | "left" | "right" };

/** 2 つの箱をつなぐ線。リクエストは from → to へ、レスポンスは逆へ流れる */
export type FlowEdge = { id: string; from: string; to: string; label?: string; dashed?: boolean };

/**
 * 呼び出し 1 回。edge を通って相手に届き、相手が work だけ処理し、calls を呼び、after だけ待って返す。
 *  reverse: edge を to → from の向きに使う
 *  oneway: 返事を待たない（UDP・Webhook・非同期の処理）。呼んだ側はすぐ次へ進む
 *  parallel: calls を同時に呼ぶ（既定は順番に）
 *  error: この呼び出しが失敗する（返事が失敗の色になり、呼び出し元にも伝わる）
 *  handled: 失敗しても呼んだ側が受け止める（呼び出し元には伝えず、続きの呼び出しもする）
 *  together: 1 つ前の呼び出しと同時に出す（両方の返事を待ってから次へ）
 *  value: 届いたときに相手の箱へ渡す値（CSS 変数 --flow-value。カナリアの割合など）
 *  highlight: 相手が処理している間、一緒に光らせる要素（Envoy のルートの行など）
 */
export type FlowCall = {
  edge: string;
  reverse?: boolean;
  op?: string;
  work?: number;
  after?: number;
  oneway?: boolean;
  parallel?: boolean;
  error?: boolean;
  handled?: boolean;
  together?: boolean;
  value?: number;
  highlight?: string[];
  calls?: FlowCall[];
};

/** 1 つの流れ（ページを開く・予約する、など）。root から calls を順に呼ぶ */
export type FlowScenario = {
  id: string;
  label: string;
  root: string;
  op?: string;
  /** 詳しく見せる箱の既定 */
  focus?: string;
  /** root が動いている間、一緒に光らせる要素 */
  highlight?: string[];
  parallel?: boolean;
  calls: FlowCall[];
};

export type PacketKind = "req" | "res" | "async" | "err";

export type FlowPacket = { edge: string; reverse: boolean; kind: PacketKind; start: number; end: number };

export type FlowSpan = {
  id: number;
  parent: number | null;
  node: string;
  op?: string;
  depth: number;
  start: number;
  end: number;
  error: boolean;
  oneway: boolean;
  value?: number;
  highlight?: string[];
};

export type Timeline = {
  packets: FlowPacket[];
  spans: FlowSpan[];
  /** 最後のパケット・処理が終わる時刻 */
  end: number;
  /** end のあとの間を含めた、1 周の長さ */
  total: number;
  edges: Set<string>;
  nodes: Set<string>;
};

/** 箱の置き場所（CSS Grid）。area か col・row のどちらかで置く */
export type Placement = {
  area?: string;
  col?: string;
  row?: string;
  justify?: "start" | "center" | "end" | "stretch";
  align?: "start" | "center" | "end" | "stretch";
};

/** 背景の面（クラスター・名前空間など）。boxes ごとに箱の外接矩形を pad だけ広げ、その和を塗る */
export type FlowZone = {
  id: string;
  label?: string;
  boxes: { nodes: string[]; pad?: number | [number, number, number, number] }[];
};

export type FlowLayout = {
  id: string;
  /** この幅（px）以上で使う */
  minWidth: number;
  columns: string;
  rows?: string;
  areas?: string[];
  rowGap?: number;
  columnGap?: number;
  place?: Record<string, Placement>;
  /** このレイアウトでは出さない箱 */
  hidden?: string[];
  routes?: Record<string, RouteSpec>;
  /** 線の文字の上書き（null で出さない） */
  labels?: Record<string, WireLabel | null>;
  zones?: FlowZone[];
  /** 図の外側の余白など（ゾーンの文字が切れないように） */
  className?: string;
};

export type WireGeometry = {
  id: string;
  points: Point[];
  d: string;
  length: number;
  /** 各点までの累積の長さ */
  cumulative: number[];
  /** 描いた形（角を丸めたもの）に沿う細かい折れ線と、各点までの累積の長さ。背景の流れの点を動かすのに使う */
  track: Point[];
  trackLengths: number[];
  label?: { text: string; x: number; y: number; anchor: "start" | "middle" | "end" };
};

export type ZoneGeometry = { id: string; label?: string; rects: Rect[] };

export type FlowGeometry = {
  layout: string;
  width: number;
  height: number;
  rects: Map<string, Rect>;
  wires: Map<string, WireGeometry>;
  zones: ZoneGeometry[];
};
