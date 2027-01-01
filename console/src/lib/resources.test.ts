import { describe, expect, it } from "vitest";
import { expressionOf, linesOf, prettyLog, whenOf, whenText } from "./resources";

describe("スケジュールの「いつ」", () => {
  it("選んだものを式にし、式から選んだものに戻す", () => {
    for (const [e, text] of [
      ["rate(5 minutes)", "5 分ごと"],
      ["cron(0 9 * * ? *)", "毎日 09:00"],
      ["cron(30 18 ? * FRI *)", "毎週金曜 18:30"],
      ["cron(0 9 L * ? *)", "cron(0 9 L * ? *)"],
      ["at(2027-01-31T09:00:00)", "at(2027-01-31T09:00:00)"],
    ] as const) {
      expect(expressionOf(whenOf(e))).toBe(e);
      expect(whenText(e)).toBe(text);
    }
    expect(whenOf("rate(1 day)")).toEqual({ mode: "every", count: 1, unit: "days" });
  });
});

describe("入力とログ", () => {
  it("1 行に 1 つ、重なりを除く", () => expect(linesOf(" a\n\nb, a ")).toEqual(["a", "b"]));
  it("JSON のログだけ並べ直す", () => {
    expect(prettyLog('{"a":1}')).toBe('{\n  "a": 1\n}');
    expect(prettyLog("{broken")).toBe("{broken");
    expect(prettyLog("GET /")).toBe("GET /");
  });
});
