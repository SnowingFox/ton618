import * as React from "react";

/**
 * Monthly spend budget. `UserPreferences` has no budget field yet, so this persists per
 * browser profile in localStorage (a tiny external store; no extra dependencies).
 */
const STORAGE_KEY = "galaxia.usage.monthlyBudgetUsd";

type Listener = () => void;
const listeners = new Set<Listener>();
let cached: number | null | undefined;

function read(): number | null {
  if (cached !== undefined) return cached;
  try {
    const raw = globalThis.localStorage?.getItem(STORAGE_KEY);
    const value = raw === null || raw === undefined ? NaN : Number(raw);
    cached = Number.isFinite(value) && value > 0 ? value : null;
  } catch {
    cached = null;
  }
  return cached;
}

export function setMonthlyBudget(value: number | null): void {
  cached = value !== null && Number.isFinite(value) && value > 0 ? value : null;
  try {
    if (cached === null) globalThis.localStorage?.removeItem(STORAGE_KEY);
    else globalThis.localStorage?.setItem(STORAGE_KEY, String(cached));
  } catch {
    // storage unavailable (private mode); keep in-memory value
  }
  for (const listener of listeners) listener();
}

function subscribe(listener: Listener): () => void {
  listeners.add(listener);
  const onStorage = (event: StorageEvent) => {
    if (event.key === STORAGE_KEY) {
      cached = undefined;
      listener();
    }
  };
  globalThis.addEventListener?.("storage", onStorage);
  return () => {
    listeners.delete(listener);
    globalThis.removeEventListener?.("storage", onStorage);
  };
}

export function useMonthlyBudget(): [number | null, (value: number | null) => void] {
  const value = React.useSyncExternalStore(subscribe, read, () => null);
  return [value, setMonthlyBudget];
}
