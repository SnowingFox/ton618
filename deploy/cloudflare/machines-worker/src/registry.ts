import { DurableObject } from "cloudflare:workers";
import type { Env, MachineState, RegistryEntry } from "./types";

/**
 * Registry is the machine index: one instance, addressed by the name "index", that lists every
 * machine this worker has started so ton618's reconciler can find orphans (`GET /v1/machines`).
 * Each MachineSandbox upserts its entry on every state change and removes it when deleted.
 */
export class Registry extends DurableObject<Env> {
  async upsert(entry: RegistryEntry): Promise<void> {
    const key = entryKey(entry.machineId);
    const prev = await this.ctx.storage.get<RegistryEntry>(key);
    // Out-of-order updates from an older generation never overwrite a newer one.
    if (prev && prev.generation > entry.generation) return;
    await this.ctx.storage.put(key, entry);
  }

  async remove(machineId: string): Promise<void> {
    await this.ctx.storage.delete(entryKey(machineId));
  }

  async list(): Promise<RegistryEntry[]> {
    const out: RegistryEntry[] = [];
    let startAfter: string | undefined;
    for (;;) {
      const page = await this.ctx.storage.list<RegistryEntry>({ prefix: PREFIX, limit: PAGE, ...(startAfter ? { startAfter } : {}) });
      for (const [key, value] of page) {
        out.push(value);
        startAfter = key;
      }
      if (page.size < PAGE) return out;
    }
  }
}

export const REGISTRY_NAME = "index";
const PREFIX = "m:";
const PAGE = 512;

function entryKey(machineId: string): string {
  return PREFIX + machineId;
}

export function registryEntry(machineId: string, generation: number, state: MachineState, now: number, snapshotId?: string): RegistryEntry {
  const entry: RegistryEntry = { machineId, generation, state, updatedAt: now };
  if (snapshotId) entry.snapshotId = snapshotId;
  return entry;
}
