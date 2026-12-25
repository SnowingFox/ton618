import type { FleetSummary, Thread } from "@ton618/core";

export type CaptainToDelete = Pick<Thread, "id" | "title" | "isCaptain" | "captainKind" | "visibility" | "runOn">;

export interface CrewNow {
  total: number;
  /** Their turns run at this moment, or wait for an answer. */
  working: number;
}

export function crewNow(fleet: Pick<FleetSummary, "threads">, captainId: string): CrewNow {
  const crew = fleet.threads.filter((t) => t.captainId === captainId);
  return {
    total: crew.length,
    working: crew.filter((t) => t.liveActive || t.status === "running" || t.status.startsWith("awaiting_")).length,
  };
}

/** What a deletion does (`DeleteThreadTree` on the server), as the question says it. */
export interface DeletionFacts {
  deleted: string;
  /** Undefined while the crew is not known yet; null without crew. */
  archived: string | null | undefined;
  stays: string | null;
}

export function deletionFacts(captain: CaptainToDelete, crew: CrewNow | undefined): DeletionFacts {
  // The issues of a private captain leave the workspace with it: nobody else may see what they say (migration 079).
  const isPrivate = captain.visibility === "private";
  // In the cloud the home folder is in the sandbox, and that has a question of its own.
  const onComputer = captain.runOn !== "cloud";
  const deleted = ["Chat", "memory", "Drive files", "flows", "automations", "outcomes", "chat connections"];
  if (isPrivate) deleted.push("its issues, because it is private");
  const stays = [
    ...(isPrivate ? [] : ["Issues, without a captain"]),
    ...(onComputer ? ["Files in its home folder on the computer"] : []),
  ];
  return {
    deleted: `${deleted.join(", ")}.`,
    archived: crew && crewLine(crew),
    stays: stays.length > 0 ? `${stays.join(". ")}.` : null,
  };
}

function crewLine({ total, working }: CrewNow): string | null {
  if (total === 0) return null;
  const all = total === 1 ? "1 crew thread." : `${total} crew threads.`;
  if (working === 0) return all;
  if (working === 1) return `${all} ${total === 1 ? "It" : "1"} is working right now, and its turn is stopped.`;
  return `${all} ${working} are working right now, and their turns are stopped.`;
}
