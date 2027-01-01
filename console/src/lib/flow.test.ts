import { describe, expect, it } from "vitest";
import { flows, marksAt, type Flow } from "./flow";

describe("ガイドの動く絵", () => {
  it.each(Object.entries<Flow>(flows))("%s: 駅の中だけを動き、スマホの幅に収まる", (_, f) => {
    expect(f.stations.length).toBeLessThanOrEqual(5);
    for (const m of f.moves) {
      expect(f.stations[m.from]).toBeDefined();
      expect(f.stations[m.to]).toBeDefined();
      expect(m.item.length).toBeLessThanOrEqual(12);
    }
  });
  it("印は、あとから着いたほうになる", () => {
    expect(marksAt(flows.queue, 2)[2]).toBe("no");
    expect(marksAt(flows.queue, 4)[2]).toBe("ok");
    expect(marksAt(flows.queue, 0)).toEqual(Array(5).fill(undefined));
  });
});
