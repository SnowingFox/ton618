import type { TurnHold } from "../protocol/turn-hold";

type TurnHoldRequestFn = <T>(
  path: string,
  options?: { method?: "GET" | "POST"; body?: unknown; signal?: AbortSignal },
) => Promise<T>;

export interface TurnHoldApi {
  status(signal?: AbortSignal): Promise<TurnHold>;
  /** A hold that is on is returned as it is. `changeEnd` moves its end to `minutes` from now. */
  hold(minutes: number, changeEnd?: boolean): Promise<TurnHold>;
  resume(): Promise<TurnHold>;
}

export function createTurnHoldApi(req: TurnHoldRequestFn): TurnHoldApi {
  return {
    status: (signal) => req("/api/admin/turn-hold", { signal }),
    hold: (minutes, changeEnd = false) => req("/api/admin/turn-hold", { method: "POST", body: { minutes, changeEnd } }),
    resume: () => req("/api/admin/turn-hold/resume", { method: "POST", body: {} }),
  };
}
