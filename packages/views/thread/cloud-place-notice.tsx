import * as React from "react";
import { useCancelTurn, type CheckoutPlace } from "@ton618/core";
import { Notice, NoticeAction, toast } from "@ton618/ui";
import { gbText, sandboxesPath } from "../cloud/cloud-model";
import { AppLink } from "../navigation";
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
      action={
        threadId && !readOnly ? (
          <NoticeAction disabled={cancel.isPending} onClick={() => cancel.mutate(threadId, { onError: (e) => toast.error(e.message) })}>
            Stop
          </NoticeAction>
        ) : undefined
      }
    >
      {placeText(place)}
    </Notice>
  );
}

function placeText({ scope, unit, usedMb, limitMb, used, limit }: CheckoutPlace): React.ReactNode {
  if (scope === "service") return "Cloud is busy right now. This thread starts by itself when there is room.";
  const counted = unit === "count" && used !== undefined && limit;
  const threads = (
    <AppLink
      to={sandboxesPath()}
      className="rounded-sm underline decoration-border-3 decoration-[0.5px] underline-offset-[3px] transition-colors hover:text-foreground hover:decoration-current"
    >
      {counted ? `${used} of ${limit} sandboxes` : scope === "person" ? "Your cloud threads" : "This workspace's cloud threads"}
    </AppLink>
  );
  if (counted) return <>{threads} running{scope === "workspace" && " in this workspace"}. This one starts when one is done.</>;
  return unit === "memory" && usedMb !== undefined && limitMb
    ? <>{threads} use {gbText(usedMb)} of {gbText(limitMb)} GB. This one starts when one is done.</>
    : <>{threads} are all working. This one starts when one is done.</>;
}
