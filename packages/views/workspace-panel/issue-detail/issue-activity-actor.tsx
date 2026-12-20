import * as React from "react";
import type { FleetThreadStatus, IssueLink, Thread } from "@ton618/core";
import { cn } from "@ton618/ui";
import { ThreadEntityChip } from "../../entities";
import type { ActivityActor, IssueEventThreadRef } from "../issue-model";
import type { BotIdentity } from "../issue-primitives";

export interface ActorResolver {
  bot: BotIdentity | null;
  botsById?: ReadonlyMap<string, BotIdentity>;
  crewById: ReadonlyMap<string, Thread>;
  links?: readonly IssueLink[];
}

function makeFallbackThread(ref: {
  id: string;
  code?: string;
  title?: string;
}): FleetThreadStatus {
  return {
    threadId: ref.id,
    code: ref.code,
    title: ref.title || ref.code || "Crew thread",
    status: "idle",
    harness: "claude-code",
    activeTasksCount: 0,
    needsAttention: false,
    lastActivityAt: "",
    totalCostUsd: 0,
  };
}

/** The id of a thread actor (a crew thread or a fleet row). */
export function actorThreadId(thread: Thread | FleetThreadStatus): string {
  return "threadId" in thread ? thread.threadId : thread.id;
}

export function resolveThreadChipTarget(
  ref: IssueEventThreadRef | undefined,
  r: ActorResolver,
): Thread | FleetThreadStatus | null {
  if (!ref) return null;
  if (ref.id) {
    const exact = r.crewById.get(ref.id);
    if (exact) return exact;
    const link = r.links?.find((l) => l.kind === "thread" && l.threadId === ref.id);
    return makeFallbackThread({
      id: ref.id,
      code: ref.code ?? link?.threadCode,
      title: ref.title ?? link?.threadTitle,
    });
  }
  if (ref.code) {
    const upper = ref.code.toUpperCase();
    for (const t of r.crewById.values()) {
      if (t.code?.toUpperCase() === upper) return t;
    }
    const link = r.links?.find(
      (l) => l.kind === "thread" && l.threadId && l.threadCode?.toUpperCase() === upper,
    );
    if (link?.threadId) {
      return makeFallbackThread({
        id: link.threadId,
        code: link.threadCode ?? ref.code,
        title: link.threadTitle ?? ref.title,
      });
    }
  }
  return null;
}

export function resolveActor(actor: ActivityActor, r: ActorResolver) {
  if (actor.kind === "bot") {
    const bot =
      (actor.id && r.botsById?.get(actor.id)) ||
      (r.bot && (!actor.id || actor.id === r.bot.id) ? r.bot : null);
    return {
      name: actor.name || bot?.name || "Captain",
      bot,
      threadCode: undefined,
      thread: null as Thread | FleetThreadStatus | null,
    };
  }
  if (actor.kind === "thread") {
    const t = actor.id ? r.crewById.get(actor.id) : undefined;
    const link = actor.id
      ? r.links?.find((l) => l.kind === "thread" && l.threadId === actor.id)
      : undefined;
    const code = t?.code ?? link?.threadCode;
    const name = actor.name || t?.title || link?.threadTitle || code || "Crew thread";
    const thread: Thread | FleetThreadStatus | null =
      t ?? (actor.id ? makeFallbackThread({ id: actor.id, code, title: name }) : null);
    return {
      name,
      bot: null,
      threadCode: code,
      thread,
    };
  }
  if (actor.kind === "user") {
    return { name: actor.name || "You", bot: null, threadCode: undefined, thread: null };
  }
  return { name: actor.name || "Ton618", bot: null, threadCode: undefined, thread: null };
}

/** Actor name: neutral thread reference when the actor is a thread, medium text otherwise. */
export function ActorName({
  who,
  className,
}: {
  who: ReturnType<typeof resolveActor>;
  className?: string;
}): React.JSX.Element {
  if (who.thread) {
    return (
      <ThreadEntityChip
        thread={who.thread}
        variant="reference"
        hideIcon
        className={cn("mx-0 min-w-0 shrink px-0 py-0 font-medium", className)}
      />
    );
  }
  return (
    <span title={who.name} className={cn("min-w-0 shrink truncate font-medium text-foreground/90", className)}>
      {who.name}
    </span>
  );
}
