import * as React from "react";
import { ChevronRight } from "lucide-react";
import { useConnectors } from "@ton618/core";
import {
  Button, DotGridLoader, LarkLogo, Skeleton, cn } from "@ton618/ui";
import { openCaptainSettings } from "../captains/captain-settings-store";
import {
  botLarkConnectors,
  larkConnectionPhase,
  larkConnectionView,
} from "../settings/connectors/lark-integration-model";
import { StatusDot } from "../settings/settings-page-header";

/**
 * Setup › Messaging: a one-row summary of the captain's Feishu/Lark bot. Connecting, testing,
 * pausing and disconnecting live in one place, Captain settings › Lark; this row opens it.
 * Captains only (see larkMessagingCardState).
 */
export function BotMessagingSummary({ botId }: { botId: string }): React.JSX.Element {
  const connectorsQuery = useConnectors();
  const mine = botLarkConnectors(connectorsQuery.data ?? [], botId);
  const first = mine[0];
  const phase = first ? larkConnectionPhase(first) : undefined;
  const view = phase ? larkConnectionView(phase) : undefined;
  const busy = phase === "waiting" || phase === "connecting";

  return (
    <section
      data-slot="setup-messaging-card"
      className="flex flex-col gap-1 rounded-lg border-[0.5px] border-border-1 bg-card/65 p-3"
    >
      <span className="pb-1 text-micro font-medium text-muted-foreground-1">Messaging</span>
      {connectorsQuery.isLoading ? (
        <MessagingRowSkeleton />
      ) : (
        <Button variant="ghost"
          type="button"
          onClick={() => openCaptainSettings(botId, "integrations")}
          aria-label={first ? `Lark: ${first.lark?.botName || first.name}, ${view?.label}. Manage` : "Lark: not connected. Connect"}
          className="group -mx-1.5 flex min-h-9 cursor-pointer items-center justify-between gap-3 rounded-md px-1.5 py-1.5 text-left transition-colors outline-none hover:bg-secondary/50 focus-visible:ring-2 focus-visible:ring-ring/25"
        >
          <span className="flex min-w-0 items-center gap-2">
            <LarkLogo size={14} className="shrink-0" />
            <span className="text-caption font-medium text-foreground">Lark</span>
          </span>
          <span className="flex min-w-0 items-center gap-1.5 text-caption text-muted-foreground-2">
            {first && view && phase ? (
              <>
                {busy ? <DotGridLoader size={8} className="shrink-0" /> : <StatusDot tone={view.tone} />}
                <span className={cn("max-w-[160px] truncate", phase === "error" && "text-destructive")}>
                  {phase === "connected" ? first.lark?.botName || first.name : view.label}
                </span>
                {mine.length > 1 && <span className="text-muted-foreground-3">+{mine.length - 1}</span>}
              </>
            ) : (
              <span className="text-foreground">Connect</span>
            )}
            <ChevronRight className="size-3.5 shrink-0 text-muted-foreground-3 transition-transform group-hover:translate-x-0.5" />
          </span>
        </Button>
      )}
    </section>
  );
}

function MessagingRowSkeleton(): React.JSX.Element {
  return (
    <div className="flex min-h-9 items-center justify-between gap-3 py-1.5" aria-hidden="true">
      <Skeleton className="h-3.5 w-16 rounded-[3px]" />
      <Skeleton className="h-3.5 w-28 rounded-[3px]" />
    </div>
  );
}

/** Same footprint as BotMessagingSummary, while it is not yet known whether this is a captain. */
export function BotMessagingCardSkeleton(): React.JSX.Element {
  return (
    <section aria-hidden="true" className="flex flex-col gap-1 rounded-lg border-[0.5px] border-border-1 bg-card/65 p-3">
      <Skeleton className="mb-1 h-3 w-16 rounded-[3px]" />
      <MessagingRowSkeleton />
    </section>
  );
}
