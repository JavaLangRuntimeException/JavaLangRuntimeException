import { afterEach, expect, it, vi } from "vitest";
import { listObjects, MissingBucketError, NotConfiguredError, readObject, uploadObject } from "./objects";

const reply = (status: number, body = "", headers: Record<string, string> = {}) => vi.stubGlobal("fetch", vi.fn(async () => new Response(status === 204 ? null : body, { status, headers })));
afterEach(() => vi.unstubAllGlobals());

it("「ない」と確かめられた 404 だけを null にする（ほかの 404 で、公開中の一覧を空とみなさない）", async () => {
  reply(404, "", { "X-Blog-Object": "missing" });
  expect(await readObject("blog", "posts/index.json")).toBeNull();
  reply(404);
  await expect(readObject("blog", "posts/index.json")).rejects.toThrow("404");
});

it("ログイン切れ・バケットのない環境・バケットがまだないときを見分ける", async () => {
  reply(401);
  await expect(uploadObject("blog", "a", new Blob())).rejects.toThrow("ログイン");
  reply(503);
  await expect(listObjects("blog-drafts")).rejects.toBeInstanceOf(NotConfiguredError);
  reply(404, "", { "X-Blog-Object": "missing" });
  await expect(listObjects("blog-drafts")).rejects.toBeInstanceOf(MissingBucketError);
});

it("キーは / だけ残して、URL に使える形にする", async () => {
  reply(204);
  await uploadObject("blog", "k8s/図 1.png", new Blob());
  expect(vi.mocked(fetch).mock.calls[0][0]).toBe("/api/blog/objects/blog/k8s/%E5%9B%B3%201.png");
});
