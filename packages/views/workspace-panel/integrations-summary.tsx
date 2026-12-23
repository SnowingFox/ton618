import { ArrowUpRight } from "lucide-react";
import { useBotIntegrations } from "@ton618/core";
import { Pressable, Skeleton, cn } from "@ton618/ui";
import { integrationSummaryLine } from "./integrations-model";
import { OVERVIEW_BAR, SECTION_BAR_INTERACTIVE } from "./section-bar";

export function IntegrationsSummarySection({ botId, onOpen }: { botId: string; onOpen: () => void }) {
  const query = useBotIntegrations(botId);
  return (
    <Pressable
      type="button"
      data-slot="integrations-summary-row"
      onClick={onOpen}
      className={cn(OVERVIEW_BAR, "w-full text-caption font-medium text-foreground transition-colors", SECTION_BAR_INTERACTIVE)}
    >
      Integrations
      {query.isLoading ? <Skeleton className="ml-auto h-3 w-32" /> : (
        <span className="ml-auto truncate text-caption font-normal text-muted-foreground-2 tabular-nums">
          {query.data ? integrationSummaryLine(query.data.providers) : "View connections"}
        </span>
      )}
      <ArrowUpRight aria-hidden className="size-3.5 shrink-0 text-muted-foreground-2" />
    </Pressable>
  );
}
