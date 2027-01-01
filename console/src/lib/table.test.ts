import { describe, expect, it } from "vitest";
import { columnsOf, emptyIndex, emptyRoleForm, emptyTableForm, keyOfItem, roleFormErrors, roleFormOf, roleServices, roleSpecOf, searchRequest, tableFormErrors, tableFormOf, tableSpecOf, toggleActions, valueText } from "./table";

const form = { ...emptyTableForm(), name: "orders", sort: { name: "no", type: "N" } };

describe("テーブル", () => {
  it("ソートキーが空なら送らない。行き来しても変わらない", () => {
    expect(tableSpecOf({ ...form, sort: { name: " ", type: "N" } }).sortKey).toBeUndefined();
    const f = { ...form, ttl: "ttl", indexes: [{ name: "by-user", partition: { name: "user", type: "S" }, sort: { name: "", type: "S" } }] };
    expect(tableFormOf(tableSpecOf(f))).toEqual(f);
    expect(tableFormErrors(f)).toEqual({});
  });
  it("間違いを教える", () => {
    expect(tableFormErrors({ ...form, name: "ab" })).toHaveProperty("name");
    expect(tableFormErrors({ ...form, sort: { name: "id", type: "S" } })).toHaveProperty("sort");
    expect(tableFormErrors({ ...form, partition: { name: "", type: "S" } })).toHaveProperty("partition");
    const index = { ...emptyIndex(), name: "by-user", partition: { name: "user", type: "S" } };
    expect(tableFormErrors({ ...form, indexes: [index, index] })).toHaveProperty("indexes");
    expect(tableFormErrors({ ...form, indexes: [emptyIndex()] })).toHaveProperty("indexes");
  });
  it("値を短い文字にする。大きな数の桁を落とさない", () => {
    expect(valueText({ N: "12345678901234567890" })).toBe("12345678901234567890");
    expect(valueText({ M: { a: { L: [{ N: "1" }, { NULL: true }] } } })).toBe('{"a":["1",null]}');
    expect(valueText(undefined)).toBe("");
  });
  it("列はキーが先。キーだけを取り出す", () => {
    const item = { z: { S: "1" }, id: { S: "a" }, no: { N: "1" } };
    expect(columnsOf([item], ["id", "no"])).toEqual(["id", "no", "z"]);
    expect(keyOfItem(item, ["id", "no"])).toEqual({ id: { S: "a" }, no: { N: "1" } });
  });
  it("調べ方: 空なら全部、値があればキーで引く。数のソートキーは「から上」", () => {
    expect(searchRequest(form, "", "").operation).toBe("Scan");
    const q = searchRequest(form, "a", "3", { id: { S: "x" } });
    expect(q.operation).toBe("Query");
    expect(JSON.parse(q.body)).toMatchObject({ KeyConditionExpression: "#p = :p AND #s >= :s", ExpressionAttributeValues: { ":p": { S: "a" }, ":s": { N: "3" } }, ExclusiveStartKey: { id: { S: "x" } } });
    expect(JSON.parse(searchRequest({ ...form, sort: { name: "", type: "S" } }, "a", "3").body).KeyConditionExpression).toBe("#p = :p");
  });
});

describe("ロール", () => {
  it("どのサービスも、行き来しても変わらない", () => {
    for (const sv of roleServices) {
      const f = { ...emptyRoleForm(), name: "reader", statements: [{ effect: "Allow", service: sv.id, actions: sv.actions.flatMap((a) => a.actions), names: ["orders", "*"] }] };
      expect(roleFormOf(roleSpecOf(f))).toEqual(f);
      expect(roleFormErrors(f)).toEqual({});
    }
  });
  it("バケットは、一覧と中のファイルの両方に許可を出す", () => {
    const f = { ...emptyRoleForm(), name: "r", statements: [{ effect: "Allow", service: "s3", actions: ["s3:PutObject"], names: ["photos"] }] };
    expect(roleSpecOf(f).statements[0]?.resources).toEqual(["bucket/photos", "bucket/photos/*"]);
  });
  it("細かい許可はフォームで扱わず、元のまま残す", () => {
    for (const s of [
      { effect: "Allow", actions: ["dynamodb:GetItem"], resources: ["table/orders"] },
      { effect: "Allow", actions: ["dynamodb:*"], resources: ["table/orders"] },
      { effect: "Allow", actions: ["s3:PutObject"], resources: ["bucket/photos/in/*"] },
      { effect: "Allow", actions: ["s3:PutObject", "sqs:SendMessage"], resources: ["*"] },
    ]) {
      const f = roleFormOf({ name: "r", description: "", statements: [s] });
      expect(f.statements[0]?.raw).toBeDefined();
      expect(roleSpecOf(f).statements[0]).toEqual(s);
    }
  });
  it("まとめて付け外しする。何も選ばなければ間違い", () => {
    const write = roleServices[0]!.actions[1]!.actions;
    expect(toggleActions(toggleActions([], write), write)).toEqual([]);
    expect(roleFormErrors({ ...emptyRoleForm(), name: "r" })).toHaveProperty("statements");
  });
});
