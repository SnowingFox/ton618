import { ChevronRight, Plug } from "lucide-react";
import { useBotIntegrations } from "@ton618/core";
import {
  Button, Skeleton } from "@ton618/ui";
import { integrationSummaryLine } from "./integrations-model";

export function IntegrationsSummarySection({ botId, onOpen }: { botId: string; onOpen: () => void }) {
  const query = useBotIntegrations(botId);
  return (
    <Button variant="ghost"
      type="button"
      data-slot="integrations-summary-row"
      onClick={onOpen}
      className="flex h-8 w-full shrink-0 cursor-pointer items-center gap-2 rounded-lg bg-secondary/65 px-2.5 text-label font-medium text-foreground transition-colors hover:bg-secondary/90"
    >
      <Plug className="size-3.5 shrink-0 text-muted-foreground-2" />
      Integrations
      {query.isLoading ? <Skeleton className="ml-auto h-3 w-32" /> : (
        <span className="ml-auto truncate text-caption font-normal text-muted-foreground-2 tabular-nums">
          {query.data ? integrationSummaryLine(query.data.providers) : "View connections"}
        </span>
      )}
      <ChevronRight className="size-3.5 shrink-0 text-muted-foreground-2" />
    </Button>
  );
}
