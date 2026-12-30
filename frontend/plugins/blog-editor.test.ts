import { describe, expect, it } from "vitest";
import { imageName, insertImages } from "./blog-editor.ts";
import { parsePost, renderPost } from "./markdown.ts";

describe("insertImages", () => {
  const image = [{ name: "a-1.png", alt: "図[1]" }];
  it("指定した行の前に、1 行ずつ空けて足す", () => {
    expect(insertImages("一\n\n二\n", 1, image)).toBe("一\n\n![図 1](images/a-1.png)\n\n二\n");
    expect(insertImages("一\n二", 0, image)).toBe("\n![図 1](images/a-1.png)\n\n一\n二");
  });
  it("最後・複数・CRLF", () => {
    expect(insertImages("一\r\n", 9e15, [...image, { name: "b.png", alt: "" }])).toBe("一\r\n\r\n![図 1](images/a-1.png)\r\n\r\n![](images/b.png)\r\n");
  });
});

it("imageName は URL に使える名前にし、中身が違えば名前も違う", () => {
  const a = imageName("スクリーンショット 2026-12-30 10.00.PNG", new Uint8Array([1]));
  expect(a).toMatch(/^2026-12-30-10-00-[0-9a-f]{8}\.png$/);
  expect(imageName("図.png", new Uint8Array([1]))).toMatch(/^image-/);
  expect(imageName("a.png", new Uint8Array([1]))).not.toBe(imageName("a.png", new Uint8Array([2])));
  expect(() => imageName("a.svg", new Uint8Array())).toThrow("a.svg");
});

it("いちばん外側の要素に、元のファイルの行が付く", () => {
  const source = "---\ntitle: a\ndate: 2026-12-30\ndescription: b\n---\n段落\n\n```go\nx\n```\n\n:::note info\n中\n:::\n\n| a |\n| - |\n| b |\n";
  const { markdown, line } = parsePost("a", source);
  const { html } = renderPost("a", markdown, line);
  expect([...html.matchAll(/data-start="(\d+)" data-end="(\d+)"/g)].map((m) => [Number(m[1]), Number(m[2])])).toEqual([[5, 6], [7, 10], [11, 14], [15, 18]]);
  expect(renderPost("a", markdown).html).not.toContain("data-start");
});
