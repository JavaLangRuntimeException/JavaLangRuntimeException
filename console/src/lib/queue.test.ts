import { describe, expect, it } from "vitest";
import { emptyQueueForm, loopBuckets, queueFormErrors, queueFormOf, queueSpecOf } from "./queue";

const form = { ...emptyQueueForm(), name: "jobs" };
const source = { bucket: "in", prefix: "", suffix: ".png", events: ["created"] };

describe("キュー", () => {
  it("関数を選ばなければ、呼ぶ設定は送らない", () => {
    expect(queueFormErrors(form)).toEqual({});
    expect(queueSpecOf(form).trigger).toBeUndefined();
    expect(queueSpecOf({ ...form, function: "work", path: " " }).trigger).toEqual({ function: "work", path: "/", concurrency: 1 });
  });
  it("フォームと定義を行き来しても変わらない", () => {
    const f = { ...form, function: "work", path: "/run", concurrency: "3", sources: [source] };
    expect(queueFormOf(queueSpecOf(f))).toEqual(f);
  });
  it("関数を呼ぶなら、処理を待つ長さは 120 秒まで", () => {
    expect(queueFormErrors({ ...form, visibilitySeconds: "600" })).toEqual({});
    expect(queueFormErrors({ ...form, visibilitySeconds: "600", function: "work" })).toHaveProperty("visibilitySeconds");
  });
  it("間違いを欄ごとに出す", () => {
    const bad = queueFormErrors({ ...form, name: "A", maxReceives: "0", retentionDays: "15", function: "work", path: "run", concurrency: "11", sources: [{ ...source, events: [] }] });
    expect(Object.keys(bad).sort()).toEqual(["concurrency", "maxReceives", "name", "path", "retentionDays", "sources"]);
  });
  it("同じバケットに書き戻す形を見つける", () => {
    expect(loopBuckets({ ...form, sources: [source, source] }, ["in", "out"])).toEqual(["in"]);
    expect(loopBuckets({ ...form, sources: [source] }, ["out"])).toEqual([]);
  });
});
