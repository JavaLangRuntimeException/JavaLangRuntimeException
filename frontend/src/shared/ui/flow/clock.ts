import { useState } from "react";
import type { Timeline } from "./types";

// 図（FlowStage）の時刻を、表（TraceWaterfall）などへ毎フレーム配る。React の再描画を通さない

export type FlowTick = { t: number; timeline: Timeline | null; still: boolean };

export type FlowClock = {
  current: () => FlowTick;
  set: (tick: FlowTick) => void;
  subscribe: (listener: (tick: FlowTick) => void) => () => void;
};

export function createFlowClock(): FlowClock {
  let tick: FlowTick = { t: 0, timeline: null, still: false };
  const listeners = new Set<(tick: FlowTick) => void>();
  return {
    current: () => tick,
    set: (next) => {
      tick = next;
      for (const l of listeners) l(next);
    },
    subscribe: (listener) => {
      listeners.add(listener);
      return () => {
        listeners.delete(listener);
      };
    },
  };
}

export function useFlowClock(): FlowClock {
  const [clock] = useState(createFlowClock);
  return clock;
}
