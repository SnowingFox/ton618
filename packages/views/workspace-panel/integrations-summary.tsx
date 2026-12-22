import { ChevronRight, Plug } from "lucide-react";
import { useBotIntegrations } from "@ton618/core";
import { Pressable, Skeleton, cn } from "@ton618/ui";
import { integrationSummaryLine } from "./integrations-model";
import { SECTION_BAR_INTERACTIVE } from "./section-bar";

export function IntegrationsSummarySection({ botId, onOpen }: { botId: string; onOpen: () => void }) {
  const query = useBotIntegrations(botId);
  return (
    <Pressable
      type="button"
      data-slot="integrations-summary-row"
      onClick={onOpen}
      className={cn("flex h-8 w-full shrink-0 cursor-pointer items-center gap-2 rounded-lg px-2.5 text-label font-medium text-foreground transition-colors", SECTION_BAR_INTERACTIVE)}
    >
      <Plug className="size-3.5 shrink-0 text-muted-foreground-2" />
      Integrations
      {query.isLoading ? <Skeleton className="ml-auto h-3 w-32" /> : (
        <span className="ml-auto truncate text-caption font-normal text-muted-foreground-2 tabular-nums">
          {query.data ? integrationSummaryLine(query.data.providers) : "View connections"}
        </span>
      )}
      <ChevronRight className="size-3.5 shrink-0 text-muted-foreground-2" />
    </Pressable>
  );
}
