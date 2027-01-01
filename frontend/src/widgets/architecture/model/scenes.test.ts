import { describe, expect, it } from "vitest";
import { buildTimeline, type FlowCall, type RouteSpec } from "@/shared/ui/flow";
import { blogScene } from "./blog";
import { cloudScene } from "./cloud";
import { cloudDataScene } from "./cloud-data";
import { deliveryScene } from "./delivery";
import { observabilityScene } from "./observability";
import { requestScene } from "./request";
import { serviceScene } from "./service";
import { stackGroups } from "./stack";
import type { ArchScene } from "./types";

// 図のデータの食い違い（ない箱・ない線・置き忘れ・呼び出し元のずれ）を、描く前に見つける

const scenes: ArchScene[] = [requestScene, serviceScene, deliveryScene, observabilityScene, cloudScene, cloudDataScene, blogScene];

/** 箱と、箱の中の行の id */
const idsOf = (scene: ArchScene) => new Set(scene.nodes.flatMap((n) => [n.id, ...(n.rows ?? []).map((r) => r.id)]));

const walk = (calls: FlowCall[], visit: (c: FlowCall) => void) => {
  for (const c of calls) {
    visit(c);
    walk(c.calls ?? [], visit);
  }
};

const anchorsOf = (spec: RouteSpec | undefined) => (spec && "from" in spec ? [spec.from, spec.to] : []);

describe.each(scenes.map((s) => [s.id, s] as const))("scene %s", (_, scene) => {
  const ids = idsOf(scene);
  const edges = new Map(scene.edges.map((e) => [e.id, e]));

  it("id が重ならない", () => {
    const all = scene.nodes.flatMap((n) => [n.id, ...(n.rows ?? []).map((r) => r.id)]);
    expect(new Set(all).size).toBe(all.length);
    expect(edges.size).toBe(scene.edges.length);
    expect(new Set(scene.scenarios.map((s) => s.id)).size).toBe(scene.scenarios.length);
  });

  it("線は箱どうしをつなぐ", () => {
    for (const e of scene.edges) {
      expect(ids.has(e.from), `${e.id} from`).toBe(true);
      expect(ids.has(e.to), `${e.id} to`).toBe(true);
    }
  });

  it.each(scene.scenarios.map((s) => [s.id, s] as const))("流れ %s は組み立てられ、出てくる id はすべてある", (_, scenario) => {
    expect(() => buildTimeline(scenario, { edges })).not.toThrow();
    expect(ids.has(scenario.root)).toBe(true);
    if (scenario.focus) expect(ids.has(scenario.focus), `focus ${scenario.focus}`).toBe(true);
    for (const h of scenario.highlight ?? []) expect(ids.has(h), `highlight ${h}`).toBe(true);
    walk(scenario.calls, (c) => {
      for (const h of c.highlight ?? []) expect(ids.has(h), `highlight ${h}`).toBe(true);
    });
  });

  it.each(scene.layouts.map((l) => [l.id, l] as const))("レイアウト %s は全部の箱を置き、線の行き先もある", (_, layout) => {
    const hidden = new Set(layout.hidden ?? []);
    for (const n of scene.nodes) {
      if (hidden.has(n.id)) continue;
      expect(layout.place?.[n.id], `place ${n.id}`).toBeDefined();
    }
    for (const id of Object.keys(layout.place ?? {})) expect(ids.has(id), `place ${id}`).toBe(true);
    for (const [id, spec] of Object.entries(layout.routes ?? {})) {
      expect(edges.has(id), `route ${id}`).toBe(true);
      for (const a of anchorsOf(spec)) {
        expect(ids.has(a.node), `route ${id} → ${a.node}`).toBe(true);
        if (a.align) expect(ids.has(a.align), `route ${id} align ${a.align}`).toBe(true);
      }
    }
    for (const id of Object.keys(layout.labels ?? {})) expect(edges.has(id), `label ${id}`).toBe(true);
    for (const zone of layout.zones ?? []) for (const box of zone.boxes) for (const id of box.nodes) expect(ids.has(id), `zone ${id}`).toBe(true);
  });
});

describe("stack", () => {
  it("名前が重ならず、版がある", () => {
    for (const group of stackGroups) {
      const names = group.items.map((i) => i.name);
      expect(new Set(names).size, group.id).toBe(names.length);
      for (const item of group.items) expect(item.value.length, item.name).toBeGreaterThan(0);
    }
  });
});
