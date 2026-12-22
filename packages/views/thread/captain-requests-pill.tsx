import * as React from "react";
import { useIssues } from "@ton618/core";
import { NumberRoll, Pressable } from "@ton618/ui";
import { CAPTAIN_REQUESTS_LIMIT, captainRequests, type CaptainRequest } from "./captain-requests-model";

/**
 * The open requests on this captain's issues and its crew's that the viewer can answer (TON-387), or
 * undefined until they are loaded. The server decides who can, question by question.
 */
export function useCaptainRequests(captainId: string | undefined): CaptainRequest[] | undefined {
  const query = useIssues({ captainId, answerable: true, limit: CAPTAIN_REQUESTS_LIMIT }, { enabled: Boolean(captainId) });
  return React.useMemo(() => (captainId && query.data ? captainRequests(query.data) : undefined), [captainId, query.data]);
}

/** "Needs you 3" above a captain's composer. It opens the question tray, and never by itself. */
export function CaptainRequestsPill({ count, onOpen, ref }: {
  count: number;
  onOpen: () => void;
  ref?: React.Ref<HTMLButtonElement>;
}): React.JSX.Element {
  return (
    <Pressable
      ref={ref}
      type="button"
      data-slot="captain-requests-pill"
      aria-label={`Needs you, ${count} open ${count === 1 ? "question" : "questions"}`}
      onClick={onOpen}
      className="inline-flex min-h-8 max-w-full cursor-pointer items-center gap-2 rounded-full border-[0.5px] border-primary/45 bg-card px-3 py-1.5 text-[12.5px] font-medium text-primary-ink shadow-plate transition-colors hover:border-primary hover:bg-secondary"
    >
      <span className="inline-flex min-w-4.5 shrink-0 justify-center rounded-full bg-primary px-1 text-[11px] leading-4.5 text-primary-foreground tabular-nums">
        <NumberRoll value={count} />
      </span>
      <span>Needs you</span>
    </Pressable>
  );
}
