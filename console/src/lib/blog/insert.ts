/** at の行の近くに、段落として（前後を 1 行ずつ空けて）足すときの変更。空の行ならそこへ、行の頭ならその前へ、それ以外は行の後ろへ */
export function blockInsert(doc: string, at: number, blocks: string[]): { from: number; to: number; insert: string; cursor: number } {
  const lineStart = doc.lastIndexOf("\n", at - 1) + 1;
  const nextBreak = doc.indexOf("\n", at);
  const lineEnd = nextBreak < 0 ? doc.length : nextBreak;
  const pos = at === lineStart ? lineStart : lineEnd;
  const before = doc.slice(0, pos).replace(/\n+$/, "");
  const after = doc.slice(pos).replace(/^\n+/, "");
  const insert = `${before ? "\n\n" : ""}${blocks.join("\n\n")}${after ? "\n\n" : "\n"}`;
  return { from: before.length, to: doc.length - after.length, insert, cursor: before.length + insert.length };
}
