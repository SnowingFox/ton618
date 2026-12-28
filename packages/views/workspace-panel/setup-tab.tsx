import * as React from "react";
import { Pencil } from "lucide-react";
import { isConnectorAgent, useCaptains, useConnectorAgents, type Thread } from "@ton618/core";
import { Button, Skeleton, cn } from "@ton618/ui";
import { CaptainAvatar } from "../captains/captain-avatar";
import { openEditCaptainDialog } from "../captains/captain-dialog-store";
import { larkMessagingCardState } from "../settings/connectors/lark-integration-model";
import { BotMessagingCardSkeleton, BotMessagingSummary } from "./bot-messaging-card";
import { InstructionsMemoryCard } from "./setup-instructions-card";
import { SetupLifecycleCard } from "./setup-lifecycle-card";
import { SetupRuntimeCard } from "./setup-runtime-card";

export { InstructionsMemoryCard };

export interface SetupTabProps {
  botId: string;
  thread?: Thread;
  onOpenEditDialog?: () => void;
  onDemoted?: () => void;
  className?: string;
  /**
   * Render one section only (Captain settings › Environment shows "runtime"). Default: the whole
   * Setup tab.
   */
  only?: "runtime";
}

/* -------------------------------------------------------------------------- */
/* Setup Tab                                                                  */
/* -------------------------------------------------------------------------- */

export function SetupTab({
  botId,
  thread,
  onOpenEditDialog,
  onDemoted,
  className,
  only,
}: SetupTabProps): React.JSX.Element {
  const captainsQuery = useCaptains();
  const connectorAgentsQuery = useConnectorAgents();

  const card =
    (captainsQuery.data ?? []).find((c) => c.id === botId) ??
    (connectorAgentsQuery.data ?? []).find((c) => c.id === botId);
  const bot = thread ?? card;
  const messagingState = larkMessagingCardState(
    thread,
    Boolean(card && (isConnectorAgent(card) || card.captainKind === "connector")),
    captainsQuery.isLoading || connectorAgentsQuery.isLoading,
  );

  const name = card?.title || thread?.title || "Captain";
  const avatar = card?.captainAvatar ?? thread?.captainAvatar;
  const mission = card?.captainDescription ?? thread?.captainDescription;

  return (
    <div
      data-slot="workspace-setup-tab"
      className={cn("flex flex-col gap-3 px-3 py-3", className)}
    >
      {/* 1. Bot Identity Header */}
      {!only && (
        <section className="flex items-start gap-2.5 rounded-lg border-[0.5px] border-border-1 bg-card/65 p-3">
          {!bot && captainsQuery.isLoading ? (
            <div className="flex w-full items-start gap-2.5" aria-hidden="true">
              <Skeleton className="size-9 shrink-0 rounded-lg" />
              <div className="flex flex-1 flex-col gap-1.5">
                <Skeleton className="h-4 w-28 rounded-[3px]" />
                <Skeleton className="h-3 w-full rounded-[3px]" />
              </div>
            </div>
          ) : (
            <>
              <CaptainAvatar avatar={avatar} name={name} seed={bot?.id ?? botId} size={36} />
              <div className="flex min-w-0 flex-1 flex-col gap-0.5">
                <div className="flex items-center gap-1.5">
                  <span className="min-w-0 flex-1 truncate text-label font-medium text-foreground">
                    {name}
                  </span>
                  <Button
                    type="button"
                    variant="outline"
                    size="xs"
                    // Edit opens on the stored Captain record; wait for it (TON-333).
                    disabled={!card && captainsQuery.isLoading}
                    onClick={() =>
                      onOpenEditDialog ? onOpenEditDialog() : openEditCaptainDialog(botId)
                    }
                  >
                    <Pencil className="size-3" />
                    <span>Edit</span>
                  </Button>
                </div>
                <p className="line-clamp-2 text-micro text-muted-foreground-2">
                  {mission || "No description yet."}
                </p>
              </div>
            </>
          )}
        </section>
      )}

      {/* 2. Runtime & Crew Defaults */}
      <SetupRuntimeCard
        botId={botId}
        bot={bot}
        loadingCaptains={captainsQuery.isLoading}
      />

      {/* 3. Messaging (Feishu / Lark): lives in Captain settings › Lark; this is a shortcut. */}
      {!only && messagingState === "show" ? (
        <BotMessagingSummary botId={botId} />
      ) : !only && messagingState === "loading" ? (
        <BotMessagingCardSkeleton />
      ) : null}

      {/* 4. Instructions & Memory */}
      {!only && <InstructionsMemoryCard botId={botId} />}

      {/* 5. Lifecycle Footer Card */}
      {!only && (
        <SetupLifecycleCard
          botId={botId}
          bot={bot}
          onDemoted={onDemoted}
        />
      )}
    </div>
  );
}
