import type { FlowLayout } from "./types";

/** 幅に合うレイアウト（minWidth の大きい順に見て、最初に収まるもの。どれにも収まらなければいちばん狭いもの） */
export function pickLayout(layouts: FlowLayout[], width: number): FlowLayout {
  if (layouts.length === 0) throw new Error("flow: no layouts");
  const sorted = [...layouts].sort((a, b) => b.minWidth - a.minWidth);
  return sorted.find((l) => width >= l.minWidth) ?? sorted[sorted.length - 1];
}
