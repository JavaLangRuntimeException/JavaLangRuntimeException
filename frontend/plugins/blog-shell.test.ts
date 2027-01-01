import { readFileSync } from "node:fs";
import { expect, it } from "vitest";
import { blogShell } from "./blog-shell.ts";

it("フォントと #root は残し、サイト本体の題名・構造化データ・noscript は入れない", () => {
  const { head, body, index } = blogShell(readFileSync(new URL("../index.html", import.meta.url), "utf8"));
  expect(head).toContain("fonts.googleapis.com");
  expect(head).toContain('name="viewport"');
  expect(head).not.toMatch(/<title>|og:|ld\+json/);
  expect(body).toContain('<div id="root">');
  expect(body).not.toContain("noscript");
  expect(index.match(/<title>/g)).toHaveLength(1);
  expect(() => blogShell("<html></html>")).toThrow("index.html");
});
