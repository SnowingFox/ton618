import type { ExecutionTarget, MachineView, ProjectPlace } from "@ton618/core";

// How a captain's forms name a computer: `target:<id>`, or `machine:<id>` for a legacy cloud machine.
// Anything else ("" or "same as the captain") names none.

export const TARGET_PREFIX = "target:";
export const MACHINE_PREFIX = "machine:";

/** The value for a captain's target, or for the default device when it has none ("" = nothing yet). */
export function runtimeValueFor(
  targetId: string | undefined,
  targets: readonly ExecutionTarget[],
  machines: readonly MachineView[],
): string {
  const devices = targets.filter((t) => !t.machineId);
  const target = targetId
    ? targets.find((t) => t.id === targetId)
    : (devices.find((t) => t.isDefault) ?? devices[0] ?? targets[0]);
  const machineId = target?.machineId ?? (targetId ? machines.find((m) => m.targetId === targetId)?.id : undefined);
  if (machineId) return `${MACHINE_PREFIX}${machineId}`;
  if (targetId || target) return `${TARGET_PREFIX}${targetId || target!.id}`;
  return machines[0] ? `${MACHINE_PREFIX}${machines[0].id}` : "";
}

/** The place a value names, for `projectPlaceProblem`. */
export function runtimePlace(value: string, targets: readonly ExecutionTarget[]): ProjectPlace | undefined {
  if (value.startsWith(MACHINE_PREFIX)) return { machineId: value.slice(MACHINE_PREFIX.length) };
  if (!value.startsWith(TARGET_PREFIX)) return undefined;
  const id = value.slice(TARGET_PREFIX.length);
  return targets.find((t) => t.id === id) ?? { id };
}
