import * as React from "react";
import { useAuthMe, useCore, useWorkspaceStore } from "@ton618/core";

// Budgets stay local. The former browser-wide key has no known owner, so it
// cannot safely seed a particular account or workspace.
const BUDGET_PREFIX = "ton618.usage.monthlyBudgetUsd:";

export function monthlyBudgetKey(userId?: string, workspaceId?: string) {
  if (!userId || !workspaceId) return null;
  return `${BUDGET_PREFIX}${encodeURIComponent(userId)}:${encodeURIComponent(workspaceId)}`;
}

type Listener = () => void;
const listeners = new Set<Listener>();

function subscribe(listener: Listener): () => void {
  listeners.add(listener);
  const onStorage = (event: StorageEvent) => {
    if (event.key === null || event.key.startsWith(BUDGET_PREFIX)) listener();
  };
  globalThis.addEventListener?.("storage", onStorage);
  return () => {
    listeners.delete(listener);
    globalThis.removeEventListener?.("storage", onStorage);
  };
}

export function useMonthlyBudget(): [number | null, (value: number | null) => void] {
  const { storage } = useCore();
  const { data: me } = useAuthMe();
  const activeId = useWorkspaceStore((s) => s.activeWorkspaceId);
  const key = monthlyBudgetKey(me?.userId, activeId || me?.activeWorkspaceId || me?.workspaceId);

  function read() {
    if (!key) return null;
    const amount = Number(storage.getItem(key));
    return Number.isFinite(amount) && amount > 0 ? amount : null;
  }

  function setBudget(amount: number | null) {
    if (!key) return;
    if (amount !== null && Number.isFinite(amount) && amount > 0) {
      storage.setItem(key, String(amount));
    } else {
      storage.removeItem(key);
    }
    for (const listener of listeners) listener();
  }

  return [React.useSyncExternalStore(subscribe, read, () => null), setBudget];
}
