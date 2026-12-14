import * as React from "react";
import { ChevronRight } from "lucide-react";
import { useConnectors } from "@ton618/core";
import { Button, DotGridLoader, LarkLogo, Skeleton, TextShimmer, cn } from "@ton618/ui";
import { openCaptainSettings } from "../captains/captain-settings-store";
import {
  botLarkConnectors,
  larkConnectionPhase,
  larkConnectionView,
  larkRegionLabel,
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

  return (
    <section
      data-slot="setup-messaging-card"
      className="flex flex-col gap-2 rounded-lg border-[0.5px] border-border-1 bg-card/65 p-3"
    >
      <span className="text-micro font-medium text-muted-foreground-1">Messaging</span>
      {connectorsQuery.isLoading ? (
        <MessagingRowSkeleton />
      ) : (
        <div className="flex items-center gap-2.5 py-0.5">
          <span className="grid size-7 shrink-0 place-items-center rounded-md border-[0.5px] border-border-2 bg-background text-foreground">
            <LarkLogo size={14} />
          </span>
          <div className="flex min-w-0 flex-1 flex-col">
            <span className="truncate text-caption font-medium text-foreground">
              {first ? first.lark?.botName || first.name : "Feishu / Lark"}
              {mine.length > 1 && <span className="ml-1 text-muted-foreground-3">+{mine.length - 1}</span>}
            </span>
            {first && view && phase ? (
              <span className="flex min-w-0 items-center gap-1.5 whitespace-nowrap text-[10.5px] text-muted-foreground-2">
                {phase === "waiting" || phase === "connecting" ? <DotGridLoader size={8} label={view.label} /> : <StatusDot tone={view.tone} />}
                {phase === "waiting" ? (
                  <TextShimmer tone="tertiary" className="truncate">
                    {view.label}
                  </TextShimmer>
                ) : (
                  <span className={cn("truncate", phase === "error" && "text-destructive")}>
                    {view.label} · {larkRegionLabel(first.lark?.domain)}
                  </span>
                )}
              </span>
            ) : (
              <span className="text-[10.5px] text-muted-foreground-3">Chat with this captain from Feishu or Lark</span>
            )}
          </div>
          <Button type="button" size="xs" variant="outline" onClick={() => openCaptainSettings(botId, "lark")}>
            <span>{first ? "Manage" : "Connect"}</span>
            <ChevronRight className="size-3" />
          </Button>
        </div>
      )}
    </section>
  );
}

function MessagingRowSkeleton(): React.JSX.Element {
  return (
    <div className="flex items-center gap-2.5 py-0.5" aria-hidden="true">
      <Skeleton className="size-7 rounded-md" />
      <div className="flex flex-1 flex-col gap-1.5">
        <Skeleton className="h-3.5 w-32 rounded-[3px]" />
        <Skeleton className="h-3 w-44 rounded-[3px]" />
      </div>
      <Skeleton className="h-6 w-20 rounded-md" />
    </div>
  );
}

/** Same footprint as BotMessagingSummary, while it is not yet known whether this is a captain. */
export function BotMessagingCardSkeleton(): React.JSX.Element {
  return (
    <section aria-hidden="true" className="flex flex-col gap-2 rounded-lg border-[0.5px] border-border-1 bg-card/65 p-3">
      <Skeleton className="h-3 w-16 rounded-[3px]" />
      <MessagingRowSkeleton />
    </section>
  );
}
