import * as React from "react";
import { Target } from "lucide-react";
import { useOutcomes, type Outcome, type TurnIntent } from "@ton618/core";
import { cn } from "@ton618/ui";
import { AppLink } from "../navigation";

/** The plain text a "new outcome" command carries for the harness ("New outcome: <goal>"). */
const OUTCOME_KICKOFF_PREFIX_RE = /^\s*New outcome:\s*/i;

/** The goal a person typed, without the "New outcome:" prefix the captain reads. */
export function outcomeCommandGoal(text: string): string {
  return text.replace(OUTCOME_KICKOFF_PREFIX_RE, "");
}

export function isOutcomeCommand(intent: TurnIntent | undefined): boolean {
  return intent === "outcome_new";
}

/**
 * The leading token of an outcome command in the user's bubble (TON-176): the flat Target glyph
 * (the same glyph as the Track goal card and the "Outcome check" wake row) and `/outcomes new`
 * in the command token colour, like `/plan`. Text only, no chip.
 */
export function OutcomeCommandToken(): React.JSX.Element {
  return (
    <span
      data-slot="outcome-command-token"
      className="mr-1.5 inline-flex items-baseline gap-1 text-token-plan [[data-mine=true]_&]:font-medium [[data-mine=true]_&]:text-chat-bubble-mine-foreground"
    >
      <Target className="size-(--icon-sm) shrink-0 self-center" aria-hidden />
      /outcomes new
    </span>
  );
}

/** Which outcome a kickoff turn (or steer) led to: the one linked to it, else none yet. */
export function kickoffOutcome(
  outcomes: readonly Outcome[],
  turnId: string,
  steerId?: string,
): Outcome | undefined {
  return outcomes.find(
    (o) =>
      o.kickoffTurnId === turnId &&
      (steerId ? o.kickoffSteerId === steerId : !o.kickoffSteerId) &&
      o.status !== "dismissed",
  );
}

/**
 * One quiet line under an outcome command (TON-176): "Outcome · <captain> will propose a metric"
 * until the captain proposes, then the outcome it led to, linking to it. Muted caption text.
 */
export function OutcomeCommandStatus({
  captainId,
  captainName,
  turnId,
  steerId,
  ended = false,
  className,
}: {
  captainId: string;
  captainName?: string;
  turnId: string;
  steerId?: string;
  /** The turn failed or was stopped: no "will propose" promise, only a linked outcome. */
  ended?: boolean;
  className?: string;
}): React.JSX.Element | null {
  const activeQuery = useOutcomes({ captainId, status: "active" }, { enabled: Boolean(captainId) });
  const activeMatch = kickoffOutcome(activeQuery.data ?? [], turnId, steerId);
  const byKickoffQuery = useOutcomes(
    { captainId, status: "all", kickoffTurnId: turnId, kickoffSteerId: steerId ?? "" },
    { enabled: Boolean(captainId && turnId) && !activeMatch && !activeQuery.isLoading },
  );
  const outcome = activeMatch ?? kickoffOutcome(byKickoffQuery.data ?? [], turnId, steerId);
  const who = captainName?.trim() || "The captain";
  if (!outcome && ended) return null;
  return (
    <span
      data-slot="outcome-command-status"
      className={cn("flex min-w-0 max-w-full items-center gap-1 pr-1 text-caption text-muted-foreground-3", className)}
    >
      {outcome ? (
        <AppLink
          to={`/captains/outcomes/${outcome.code || outcome.id}`}
          className="min-w-0 truncate transition-colors duration-100 hover:text-foreground"
        >
          {outcome.status === "proposed" ? "Proposed" : "Tracking"}{" "}
          <span className="font-mono tabular-nums">{outcome.code}</span> · {outcome.metric}
        </AppLink>
      ) : (
        <span className="truncate">Outcome · {who} will research and propose a goal</span>
      )}
    </span>
  );
}
