import * as React from "react";
import { useCancelTurn, type CheckoutPlace } from "@ton618/core";
import { Notice, NoticeAction, NumberRoll, toast } from "@ton618/ui";
import { gbText } from "../cloud/cloud-model";
import { pauseHint, pauseText } from "../billing/work-pause-model";
import { useThreadReadOnly } from "./thread-read-only";

/**
 * A turn that waits until Cloud has a place for it, or its workspace credits (TON-424, TON-621). Nothing went wrong: it
 * starts by itself. "Waiting for a machine · 2 ahead of you" counts down as the line moves.
 */
export function CloudPlaceNotice({ place, threadId }: { place: CheckoutPlace; threadId?: string }): React.JSX.Element {
  const cancel = useCancelTurn();
  const readOnly = useThreadReadOnly();
  return (
    <Notice
      tone="neutral"
      live
      data-code="cloud_place_wait"
      hint={placeHint(place)}
      action={
        threadId && !readOnly ? (
          <NoticeAction disabled={cancel.isPending} onClick={() => cancel.mutate(threadId, { onError: (e) => toast.error(e.message) })}>
            Cancel
          </NoticeAction>
        ) : undefined
      }
    >
      {place.pause ? pauseText(place.pause) : "Waiting for a machine"}
      {!place.pause && place.ahead ? (
        <span data-slot="place-ahead" className="text-muted-foreground-2 tabular-nums">
          {" · "}
          <NumberRoll value={place.ahead} className="font-sans" /> ahead of you
        </span>
      ) : null}
    </Notice>
  );
}

/** What is in use, and that nobody has to do anything. */
export function placeHint({ scope, unit, usedMb, limitMb, used, limit, pause }: CheckoutPlace): string {
  if (pause) return pauseHint(pause);
  if (scope === "service") return "Cloud is busy right now. This thread starts by itself when there is room.";
  if (scope === "workspace" && unit === "memory" && usedMb !== undefined && limitMb)
    return `The machines of this workspace use ${gbText(usedMb)} of the ${gbText(limitMb)} GB in its plan. This one starts by itself when there is room.`;
  const threads = scope === "person" ? "Your cloud threads" : "This workspace's cloud threads";
  const inUse =
    unit === "count" && used !== undefined && limit
      ? `${used} of ${limit} sandboxes are running${scope === "workspace" ? " in this workspace" : ""}`
      : unit === "memory" && usedMb !== undefined && limitMb
        ? `${threads} use ${gbText(usedMb)} of ${gbText(limitMb)} GB`
        : `${threads} are all working`;
  return `${inUse}. This one starts by itself when one is done.`;
}
