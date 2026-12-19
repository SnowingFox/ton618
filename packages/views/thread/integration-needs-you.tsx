import * as React from "react";
import { ArrowRight } from "lucide-react";
import { useBotIntegrations } from "@ton618/core";
import {
  Button, LarkLogo } from "@ton618/ui";
import { integrationNeedsYouNotice } from "../workspace-panel/integrations-model";
import { DOCK_PILL_CLASS } from "./activity-tray";

/**
 * The only trace of integration traffic in a captain's main chat: a one-line pill above the
 * composer when a non-muted Lark conversation needs the owner ("Alice needs you · Open"). It
 * never adds messages to the transcript, and renders nothing otherwise. It sits in the
 * floating pill strip (an overlay), so appearing never moves the composer.
 */
export function useIntegrationNeedsYou(captainId: string | undefined, enabled: boolean) {
  const query = useBotIntegrations(captainId, { enabled: enabled && Boolean(captainId) });
  return React.useMemo(
    () => integrationNeedsYouNotice(query.data?.conversations ?? []),
    [query.data],
  );
}

export function IntegrationNeedsYouPill({
  notice,
  onOpen,
}: {
  notice: NonNullable<ReturnType<typeof integrationNeedsYouNotice>>;
  onOpen: () => void;
}): React.JSX.Element {
  return (
    <Button variant="ghost"
      type="button"
      data-slot="integration-needs-you"
      onClick={onOpen}
      title={notice.threadId ? "Open that conversation" : "Open Integrations"}
      className={DOCK_PILL_CLASS}
    >
      <LarkLogo size={13} className="shrink-0" />
      <span className="max-w-[260px] truncate font-medium text-foreground">{notice.text}</span>
      <span className="text-muted-foreground-3">·</span>
      <span className="inline-flex items-center gap-0.5 text-muted-foreground-2">
        Open
        <ArrowRight className="size-3" aria-hidden="true" />
      </span>
    </Button>
  );
}
