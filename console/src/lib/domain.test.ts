import { describe, expect, it } from "vitest";
import { domainFormErrors, targetsOf, type DomainForm } from "./domain";

const targets = targetsOf({
  cdn: [{ spec: { name: "www", public: true } }, {}],
  apis: [{ spec: { name: "shop", public: false } }],
  webApps: [{ spec: { name: "app", branches: [{ name: "main", public: true }, { name: "dev", public: false }] } }],
  buckets: [{ name: "open", public: true }, { name: "closed", public: false }],
});
const form: DomainForm = { name: "shop", targetType: "webapp", target: "app", branch: "main", public: true };

describe("サブドメイン", () => {
  it("向けられるものを集める（公開していないバケットは除く）", () => {
    expect(targets.map((t) => `${t.type}:${t.name}:${t.branch}:${t.isPublic}`)).toEqual(["cdn:www::true", "api:shop::false", "webapp:app:main:true", "webapp:app:dev:false", "bucket:open::true"]);
  });
  it("公開のサブドメインは、公開しているものにだけ向けられる", () => {
    expect(domainFormErrors(form, targets, true)).toEqual({});
    expect(domainFormErrors({ ...form, branch: "dev" }, targets, true)).toHaveProperty("public");
    expect(domainFormErrors({ ...form, branch: "dev", public: false }, targets, true)).toEqual({});
    expect(domainFormErrors({ ...form, public: false }, targets, false)).toHaveProperty("public");
  });
  it("名前と向ける先", () => {
    expect(Object.keys(domainFormErrors({ ...form, name: "x-cloud", target: "none" }, targets, true)).sort()).toEqual(["name", "target"]);
  });
});
