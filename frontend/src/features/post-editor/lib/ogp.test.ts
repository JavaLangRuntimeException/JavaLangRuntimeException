import { describe, expect, it } from "vitest";
import { breakable, fitTitle, wrap } from "./ogp";

// 全角は 1em、半角は 0.5em
const em = (s: string) => [...s].reduce((n, c) => n + (/[ -~]/.test(c) ? 0.5 : 1), 0);

describe("共有の画像の題名", () => {
  it("行の頭に句読点や閉じかっこが来ない・英単語の途中で切らない", () => {
    for (const title of ["「好き」には、仲間がいる。STECHのコミュニティマネージャーとして過ごした2026年", "Kubernetes の namespace は、壁じゃなかった（k8s 入門）。"]) {
      for (let w = 6; w < 20; w++) {
        const lines = wrap(title, w, em);
        expect(lines.join("").replace(/ /g, "")).toBe(title.replace(/ /g, ""));
        for (const l of lines) expect(em(l)).toBeLessThanOrEqual(w);
        for (const l of lines.slice(1)) expect(l).not.toMatch(/^[、。）」ー]/);
        for (const l of lines.slice(0, -1)) expect(l).not.toMatch(/[「（]$/);
      }
    }
    expect(breakable("Next.js v16.2 を")).toEqual(["Next.js", " ", "v16.2", " ", "を"]);
  });
  it("短ければ大きく、長ければ小さく、入らなければ … で切る", () => {
    const m = (s: string, size: number) => em(s) * size;
    expect(fitTitle("短い題名", m)).toEqual({ size: 80, lines: ["短い題名"] });
    expect(fitTitle("その「好き」には、仲間がいる。STECHコミュニティマネージャーの2026年", m).lines[0]).toBe("その「好き」には、仲間がいる。");
    const long = fitTitle("長い題名を書く".repeat(8), m);
    expect(long.size).toBeLessThan(80);
    expect(long.lines.length).toBeLessThanOrEqual(3);
    const over = fitTitle("あ".repeat(300), m);
    expect(over.lines).toHaveLength(3);
    expect(over.lines[2]).toMatch(/…$/);
  });
});
