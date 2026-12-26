import * as React from "react";
import { useCloudConfig, useComposerStore, type ExecutionTarget } from "@ton618/core";
import { useOwnComputers } from "./own-computers";

/**
 * Where a new project of a repository starts (TON-537): in the cloud. On a server without it, on an online computer of the
 * person who creates it. If there is none, the person chooses. Somebody else's computer is never taken without that: its
 * owner can read the clone.
 */
export type RepositoryPlace =
  | { kind: "cloud" }
  | { kind: "computer"; computer: ExecutionTarget }
  /** The person has to choose, or has chosen `computer`. */
  | { kind: "choose"; computers: readonly ExecutionTarget[]; computer?: ExecutionTarget }
  /** There is no computer at all. */
  | { kind: "none" }
  | { kind: "loading" }
  | { kind: "failed" };

export function repositoryPlace({ cloudOn, own, shared, chosenId, lastIds }: {
  cloudOn: boolean;
  /** In the order of ownComputers: online ones first, then the default one. */
  own: readonly ExecutionTarget[];
  shared: readonly ExecutionTarget[];
  /** What the person chose in this dialog. It holds, whatever else comes online. */
  chosenId?: string;
  /** The computers used last, the latest one first. */
  lastIds: readonly (string | null | undefined)[];
}): RepositoryPlace {
  if (cloudOn) return { kind: "cloud" };
  const computers = [...own, ...shared];
  const chosen = computers.find((t) => t.id === chosenId);
  if (chosen) return { kind: "choose", computers, computer: chosen };
  const online = own.filter((t) => t.status === "online");
  const last = lastIds.map((id) => online.find((t) => t.id === id)).find(Boolean) ?? online[0];
  if (last) return { kind: "computer", computer: last };
  if (computers.length === 0) return { kind: "none" };
  // The only computer is the person's own and offline: there is nothing to choose, and it says so itself.
  return { kind: "choose", computers, computer: computers.length === 1 ? own[0] : undefined };
}

/** The computer that a project can be created on now. */
export const readyComputer = (place: RepositoryPlace): ExecutionTarget | undefined =>
  (place.kind === "computer" || place.kind === "choose") && place.computer?.status === "online" ? place.computer : undefined;

export function useRepositoryPlace(defaultTargetId?: string | null) {
  const cloud = useCloudConfig();
  const { computers: own, shared, loading, failed, retry } = useOwnComputers();
  const lastPicked = useComposerStore((s) => s.selectedTargetId);
  const [chosenId, choose] = React.useState<string>();
  const place = (): RepositoryPlace => {
    if (!cloud.data) return { kind: cloud.isError ? "failed" : "loading" };
    if (!cloud.data.enabled && (loading || failed)) return { kind: failed ? "failed" : "loading" };
    return repositoryPlace({ cloudOn: cloud.data.enabled, own, shared, chosenId, lastIds: [defaultTargetId, lastPicked] });
  };
  return {
    place: place(),
    choose,
    isShared: (computer: ExecutionTarget) => shared.some((t) => t.id === computer.id),
    retry: () => {
      if (!cloud.data) void cloud.refetch();
      if (failed) retry();
    },
  };
}
