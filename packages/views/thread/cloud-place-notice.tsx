import * as React from "react";
import { useCancelTurn, type CheckoutPlace } from "@ton618/core";
import { Notice, NoticeAction, toast } from "@ton618/ui";
import { gbText } from "../cloud/cloud-model";
import { useThreadReadOnly } from "./thread-read-only";

/** A turn that waits until Cloud has a place for it (TON-424). Nothing went wrong: it starts by itself. */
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
            Stop
          </NoticeAction>
        ) : undefined
      }
    >
      Waits for a free sandbox
    </Notice>
  );
}

/** What is in use, and that nobody has to do anything. */
export function placeHint({ scope, unit, usedMb, limitMb, used, limit }: CheckoutPlace): string {
  if (scope === "service") return "Cloud is busy right now. This thread starts by itself when there is room.";
  const threads = scope === "person" ? "Your cloud threads" : "This workspace's cloud threads";
  const inUse =
    unit === "count" && used !== undefined && limit
      ? `${used} of ${limit} sandboxes are running${scope === "workspace" ? " in this workspace" : ""}`
      : unit === "memory" && usedMb !== undefined && limitMb
        ? `${threads} use ${gbText(usedMb)} of ${gbText(limitMb)} GB`
        : `${threads} are all working`;
  return `${inUse}. This one starts by itself when one is done.`;
}
