import { describe, expect, it } from "vitest";
import { branchSlug, buildDuration, emptyWebAppForm, plainLog, webAppFormErrors, webAppHosts, webAppSpecOf } from "./webapp";

const form = { ...emptyWebAppForm(["24", "22"]), name: "shop", repository: "me/shop" };

describe("Web アプリ", () => {
  it("初期値は公開しない", () => {
    expect(form.branches).toEqual([{ name: "main", public: false, autoBuild: true }]);
    expect(form.nodeVersion).toBe("24");
    expect(webAppFormErrors(form)).toEqual({});
  });
  it("ログインの要るホスト名はいつもあり、公開すると 1 つ増える（backend と同じ形）", () => {
    const suffix = { private: "-cdn-cloud.taramanji.com", public: "-web-cloud.taramanji.com" };
    expect(webAppHosts("shop", { name: "main", public: true }, suffix)).toEqual(["main--shop-cdn-cloud.taramanji.com", "main--shop-web-cloud.taramanji.com"]);
    expect(webAppHosts("shop", { name: "feat/New_UI", public: false }, suffix)).toEqual(["feat-new-ui--shop-cdn-cloud.taramanji.com"]);
    expect(branchSlug("release/2027-01-01-hotfix")).toBe("release-2027-01-01");
    expect(branchSlug("__x__")).toBe("x");
  });
  it("間違いを欄ごとに出す", () => {
    const bad = webAppFormErrors({
      ...form,
      name: "a--b",
      repository: "gitlab.com/a/b",
      appRoot: "../x",
      env: [{ name: "CLOUD_X", value: "1" }],
      apis: [{ path: "/", api: "shop" }],
      branches: [
        { name: "a/b", public: false, autoBuild: true },
        { name: "a-b", public: false, autoBuild: true },
      ],
    });
    expect(Object.keys(bad).sort()).toEqual(["apis", "appRoot", "branches", "env", "name", "repository"]);
  });
  it("空の行は送らない", () => {
    expect(webAppSpecOf({ ...form, env: [{ name: "", value: "" }], branches: [...form.branches, { name: " ", public: true, autoBuild: true }] })).toMatchObject({ env: [], branches: [{ name: "main" }] });
  });
  it("使わない項目は、動かし方に合わせて落とす", () => {
    const f = { ...form, instanceType: "t1.medium", startCommand: "node s.js", databases: ["main"], queues: ["jobs"], outputDir: "dist" };
    expect(webAppSpecOf(f)).toMatchObject({ instanceType: "", startCommand: "", databases: [], queues: [], outputDir: "dist", spa: true });
    expect(webAppSpecOf({ ...f, ssr: true })).toMatchObject({ instanceType: "t1.medium", startCommand: "node s.js", databases: ["main"], queues: ["jobs"], outputDir: "", spa: false });
  });
  it("時間とログ", () => {
    expect(buildDuration({ startedMs: 0n, finishedMs: 0n })).toBe("");
    expect(buildDuration({ startedMs: 1_000n, finishedMs: 76_000n })).toBe("1 分 15 秒");
    expect(buildDuration({ startedMs: 1_000n, finishedMs: 0n }, 6_000)).toBe("5 秒");
    expect(plainLog("\u001b[32m✓ built\u001b[39m")).toBe("✓ built");
  });
});
