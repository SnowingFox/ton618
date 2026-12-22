import type { TurnHold } from "../protocol/turn-hold";

type TurnHoldRequestFn = <T>(
  path: string,
  options?: { method?: "GET" | "POST"; body?: unknown; signal?: AbortSignal },
) => Promise<T>;

export interface TurnHoldApi {
  status(signal?: AbortSignal): Promise<TurnHold>;
  hold(minutes: number): Promise<TurnHold>;
  resume(): Promise<TurnHold>;
}

export function createTurnHoldApi(req: TurnHoldRequestFn): TurnHoldApi {
  return {
    status: (signal) => req("/api/admin/turn-hold", { signal }),
    hold: (minutes) => req("/api/admin/turn-hold", { method: "POST", body: { minutes } }),
    resume: () => req("/api/admin/turn-hold/resume", { method: "POST", body: {} }),
  };
}
